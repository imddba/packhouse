package model

import "testing"

func TestChecksumsMismatch(t *testing.T) {
	t.Parallel()
	got := Checksums{SHA256: "ABCD", SHA1: "ef01", MD5: "2345", SHA512: "6789"}
	cases := []struct {
		name     string
		expected Checksums
		want     string
	}{
		{"empty expectation", Checksums{}, ""},
		{"case insensitive match", Checksums{SHA256: "abcd", SHA1: "EF01"}, ""},
		{"sha256 differs", Checksums{SHA256: "abce"}, "sha256"},
		{"sha1 length differs", Checksums{SHA1: "ef0"}, "sha1"},
		{"md5 differs", Checksums{MD5: "2346"}, "md5"},
		{"sha512 differs", Checksums{SHA512: "678a"}, "sha512"},
	}
	for _, tc := range cases {
		if res := got.Mismatch(tc.expected); res != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, res, tc.want)
		}
	}
}

func TestPrincipalAndObjectKey(t *testing.T) {
	t.Parallel()
	if Anonymous().Name() != "anonymous" {
		t.Fatal("anonymous name")
	}
	if (Principal{Username: "alice"}).Name() != "alice" {
		t.Fatal("user name")
	}
	if key := (Repository{Name: "maven-releases"}).ObjectKey("a/b.jar"); key != "maven-releases/a/b.jar" {
		t.Fatalf("object key %q", key)
	}
}

func TestUpstreamNameCheckDefaultsToEnabled(t *testing.T) {
	t.Parallel()
	off := false
	if !(RepoConfig{}).UpstreamNameCheck() || (RepoConfig{NameCheck: &off}).UpstreamNameCheck() {
		t.Fatal("name check must default to enabled and honour an explicit false")
	}
}

func TestSameNameShieldFollowsTheFormatDefault(t *testing.T) {
	t.Parallel()
	on, off := true, false
	var none *GroupConfig
	if !none.ShieldEnabled(true) || none.ShieldEnabled(false) || !(&GroupConfig{}).ShieldEnabled(true) {
		t.Fatal("an unset shield must follow the format default")
	}
	if (&GroupConfig{SameNameShield: &off}).ShieldEnabled(true) || !(&GroupConfig{SameNameShield: &on}).ShieldEnabled(false) {
		t.Fatal("an explicit shield setting must win over the format default")
	}
}
