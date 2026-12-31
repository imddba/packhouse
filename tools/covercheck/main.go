package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

type block struct {
	stmts   int
	covered bool
}

type rules struct {
	total    float64
	packages map[string]float64
	exclude  []string
}

type result struct {
	pkg     string
	stmts   int
	covered int
}

func (r result) percent() float64 {
	if r.stmts == 0 {
		return 100
	}
	return float64(r.covered) * 100 / float64(r.stmts)
}

func parseRules(r io.Reader) (rules, error) {
	out := rules{packages: map[string]float64{}}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return out, fmt.Errorf("invalid rule %q", sc.Text())
		}
		if fields[0] == "exclude" {
			out.exclude = append(out.exclude, fields[1])
			continue
		}
		v, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return out, fmt.Errorf("invalid threshold %q", sc.Text())
		}
		if fields[0] == "total" {
			out.total = v
		} else {
			out.packages[fields[0]] = v
		}
	}
	return out, sc.Err()
}

func excluded(pkg string, prefixes []string) bool {
	for _, p := range prefixes {
		if pkg == p || strings.HasPrefix(pkg, p+"/") {
			return true
		}
	}
	return false
}

func parseProfile(r io.Reader, exclude []string) (map[string]result, error) {
	blocks := map[string]block{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, fmt.Errorf("invalid profile line %q", line)
		}
		stmts, err1 := strconv.Atoi(fields[1])
		count, err2 := strconv.Atoi(fields[2])
		if err := errors.Join(err1, err2); err != nil {
			return nil, fmt.Errorf("invalid profile line %q", line)
		}
		b := blocks[fields[0]]
		b.stmts = stmts
		b.covered = b.covered || count > 0
		blocks[fields[0]] = b
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	out := map[string]result{}
	for key, b := range blocks {
		file, _, _ := strings.Cut(key, ":")
		pkg := path.Dir(file)
		if excluded(pkg, exclude) {
			continue
		}
		r := out[pkg]
		r.pkg = pkg
		r.stmts += b.stmts
		if b.covered {
			r.covered += b.stmts
		}
		out[pkg] = r
	}
	return out, nil
}

func check(profile, thresholds io.Reader, w io.Writer) (bool, error) {
	rs, err := parseRules(thresholds)
	if err != nil {
		return false, err
	}
	pkgs, err := parseProfile(profile, rs.exclude)
	if err != nil {
		return false, err
	}
	names := make([]string, 0, len(pkgs))
	total := result{pkg: "total"}
	for name, r := range pkgs {
		names = append(names, name)
		total.stmts += r.stmts
		total.covered += r.covered
	}
	sort.Strings(names)
	ok := true
	report := func(r result, min float64) {
		status := "ok"
		if r.percent() < min {
			status = "FAIL"
			ok = false
		}
		_, _ = fmt.Fprintf(w, "%-4s %6.1f%% (min %4.1f%%) %s\n", status, r.percent(), min, r.pkg)
	}
	for _, name := range names {
		report(pkgs[name], rs.packages[name])
	}
	for name, min := range rs.packages {
		if _, found := pkgs[name]; !found {
			_, _ = fmt.Fprintf(w, "FAIL   no coverage data (min %4.1f%%) %s\n", min, name)
			ok = false
		}
	}
	report(total, rs.total)
	return ok, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		_, _ = fmt.Fprintln(stderr, "usage: covercheck <profile> <thresholds>")
		return 2
	}
	profile, err := os.Open(args[0])
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	defer func() { _ = profile.Close() }()
	thresholds, err := os.Open(args[1])
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	defer func() { _ = thresholds.Close() }()
	ok, err := check(profile, thresholds, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	if !ok {
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
