package gomod

import (
	"strings"

	"golang.org/x/mod/module"

	"example.com/packhouse/internal/apperr"
)

type Kind int

const (
	KindList Kind = iota + 1
	KindLatest
	KindInfo
	KindMod
	KindZip
	KindSumDB
)

type Path struct {
	Kind       Kind
	Raw        string
	Module     string
	EscModule  string
	Version    string
	EscVersion string
	SumDBName  string
	SumDBPath  string
}

func (p Path) Canonical() bool {
	return p.Version != "" && module.CanonicalVersion(p.Version) == p.Version
}

func notFound() error {
	return apperr.New(apperr.NotFound, "not found")
}

func Parse(raw string) (Path, error) {
	if rest, ok := strings.CutPrefix(raw, "sumdb/"); ok {
		return parseSumDB(raw, rest)
	}
	if esc, ok := strings.CutSuffix(raw, "/@latest"); ok {
		return withModule(Path{Kind: KindLatest, Raw: raw}, esc)
	}
	esc, file, ok := strings.Cut(raw, "/@v/")
	if !ok || strings.Contains(file, "/") {
		return Path{}, notFound()
	}
	if file == "list" {
		return withModule(Path{Kind: KindList, Raw: raw}, esc)
	}
	var kind Kind
	var escVer string
	switch {
	case strings.HasSuffix(file, ".info"):
		kind, escVer = KindInfo, strings.TrimSuffix(file, ".info")
	case strings.HasSuffix(file, ".mod"):
		kind, escVer = KindMod, strings.TrimSuffix(file, ".mod")
	case strings.HasSuffix(file, ".zip"):
		kind, escVer = KindZip, strings.TrimSuffix(file, ".zip")
	default:
		return Path{}, notFound()
	}
	ver, err := module.UnescapeVersion(escVer)
	if err != nil || ver == "" {
		return Path{}, notFound()
	}
	p, err := withModule(Path{Kind: kind, Raw: raw, Version: ver, EscVersion: escVer}, esc)
	if err != nil {
		return Path{}, err
	}
	if kind != KindInfo && !p.Canonical() {
		return Path{}, notFound()
	}
	return p, nil
}

func withModule(p Path, esc string) (Path, error) {
	mod, err := module.UnescapePath(esc)
	if err != nil {
		return Path{}, notFound()
	}
	if err := module.CheckPath(mod); err != nil {
		return Path{}, notFound()
	}
	p.Module, p.EscModule = mod, esc
	return p, nil
}

func parseSumDB(raw, rest string) (Path, error) {
	name, sub, ok := strings.Cut(rest, "/")
	if !ok || name == "" || sub == "" {
		return Path{}, notFound()
	}
	switch {
	case sub == "supported", sub == "latest":
	case strings.HasPrefix(sub, "lookup/") && len(sub) > len("lookup/"):
	case strings.HasPrefix(sub, "tile/") && len(sub) > len("tile/"):
	default:
		return Path{}, notFound()
	}
	return Path{Kind: KindSumDB, Raw: raw, SumDBName: name, SumDBPath: sub}, nil
}

func (p Path) LookupModule() string {
	key, ok := strings.CutPrefix(p.SumDBPath, "lookup/")
	if !ok {
		return ""
	}
	esc, _, ok := strings.Cut(key, "@")
	if !ok {
		return ""
	}
	mod, err := module.UnescapePath(esc)
	if err != nil {
		return ""
	}
	return mod
}

func FilePath(mod, version, ext string) (string, error) {
	escMod, err := module.EscapePath(mod)
	if err != nil {
		return "", apperr.Wrap(apperr.Invalid, "invalid module path", err)
	}
	escVer, err := module.EscapeVersion(version)
	if err != nil {
		return "", apperr.Wrap(apperr.Invalid, "invalid version", err)
	}
	return escMod + "/@v/" + escVer + ext, nil
}
