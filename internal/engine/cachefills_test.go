package engine

import (
	"slices"
	"testing"
)

func TestFillRecorderDedupesAndBounds(t *testing.T) {
	t.Parallel()
	f := NewFillRecorder(2)
	f.Record(1, 10, "a")
	f.Record(1, 10, "a")
	f.Record(1, 11, "b")
	f.Record(2, 12, "c")
	f.Record(1, 11, "b")
	fills, dropped := f.Drain()
	if dropped != 1 || len(fills) != 2 {
		t.Fatalf("drain: %+v dropped %d", fills, dropped)
	}
	paths := []string{fills[0].Path, fills[1].Path}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"a", "b"}) {
		t.Fatalf("paths: %v", paths)
	}
	f.Record(2, 12, "c")
	if fills, dropped := f.Drain(); dropped != 0 || len(fills) != 1 || fills[0] != (CacheFill{RepositoryID: 2, EntryID: 12, Path: "c"}) {
		t.Fatalf("second drain: %+v dropped %d", fills, dropped)
	}
	if fills, dropped := f.Drain(); dropped != 0 || len(fills) != 0 {
		t.Fatalf("empty drain: %+v dropped %d", fills, dropped)
	}
}
