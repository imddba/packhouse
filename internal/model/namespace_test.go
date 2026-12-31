package model

import "testing"

func TestNamespacePathPrefix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		format Format
		prefix string
		want   string
	}{
		{FormatMaven, "com.company", "com/company/"},
		{FormatMaven, "com", "com/"},
		{FormatMaven, "", ""},
		{FormatGo, "git.example.com/", "git.example.com/"},
		{FormatGo, "github.com/Company", "github.com/!company"},
		{Format("npm"), "@company", ""},
	}
	for _, c := range cases {
		if got := NamespacePathPrefix(c.format, c.prefix); got != c.want {
			t.Errorf("NamespacePathPrefix(%s, %q) = %q, want %q", c.format, c.prefix, got, c.want)
		}
	}
}

func TestNamespaceCovers(t *testing.T) {
	t.Parallel()
	maven := Namespace{Format: FormatMaven, Prefix: "com.company", Status: NamespaceApproved}
	goNS := Namespace{Format: FormatGo, Prefix: "git.example.com/", Status: NamespaceApproved}
	cases := []struct {
		ns     Namespace
		format Format
		path   string
		want   bool
	}{
		{maven, FormatMaven, "com/company/lib/1.0/lib-1.0.jar", true},
		{maven, FormatMaven, "com/company/x/y/maven-metadata.xml", true},
		{maven, FormatMaven, "com/companyx/lib/1.0/lib-1.0.jar", false},
		{maven, FormatMaven, "org/company/lib/1.0/lib-1.0.jar", false},
		{maven, FormatGo, "com/company/lib/@v/list", false},
		{goNS, FormatGo, "git.example.com/team/lib/@v/list", true},
		{goNS, FormatGo, "git.example.org/lib/@v/list", false},
		{Namespace{Format: FormatMaven, Prefix: "com.company", Status: NamespacePending}, FormatMaven, "com/company/a/1/a-1.jar", false},
	}
	for _, c := range cases {
		if got := c.ns.Covers(c.format, c.path); got != c.want {
			t.Errorf("%+v covers %s %q = %v, want %v", c.ns, c.format, c.path, got, c.want)
		}
	}
}
