package npm

import (
	"net/url"
	"regexp"
	"strings"

	"example.com/packhouse/internal/apperr"
)

const maxNameLength = 214

var (
	scopePattern = regexp.MustCompile(`^@[a-z0-9][a-z0-9._~-]*$`)
	partPattern  = regexp.MustCompile(`^[a-z0-9~][a-z0-9._~-]*$`)
	legacyPart   = regexp.MustCompile(`^[A-Za-z0-9~][A-Za-z0-9._~-]*$`)
)

type Name struct {
	Full  string
	Scope string
	Base  string
}

func ParseName(s string) (Name, error) {
	invalid := apperr.New(apperr.Invalid, "invalid package name "+strconvQuote(s))
	if s == "" || len(s) > maxNameLength || strings.TrimSpace(s) != s {
		return Name{}, invalid
	}
	if strings.HasPrefix(s, "@") {
		scope, base, ok := strings.Cut(s, "/")
		if !ok || !scopePattern.MatchString(strings.ToLower(scope)) || !legacyPart.MatchString(base) || strings.Contains(base, "/") {
			return Name{}, invalid
		}
		return Name{Full: s, Scope: scope, Base: base}, nil
	}
	if !legacyPart.MatchString(s) || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "_") || s == "node_modules" || s == "favicon.ico" {
		return Name{}, invalid
	}
	return Name{Full: s, Base: s}, nil
}

func CheckNewName(n Name) error {
	if n.Full != strings.ToLower(n.Full) {
		return apperr.New(apperr.Invalid, "new package names must be lower case: "+n.Full)
	}
	if !partPattern.MatchString(n.Base) {
		return apperr.New(apperr.Invalid, "invalid package name "+strconvQuote(n.Full))
	}
	if n.Scope == "" && url.PathEscape(n.Base) != n.Base {
		return apperr.New(apperr.Invalid, "package names must be URL-safe: "+n.Full)
	}
	return nil
}

func (n Name) TarballName(version string) string {
	return n.Base + "-" + version + ".tgz"
}

func (n Name) TarballPath(version string) string {
	return n.Full + "/-/" + n.TarballName(version)
}

func (n Name) Escaped() string {
	if n.Scope == "" {
		return n.Full
	}
	return n.Scope + "%2f" + n.Base
}

func strconvQuote(s string) string {
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return `"` + s + `"`
}

type Kind int

const (
	KindPackument Kind = iota
	KindVersion
	KindTarball
	KindRevision
	KindTarballRevision
	KindDistTags
	KindDistTag
	KindSearch
	KindWhoami
	KindPing
	KindAudit
	KindUnsupported
)

type Route struct {
	Kind    Kind
	Name    Name
	File    string
	Version string
	Tag     string
	Rev     string
	Raw     string
	Feature string
}

func (r Route) TarballPath() string {
	return r.Name.Full + "/-/" + r.File
}

var unsupported = []struct{ prefix, feature string }{
	{"-/user/", "npm login, npm adduser and npm owner are not supported; create a token in the portal and add it to .npmrc"},
	{"-/v1/login", "npm login is not supported; create a token in the portal and add it to .npmrc"},
	{"-/npm/v1/user", "npm profile is not supported"},
	{"-/npm/v1/tokens", "npm token is not supported; manage tokens in the portal"},
	{"-/all", "listing every package is not supported; use npm search"},
	{"-/v1/search/", "search supports only /-/v1/search"},
	{"-/org/", "npm org is not supported"},
	{"-/team/", "npm team is not supported"},
	{"-/_view/", "npm star listings are not supported"},
	{"-/stage/", "staged publishing is not supported"},
}

var auditPaths = map[string]bool{
	"-/npm/v1/security/advisories/bulk": true,
	"-/npm/v1/security/audits/quick":    true,
	"-/npm/v1/security/audits":          true,
}

func ParseRoute(p string) (Route, error) {
	r := Route{Raw: p}
	switch {
	case p == "-/ping":
		r.Kind = KindPing
		return r, nil
	case p == "-/whoami":
		r.Kind = KindWhoami
		return r, nil
	case p == "-/v1/search":
		r.Kind = KindSearch
		return r, nil
	case auditPaths[p]:
		r.Kind = KindAudit
		return r, nil
	case strings.HasPrefix(p, "-/package/"):
		return parseDistTagRoute(r, strings.TrimPrefix(p, "-/package/"))
	}
	for _, u := range unsupported {
		if strings.HasPrefix(p, u.prefix) {
			r.Kind, r.Feature = KindUnsupported, u.feature
			return r, nil
		}
	}
	if strings.HasPrefix(p, "-/") || p == "-" {
		return Route{}, apperr.New(apperr.NotFound, "unknown registry endpoint /"+p)
	}
	name, rest, err := splitName(p)
	if err != nil {
		return Route{}, err
	}
	r.Name = name
	return parsePackageRoute(r, rest)
}

func splitName(p string) (Name, string, error) {
	segs := strings.SplitN(p, "/", 3)
	var full, rest string
	if strings.HasPrefix(p, "@") {
		if len(segs) < 2 {
			return Name{}, "", apperr.New(apperr.NotFound, "scoped package names look like @scope/name")
		}
		full = segs[0] + "/" + segs[1]
		if len(segs) == 3 {
			rest = segs[2]
		}
	} else {
		full, rest, _ = strings.Cut(p, "/")
	}
	n, err := ParseName(full)
	if err != nil {
		return Name{}, "", apperr.Wrap(apperr.NotFound, apperr.MessageOf(err), err)
	}
	return n, rest, nil
}

func parsePackageRoute(r Route, rest string) (Route, error) {
	switch {
	case rest == "":
		r.Kind = KindPackument
		return r, nil
	case strings.HasPrefix(rest, "-rev/"):
		r.Kind, r.Rev = KindRevision, strings.TrimPrefix(rest, "-rev/")
		return r, nil
	case strings.HasPrefix(rest, "-/"):
		file := strings.TrimPrefix(rest, "-/")
		if f, rev, ok := strings.Cut(file, "/-rev/"); ok {
			r.Kind, r.File, r.Rev = KindTarballRevision, f, rev
		} else {
			r.Kind, r.File = KindTarball, file
		}
		if r.File == "" || strings.Contains(r.File, "/") || !strings.HasSuffix(r.File, ".tgz") {
			return Route{}, apperr.New(apperr.NotFound, "tarball paths look like <package>/-/<name>-<version>.tgz")
		}
		return r, nil
	case !strings.Contains(rest, "/"):
		r.Kind, r.Version = KindVersion, rest
		return r, nil
	}
	return Route{}, apperr.New(apperr.NotFound, "unknown package path")
}

func parseDistTagRoute(r Route, rest string) (Route, error) {
	name, more, err := splitName(rest)
	if err != nil {
		return Route{}, err
	}
	r.Name = name
	switch {
	case more == "dist-tags":
		r.Kind = KindDistTags
	case strings.HasPrefix(more, "dist-tags/") && !strings.Contains(strings.TrimPrefix(more, "dist-tags/"), "/"):
		r.Kind, r.Tag = KindDistTag, strings.TrimPrefix(more, "dist-tags/")
		if r.Tag == "" {
			r.Kind = KindDistTags
		}
	case more == "access" || more == "collaborators" || strings.HasPrefix(more, "access/"):
		r.Kind, r.Feature = KindUnsupported, "npm access is not supported; repository permissions are managed in the portal"
	default:
		return Route{}, apperr.New(apperr.NotFound, "unknown package endpoint")
	}
	return r, nil
}
