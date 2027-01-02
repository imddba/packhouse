package pkgmeta

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"example.com/packhouse/internal/model"
)

const (
	MaxDescription  = 2048
	MaxLicense      = 255
	MaxURL          = 2048
	MaxDependencies = 500
	MaxKeywords     = 50
	MaxKeyword      = 64
	MaxAuthors      = 20
	MaxAuthor       = 255
	maxDepField     = 512
)

var shorthandHosts = map[string]string{
	"github":    "github.com",
	"gitlab":    "gitlab.com",
	"bitbucket": "bitbucket.org",
}

func Clip(s string, limit int) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, "\uFFFD"))
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimSpace(cut)
}

func WebURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > MaxURL {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func RepositoryURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxURL {
		return ""
	}
	raw = strings.TrimPrefix(raw, "scm:")
	if strings.HasPrefix(raw, "git:") && !strings.HasPrefix(raw, "git://") {
		raw = strings.TrimPrefix(raw, "git:")
	}
	raw = strings.TrimPrefix(raw, "git+")
	if host, rest, ok := strings.Cut(raw, ":"); ok && shorthandHosts[host] != "" && !strings.HasPrefix(rest, "//") {
		raw = "https://" + shorthandHosts[host] + "/" + rest
	} else if !strings.Contains(raw, ":") && strings.Count(raw, "/") == 1 {
		raw = "https://github.com/" + raw
	} else if user, rest, ok := strings.Cut(raw, "@"); ok && !strings.Contains(user, "/") && !strings.Contains(raw, "://") {
		host, p, _ := strings.Cut(rest, ":")
		raw = "ssh://" + host + "/" + strings.TrimPrefix(p, "/")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	switch u.Scheme {
	case "ssh", "git":
		u.Host = u.Hostname()
	case "http", "https":
	default:
		return ""
	}
	u.Scheme, u.User, u.RawQuery, u.Fragment = "https", nil, "", ""
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git")
	if u.Path == "" {
		return ""
	}
	return WebURL(u.String())
}

func Dependencies(in []model.Dependency) []model.Dependency {
	out := make([]model.Dependency, 0, min(len(in), MaxDependencies))
	for _, d := range in {
		d.Name = Clip(d.Name, maxDepField)
		d.Version = Clip(d.Version, maxDepField)
		d.Scope = Clip(d.Scope, 64)
		if d.Name == "" {
			continue
		}
		out = append(out, d)
		if len(out) == MaxDependencies {
			break
		}
	}
	return out
}

func Names(in []string, limit, size int) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = Clip(s, size)
		key := strings.ToLower(s)
		if s == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
		if len(out) == limit {
			break
		}
	}
	return out
}

func Normalize(d model.VersionDetails) model.VersionDetails {
	d.Description = Clip(d.Description, MaxDescription)
	d.License = Clip(d.License, MaxLicense)
	d.Homepage = WebURL(d.Homepage)
	d.RepositoryURL = WebURL(d.RepositoryURL)
	d.Dependencies = Dependencies(d.Dependencies)
	d.Keywords = Names(d.Keywords, MaxKeywords, MaxKeyword)
	d.Authors = Names(d.Authors, MaxAuthors, MaxAuthor)
	d.Deprecated = Clip(d.Deprecated, MaxDescription)
	for i := range d.Retractions {
		d.Retractions[i].Rationale = Clip(d.Retractions[i].Rationale, MaxDescription)
	}
	return d
}
