package npm

import (
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
)

func TestParseName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]Name{
		"left-pad":        {Full: "left-pad", Base: "left-pad"},
		"@company/ui":     {Full: "@company/ui", Scope: "@company", Base: "ui"},
		"JSONStream":      {Full: "JSONStream", Base: "JSONStream"},
		"@Company/Legacy": {Full: "@Company/Legacy", Scope: "@Company", Base: "Legacy"},
		"~tilde":          {Full: "~tilde", Base: "~tilde"},
	} {
		got, err := ParseName(in)
		if err != nil || got != want {
			t.Errorf("ParseName(%q) = %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{
		"", " x", "x ", ".hidden", "_private", "node_modules", "favicon.ico", "@scope", "@/x", "@scope/",
		"@scope/a/b", "a/b", "with space", strings.Repeat("a", 215), "@-x/y",
	} {
		if _, err := ParseName(in); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("ParseName(%q) error = %v", in, err)
		}
	}
}

func TestCheckNewName(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"left-pad", "@company/ui", "a.b_c~d"} {
		n, err := ParseName(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckNewName(n); err != nil {
			t.Errorf("CheckNewName(%q) = %v", in, err)
		}
	}
	for _, n := range []Name{
		{Full: "JSONStream", Base: "JSONStream"},
		{Full: "@company/UI", Scope: "@company", Base: "UI"},
		{Full: "-dash", Base: "-dash"},
	} {
		if err := CheckNewName(n); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("CheckNewName(%+v) = %v", n, err)
		}
	}
}

func TestNamePaths(t *testing.T) {
	t.Parallel()
	n := Name{Full: "@company/ui", Scope: "@company", Base: "ui"}
	if got := n.TarballPath("1.2.0"); got != "@company/ui/-/ui-1.2.0.tgz" {
		t.Errorf("TarballPath = %s", got)
	}
	if got := n.Escaped(); got != "@company%2fui" {
		t.Errorf("Escaped = %s", got)
	}
	plain := Name{Full: "left-pad", Base: "left-pad"}
	if got := plain.Escaped(); got != "left-pad" {
		t.Errorf("Escaped = %s", got)
	}
	if got := strconvQuote(strings.Repeat("x", 100)); len(got) != 85 {
		t.Errorf("strconvQuote truncates long values: %s", got)
	}
}

func TestParseRoute(t *testing.T) {
	t.Parallel()
	scoped := Name{Full: "@s/n", Scope: "@s", Base: "n"}
	plain := Name{Full: "pkg", Base: "pkg"}
	for in, want := range map[string]Route{
		"-/ping":                            {Kind: KindPing},
		"-/whoami":                          {Kind: KindWhoami},
		"-/v1/search":                       {Kind: KindSearch},
		"-/npm/v1/security/advisories/bulk": {Kind: KindAudit},
		"-/npm/v1/security/audits/quick":    {Kind: KindAudit},
		"@s/n":                              {Kind: KindPackument, Name: scoped},
		"pkg":                               {Kind: KindPackument, Name: plain},
		"pkg/1.0.0":                         {Kind: KindVersion, Name: plain, Version: "1.0.0"},
		"pkg/latest":                        {Kind: KindVersion, Name: plain, Version: "latest"},
		"@s/n/-/n-1.0.0.tgz":                {Kind: KindTarball, Name: scoped, File: "n-1.0.0.tgz"},
		"@s/n/-/n-1.0.0.tgz/-rev/3-abc":     {Kind: KindTarballRevision, Name: scoped, File: "n-1.0.0.tgz", Rev: "3-abc"},
		"@s/n/-rev/3-abc":                   {Kind: KindRevision, Name: scoped, Rev: "3-abc"},
		"-/package/@s/n/dist-tags":          {Kind: KindDistTags, Name: scoped},
		"-/package/@s/n/dist-tags/":         {Kind: KindDistTags, Name: scoped},
		"-/package/pkg/dist-tags/beta":      {Kind: KindDistTag, Name: plain, Tag: "beta"},
		"-/package/pkg/access":              {Kind: KindUnsupported, Name: plain},
		"-/package/pkg/collaborators":       {Kind: KindUnsupported, Name: plain},
		"-/user/org.couchdb.user:someone":   {Kind: KindUnsupported},
		"-/v1/login":                        {Kind: KindUnsupported},
		"-/npm/v1/tokens":                   {Kind: KindUnsupported},
		"-/all":                             {Kind: KindUnsupported},
		"-/org/company/user":                {Kind: KindUnsupported},
		"-/_view/starredByUser":             {Kind: KindUnsupported},
		"-/npm/v1/user":                     {Kind: KindUnsupported},
		"-/team/company:devs/user":          {Kind: KindUnsupported},
		"-/stage/pkg":                       {Kind: KindUnsupported},
		"-/v1/search/anything":              {Kind: KindUnsupported},
		"-/package/@s/n/access/something":   {Kind: KindUnsupported, Name: scoped},
	} {
		got, err := ParseRoute(in)
		if err != nil {
			t.Errorf("ParseRoute(%q) = %v", in, err)
			continue
		}
		want.Raw = in
		if want.Kind == KindUnsupported {
			if got.Feature == "" {
				t.Errorf("ParseRoute(%q) has no feature message", in)
			}
			got.Feature = ""
		}
		if got != want {
			t.Errorf("ParseRoute(%q) = %+v, want %+v", in, got, want)
		}
	}
	for _, in := range []string{
		"-", "-/unknown", "@s", "@s/n/-/", "@s/n/-/n.zip", "@s/n/-/a/b.tgz", "pkg/1.0.0/extra",
		"-/package/pkg/other", "-/package/@s", "-/package/pkg/dist-tags/a/b", ".bad",
	} {
		if _, err := ParseRoute(in); !apperr.Is(err, apperr.NotFound) {
			t.Errorf("ParseRoute(%q) error = %v", in, err)
		}
	}
	if got := (Route{Name: scoped, File: "n-1.0.0.tgz"}).TarballPath(); got != "@s/n/-/n-1.0.0.tgz" {
		t.Errorf("Route.TarballPath = %s", got)
	}
}
