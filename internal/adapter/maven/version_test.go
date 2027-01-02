package maven

import (
	"sort"
	"testing"

	"example.com/packhouse/internal/model"
)

func TestCompareVersionsOrdering(t *testing.T) {
	t.Parallel()
	ordered := []string{
		"1-alpha2", "1-alpha-123", "1-beta-2", "1-beta123", "1-m2", "1-m11", "1-rc", "1-cr2", "1-rc123",
		"1-SNAPSHOT", "1", "1-sp", "1-sp2", "1-sp123", "1-abc", "1-def", "1-pom-1", "1-1-snapshot",
		"1-1", "1-2", "1-123",
	}
	for i := 0; i < len(ordered); i++ {
		for j := i + 1; j < len(ordered); j++ {
			if c := CompareVersions(ordered[i], ordered[j]); c >= 0 {
				t.Errorf("CompareVersions(%q, %q) = %d, want < 0", ordered[i], ordered[j], c)
			}
			if c := CompareVersions(ordered[j], ordered[i]); c <= 0 {
				t.Errorf("CompareVersions(%q, %q) = %d, want > 0", ordered[j], ordered[i], c)
			}
		}
	}
}

func TestCompareVersionsEquality(t *testing.T) {
	t.Parallel()
	equal := [][2]string{
		{"1", "1.0"},
		{"1", "1.0.0"},
		{"1.0", "1.0.0"},
		{"1", "1-0"},
		{"1", "1.0-0"},
		{"1a", "1-a"},
		{"1a", "1.0-a"},
		{"1a", "1.0.0-a"},
		{"1.0a", "1-a"},
		{"1x", "1-x"},
		{"1-ga", "1"},
		{"1-final", "1"},
		{"1-release", "1"},
		{"1-cr", "1-rc"},
		{"1-a1", "1-alpha-1"},
		{"1-b2", "1-beta-2"},
		{"1-m3", "1-milestone-3"},
		{"1X", "1x"},
		{"1A", "1a"},
		{"1.0.0001", "1.0.1"},
	}
	for _, p := range equal {
		if c := CompareVersions(p[0], p[1]); c != 0 {
			t.Errorf("CompareVersions(%q, %q) = %d, want 0", p[0], p[1], c)
		}
	}
}

func TestCompareVersionsSortsRealisticLists(t *testing.T) {
	t.Parallel()
	got := []string{"2.0", "1.10", "1.2", "1.2-SNAPSHOT", "1.2.1", "1.9-rc1", "1.9", "10.0"}
	sort.Slice(got, func(i, j int) bool { return CompareVersions(got[i], got[j]) < 0 })
	want := []string{"1.2-SNAPSHOT", "1.2", "1.2.1", "1.9-rc1", "1.9", "1.10", "2.0", "10.0"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sorted = %v, want %v", got, want)
		}
	}
}

func TestCompareVersionsMixedItemKinds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1-1", -1},
		{"1.1", "1-1", 1},
		{"1-1", "1-sp", 1},
		{"1.0-alpha", "1.0.1", -1},
		{"", "", 0},
		{"1..2", "1.0.2", 0},
		{"1-", "1", 0},
		{"1.0.0.0.0.0.0.1", "1", 1},
	}
	for _, tc := range cases {
		got := CompareVersions(tc.a, tc.b)
		if sign(got) != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want sign %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

func TestReleaseType(t *testing.T) {
	t.Parallel()
	cases := map[string]model.ReleaseType{
		"1.0": model.ReleaseStable, "31.0-jre": model.ReleaseStable, "1.0.Final": model.ReleaseStable, "2.0-SNAPSHOT": model.ReleaseSnapshot,
		"2.0-20240101.123456-3": model.ReleaseSnapshot, "1.0-beta1": model.ReleasePrerelease, "1.0.0-M2": model.ReleasePrerelease,
		"1.0-rc.1": model.ReleasePrerelease, "1.0-alpha": model.ReleasePrerelease, "1.0-m": model.ReleaseStable, "5.0-ea": model.ReleasePrerelease,
		"1.0-snapshot": model.ReleaseSnapshot, "2.0-cr2": model.ReleasePrerelease, "1.0-a1": model.ReleasePrerelease, "1.0-b": model.ReleaseStable,
		"1.0-preview": model.ReleasePrerelease, "1.0-sp1": model.ReleaseStable, "1.0-jdk8": model.ReleaseStable,
	}
	for v, want := range cases {
		if got := ReleaseType(v); got != want {
			t.Errorf("ReleaseType(%q) = %q, want %q", v, got, want)
		}
	}
}
