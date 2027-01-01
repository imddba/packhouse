package npm

import (
	"slices"
	"strings"
	"testing"
)

func TestValidVersion(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"0.0.0", "1.2.3", "1.2.3-beta.1", "1.2.3-0.x-y", "1.2.3+build.5", "10.20.30-rc.1+meta"} {
		if !ValidVersion(v) {
			t.Errorf("ValidVersion(%q) = false", v)
		}
	}
	for _, v := range []string{"", "1", "1.2", "v1.2.3", "01.2.3", "1.2.3-01", "1.2.3-", "1.2.3 ", "latest", "1.2.3-" + strings.Repeat("a", 260)} {
		if ValidVersion(v) {
			t.Errorf("ValidVersion(%q) = true", v)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	t.Parallel()
	ascending := []string{"not-a-version", "0.9.0", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0", "1.2.0", "1.10.0"}
	for i := 1; i < len(ascending); i++ {
		if CompareVersions(ascending[i-1], ascending[i]) >= 0 || CompareVersions(ascending[i], ascending[i-1]) <= 0 {
			t.Errorf("%s should sort before %s", ascending[i-1], ascending[i])
		}
	}
	if CompareVersions("1.0.0+a", "1.0.0+b") >= 0 {
		t.Error("build metadata breaks ties deterministically")
	}
	if CompareVersions("a", "b") >= 0 || CompareVersions("1.0.0", "1.0.0") != 0 {
		t.Error("invalid versions compare as strings")
	}
	shuffled := slices.Clone(ascending)
	slices.Reverse(shuffled)
	slices.SortFunc(shuffled, CompareVersions)
	if !slices.Equal(shuffled, ascending) {
		t.Errorf("sorted = %v", shuffled)
	}
}

func TestPrereleaseAndHighest(t *testing.T) {
	t.Parallel()
	if !Prerelease("1.0.0-rc.1") || Prerelease("1.0.0") || Prerelease("junk") {
		t.Error("Prerelease")
	}
	versions := []string{"1.0.0", "2.0.0-beta.1", "1.5.0", "junk"}
	if got := Highest(versions, true); got != "1.5.0" {
		t.Errorf("Highest stable = %s", got)
	}
	if got := Highest(versions, false); got != "2.0.0-beta.1" {
		t.Errorf("Highest = %s", got)
	}
	if got := Highest([]string{"1.0.0-rc.1", "1.0.0-rc.2"}, true); got != "1.0.0-rc.2" {
		t.Errorf("Highest without stable versions = %s", got)
	}
	if got := Highest(nil, true); got != "" {
		t.Errorf("Highest(nil) = %s", got)
	}
}

func TestValidTag(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"latest", "beta", "next", "release-2024", "v-next", "canary_1"} {
		if !ValidTag(tag) {
			t.Errorf("ValidTag(%q) = false", tag)
		}
	}
	for _, tag := range []string{"", "1.2.3", "v1.2.3", "^1.2.0", "~1", ">=2", "1.x", "*", "a/b", "a b", "50%", strings.Repeat("t", 129), " latest"} {
		if ValidTag(tag) {
			t.Errorf("ValidTag(%q) = true", tag)
		}
	}
}
