package engine

import (
	"strings"

	"example.com/packhouse/internal/apperr"
)

const maxPathLength = 1024

func CleanPath(p string) (string, error) {
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", nil
	}
	if len(p) > maxPathLength {
		return "", apperr.New(apperr.Invalid, "path too long")
	}
	if strings.ContainsAny(p, "\x00\\") {
		return "", apperr.New(apperr.Invalid, "path contains forbidden characters")
	}
	trailing := strings.HasSuffix(p, "/")
	trimmed := strings.TrimSuffix(p, "/")
	for _, seg := range strings.Split(trimmed, "/") {
		switch seg {
		case "", ".", "..":
			return "", apperr.New(apperr.Invalid, "path contains an empty or relative segment")
		}
	}
	if trailing {
		return trimmed + "/", nil
	}
	return trimmed, nil
}

func ParentDirs(p string) []string {
	p = strings.TrimSuffix(p, "/")
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return nil
	}
	segs := strings.Split(p[:idx], "/")
	dirs := make([]string, 0, len(segs))
	for i := range segs {
		dirs = append(dirs, strings.Join(segs[:i+1], "/"))
	}
	return dirs
}

func ParentDir(p string) string {
	p = strings.TrimSuffix(p, "/")
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return ""
	}
	return p[:idx]
}

func BaseName(p string) string {
	p = strings.TrimSuffix(p, "/")
	return p[strings.LastIndex(p, "/")+1:]
}
