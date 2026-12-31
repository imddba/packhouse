package engine

import (
	"reflect"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
)

func TestCleanPathAcceptsAndNormalizes(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":                "",
		"/":               "",
		"a":               "a",
		"/a/b/c.jar":      "a/b/c.jar",
		"a/b/":            "a/b/",
		"/com/example/x/": "com/example/x/",
	}
	for in, want := range cases {
		got, err := CleanPath(in)
		if err != nil {
			t.Fatalf("CleanPath(%q) error: %v", in, err)
		}
		if got != want {
			t.Fatalf("CleanPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanPathRejectsUnsafeInput(t *testing.T) {
	t.Parallel()
	bad := []string{
		strings.Repeat("a", maxPathLength+1),
		"a\x00b",
		"a\\b",
		"a//b",
		"a/./b",
		"a/../b",
		"..",
		"a/b//",
	}
	for _, in := range bad {
		if _, err := CleanPath(in); !apperr.Is(err, apperr.Invalid) {
			t.Fatalf("CleanPath(%q) error = %v, want invalid", in, err)
		}
	}
}

func TestParentDirsListsEveryAncestor(t *testing.T) {
	t.Parallel()
	if got := ParentDirs("file.jar"); got != nil {
		t.Fatalf("ParentDirs(top-level) = %v, want nil", got)
	}
	want := []string{"com", "com/example", "com/example/lib"}
	if got := ParentDirs("com/example/lib/file.jar"); !reflect.DeepEqual(got, want) {
		t.Fatalf("ParentDirs = %v, want %v", got, want)
	}
	if got := ParentDirs("com/example/"); !reflect.DeepEqual(got, []string{"com"}) {
		t.Fatalf("ParentDirs(dir) = %v", got)
	}
}

func TestParentDirAndBaseName(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, parent, base string }{
		{"file.jar", "", "file.jar"},
		{"a/b/file.jar", "a/b", "file.jar"},
		{"a/b/", "a", "b"},
	}
	for _, c := range cases {
		if got := ParentDir(c.in); got != c.parent {
			t.Fatalf("ParentDir(%q) = %q, want %q", c.in, got, c.parent)
		}
		if got := BaseName(c.in); got != c.base {
			t.Fatalf("BaseName(%q) = %q, want %q", c.in, got, c.base)
		}
	}
}

func TestNameAllowedMatchesGlobPatterns(t *testing.T) {
	t.Parallel()
	if !NameAllowed(nil, "anything") {
		t.Fatal("empty pattern list must allow every name")
	}
	patterns := []string{"com.example.*", "[", "org.acme"}
	cases := map[string]bool{
		"com.example.lib": true,
		"org.acme":        true,
		"org.other":       false,
		"[":               false,
	}
	for name, want := range cases {
		if got := NameAllowed(patterns, name); got != want {
			t.Fatalf("NameAllowed(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSortMembersPutsHostedFirstThenPriority(t *testing.T) {
	t.Parallel()
	in := []Member{
		{RepositoryID: 1, Type: TypeProxy, Priority: 1},
		{RepositoryID: 2, Type: TypeHosted, Priority: 30},
		{RepositoryID: 3, Type: TypeHosted, Priority: 10},
		{RepositoryID: 4, Type: TypeProxy, Priority: 0},
	}
	got := SortMembers(in)
	var ids []int64
	for _, m := range got {
		ids = append(ids, m.RepositoryID)
	}
	if !reflect.DeepEqual(ids, []int64{3, 2, 4, 1}) {
		t.Fatalf("order = %v", ids)
	}
	if in[0].RepositoryID != 1 {
		t.Fatal("SortMembers must not reorder its input")
	}
}
