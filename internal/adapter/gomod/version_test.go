package gomod

import (
	"strings"
	"testing"
	"time"
)

func TestInfoRoundTrip(t *testing.T) {
	t.Parallel()
	in := Info{Version: "v1.2.3", Time: time.Date(2026, 6, 1, 12, 0, 0, 500, time.FixedZone("x", 3600))}
	body := in.Marshal()
	if string(body) != `{"Version":"v1.2.3","Time":"2026-06-01T11:00:00Z"}`+"\n" {
		t.Fatalf("Marshal = %s", body)
	}
	got, ok := ParseInfo(body)
	if !ok || got.Version != "v1.2.3" || !got.Time.Equal(time.Date(2026, 6, 1, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("ParseInfo = %+v %v", got, ok)
	}
	for _, bad := range []string{"", "{", `{"Version":"master"}`} {
		if _, ok := ParseInfo([]byte(bad)); ok {
			t.Errorf("ParseInfo(%q) succeeded", bad)
		}
	}
}

func TestListParsingMergingAndFormatting(t *testing.T) {
	t.Parallel()
	parsed := ParseList([]byte("v1.1.0\n\njunk\nv1.0.0 extra\r\nv0.0.0-20260101000000-abcdefabcdef\n"))
	if strings.Join(parsed, ",") != "v1.1.0,v1.0.0,v0.0.0-20260101000000-abcdefabcdef" {
		t.Fatalf("ParseList = %v", parsed)
	}
	merged := MergeLists(parsed, []string{"v1.0.0", "v2.0.0-beta.1", "v1.10.0"}, nil)
	if strings.Join(merged, ",") != "v1.0.0,v1.1.0,v1.10.0,v2.0.0-beta.1" {
		t.Fatalf("MergeLists = %v", merged)
	}
	if string(FormatList(merged[:2])) != "v1.0.0\nv1.1.0\n" || len(FormatList(nil)) != 0 {
		t.Fatalf("FormatList = %q", FormatList(merged[:2]))
	}
}

func TestLatestPrefersReleasesOverPrereleasesOverPseudoVersions(t *testing.T) {
	t.Parallel()
	pseudo := "v1.5.1-0.20260101000000-abcdefabcdef"
	cases := []struct {
		versions []string
		want     string
	}{
		{[]string{"v1.0.0", "v1.2.0", "v1.1.0"}, "v1.2.0"},
		{[]string{"v1.0.0", "v2.0.0-rc.1", pseudo}, "v1.0.0"},
		{[]string{"v2.0.0-rc.1", "v2.0.0-beta.1", pseudo}, "v2.0.0-rc.1"},
		{[]string{pseudo, "v0.0.0-20250101000000-abcdefabcdef"}, pseudo},
	}
	for _, c := range cases {
		infos := make([]Info, 0, len(c.versions))
		for _, v := range c.versions {
			infos = append(infos, Info{Version: v})
		}
		got, ok := Latest(infos)
		if !ok || got.Version != c.want {
			t.Errorf("Latest(%v) = %s, want %s", c.versions, got.Version, c.want)
		}
	}
	if _, ok := Latest(nil); ok {
		t.Error("Latest(nil) must report nothing")
	}
}
