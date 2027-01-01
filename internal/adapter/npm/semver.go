package npm

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

func ValidVersion(v string) bool {
	return len(v) <= 256 && semverPattern.MatchString(v)
}

func CompareVersions(a, b string) int {
	va, vb := ValidVersion(a), ValidVersion(b)
	switch {
	case va && vb:
		if c := semver.Compare("v"+a, "v"+b); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	case va:
		return 1
	case vb:
		return -1
	}
	return strings.Compare(a, b)
}

func Prerelease(v string) bool {
	return ValidVersion(v) && semver.Prerelease("v"+v) != ""
}

func ValidTag(tag string) bool {
	if tag == "" || len(tag) > 128 || strings.ContainsAny(tag, "/%\\ \t\n") || strings.TrimSpace(tag) != tag {
		return false
	}
	if ValidVersion(strings.TrimPrefix(tag, "v")) || looksLikeRange(tag) {
		return false
	}
	return true
}

var rangePattern = regexp.MustCompile(`^[\^~<>=v\d.*xX|\- ]+$`)

func looksLikeRange(tag string) bool {
	return rangePattern.MatchString(tag) && strings.ContainsAny(tag, "0123456789*xX")
}

func Highest(versions []string, stableFirst bool) string {
	sorted := slices.Clone(versions)
	slices.SortFunc(sorted, CompareVersions)
	if stableFirst {
		for i := len(sorted) - 1; i >= 0; i-- {
			if ValidVersion(sorted[i]) && !Prerelease(sorted[i]) {
				return sorted[i]
			}
		}
	}
	if len(sorted) == 0 {
		return ""
	}
	return sorted[len(sorted)-1]
}
