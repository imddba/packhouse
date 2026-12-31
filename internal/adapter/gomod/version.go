package gomod

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

type Info struct {
	Version string    `json:"Version"`
	Time    time.Time `json:"Time"`
}

func (i Info) Marshal() []byte {
	b, _ := json.Marshal(struct {
		Version string
		Time    string
	}{i.Version, i.Time.UTC().Format(time.RFC3339)})
	return append(b, '\n')
}

func ParseInfo(b []byte) (Info, bool) {
	var raw struct {
		Version string
		Time    time.Time
	}
	if err := json.Unmarshal(b, &raw); err != nil || !semver.IsValid(raw.Version) {
		return Info{}, false
	}
	return Info{Version: raw.Version, Time: raw.Time}, true
}

func ParseList(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		if v := fields[0]; semver.IsValid(v) {
			out = append(out, v)
		}
	}
	return out
}

func MergeLists(lists ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range lists {
		for _, v := range l {
			if module.IsPseudoVersion(v) || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	semver.Sort(out)
	return out
}

func FormatList(versions []string) []byte {
	var b bytes.Buffer
	for _, v := range versions {
		b.WriteString(v)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func rank(v string) int {
	switch {
	case module.IsPseudoVersion(v):
		return 0
	case semver.Prerelease(v) != "":
		return 1
	}
	return 2
}

func Newer(a, b string) bool {
	if ra, rb := rank(a), rank(b); ra != rb {
		return ra > rb
	}
	return semver.Compare(a, b) > 0
}

func Latest(infos []Info) (Info, bool) {
	var best Info
	found := false
	for _, in := range infos {
		if !found || Newer(in.Version, best.Version) {
			best, found = in, true
		}
	}
	return best, found
}
