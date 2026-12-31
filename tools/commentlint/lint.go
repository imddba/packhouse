package main

import (
	"bytes"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Finding struct {
	Path string
	Line int
	Text string
}

type comment struct {
	line int
	text string
}

var (
	goDirective     = regexp.MustCompile(`^//(go:(build|embed|generate) \S.*|nolint:[a-z0-9]+(,[a-z0-9]+)*)$`)
	tsDirective     = regexp.MustCompile(`^(/// <reference [^>]*/>|// oxlint-disable-next-line [a-z0-9@/_-]+(, ?[a-z0-9@/_-]+)*|// @ts-expect-error)$`)
	sqlDirective    = regexp.MustCompile(`^-- \+goose (Up|Down|StatementBegin|StatementEnd|NO TRANSACTION)$`)
	generatedMarker = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)
)

var skippedDirs = []string{".git", "node_modules", "testdata", "fixtures", "dist", "coverage", "target"}

var skippedPaths = []string{"web/src/components/ui"}

func lexerFor(path string) func([]byte) ([]comment, error) {
	switch filepath.Ext(path) {
	case ".go":
		return goComments
	case ".ts", ".mts", ".cts":
		return func(src []byte) ([]comment, error) { return scriptComments(src, false) }
	case ".tsx":
		return func(src []byte) ([]comment, error) { return scriptComments(src, true) }
	case ".css":
		return cssComments
	case ".sql":
		return sqlComments
	}
	return nil
}

func allowed(path, text string) bool {
	switch filepath.Ext(path) {
	case ".go":
		return goDirective.MatchString(text)
	case ".sql":
		return sqlDirective.MatchString(text)
	case ".css":
		return false
	}
	return tsDirective.MatchString(text)
}

func LintFile(path string, src []byte) ([]Finding, error) {
	lex := lexerFor(path)
	if lex == nil {
		return nil, nil
	}
	if filepath.Ext(path) == ".go" && generatedMarker.Match(src) {
		return nil, nil
	}
	comments, err := lex(src)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, c := range comments {
		text := strings.TrimRight(c.text, " \t\r")
		if allowed(path, text) {
			continue
		}
		out = append(out, Finding{Path: path, Line: c.line, Text: firstLine(text)})
	}
	return out, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " ..."
	}
	return s
}

func Skipped(root, path string, dir bool) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	if dir && slices.Contains(skippedDirs, filepath.Base(path)) {
		return true
	}
	for _, p := range skippedPaths {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}

func LintTree(fsys fs.FS, root string) ([]Finding, error) {
	var out []Finding
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		full := filepath.Join(root, p)
		if p != "." && Skipped(root, full, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || lexerFor(p) == nil {
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		found, err := LintFile(full, src)
		if err != nil {
			return &lexError{path: full, err: err}
		}
		out = append(out, found...)
		return nil
	})
	return out, err
}

type lexError struct {
	path string
	err  error
}

func (e *lexError) Error() string { return e.path + ": " + e.err.Error() }

func (e *lexError) Unwrap() error { return e.err }

func lineAt(src []byte, offset int) int {
	return bytes.Count(src[:offset], []byte{'\n'}) + 1
}
