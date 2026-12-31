package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const profile = `mode: set
m/a/x.go:1.1,2.2 3 1
m/a/x.go:3.1,4.2 1 0
m/a/x.go:3.1,4.2 1 1
m/b/y.go:1.1,2.2 4 0
m/gen/z.go:1.1,2.2 10 0
`

func TestCheck(t *testing.T) {
	var out bytes.Buffer
	ok, err := check(strings.NewReader(profile), strings.NewReader("total 40\nm/a 90\n\nexclude m/gen\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatalf("expected pass:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "100.0% (min 90.0%) m/a") || strings.Contains(out.String(), "m/gen") {
		t.Fatalf("unexpected report:\n%s", out.String())
	}
	out.Reset()
	ok, err = check(strings.NewReader(profile), strings.NewReader("total 50\nm/b 10\nm/missing 1\nexclude m/gen\n"), &out)
	if err != nil || ok {
		t.Fatalf("expected failure, ok=%v err=%v", ok, err)
	}
	if !strings.Contains(out.String(), "no coverage data") {
		t.Fatalf("missing package not reported:\n%s", out.String())
	}
}

func TestCheckErrors(t *testing.T) {
	var out bytes.Buffer
	for _, rules := range []string{"total\n", "m/a x\n"} {
		if _, err := check(strings.NewReader(profile), strings.NewReader(rules), &out); err == nil {
			t.Errorf("rules %q: expected error", rules)
		}
	}
	for _, p := range []string{"m/a/x.go:1.1 3\n", "m/a/x.go:1.1,2.2 x 1\n"} {
		if _, err := check(strings.NewReader(p), strings.NewReader("total 1\n"), &out); err == nil {
			t.Errorf("profile %q: expected error", p)
		}
	}
	empty := result{}
	if empty.percent() != 100 {
		t.Fatal("empty package should count as covered")
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "p.out")
	good := filepath.Join(dir, "good")
	bad := filepath.Join(dir, "bad")
	for name, content := range map[string]string{p: profile, good: "total 1\n", bad: "total 99\n"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	cases := []struct {
		args []string
		want int
	}{
		{[]string{p, good}, 0},
		{[]string{p, bad}, 1},
		{[]string{p}, 2},
		{[]string{filepath.Join(dir, "none"), good}, 2},
		{[]string{p, filepath.Join(dir, "none")}, 2},
		{[]string{good, good}, 2},
	}
	for _, tc := range cases {
		if got := run(tc.args, &out, &errOut); got != tc.want {
			t.Errorf("run(%v) = %d, want %d", tc.args, got, tc.want)
		}
	}
}
