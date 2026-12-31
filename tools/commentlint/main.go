package main

import (
	"fmt"
	"io"
	"os"
)

func run(args []string, stdout, stderr io.Writer) int {
	roots := args
	if len(roots) == 0 {
		roots = []string{"."}
	}
	total := 0
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 2
		}
		var findings []Finding
		if info.IsDir() {
			findings, err = LintTree(os.DirFS(root), root)
		} else {
			var src []byte
			if src, err = os.ReadFile(root); err == nil {
				findings, err = LintFile(root, src)
			}
		}
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 2
		}
		for _, f := range findings {
			_, _ = fmt.Fprintf(stdout, "%s:%d: comment not allowed: %s\n", f.Path, f.Line, f.Text)
		}
		total += len(findings)
	}
	if total > 0 {
		_, _ = fmt.Fprintf(stderr, "commentlint: %d comment(s) found\n", total)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
