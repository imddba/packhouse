package maven

import "testing"

func TestGuessExtension(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"lib.jar":      "jar",
		"dist.tar.gz":  "tar.gz",
		"dist.tar.bz2": "tar.bz2",
		"dist.tar.xz":  "tar.xz",
		"archive.zip":  "zip",
		"README":       "",
		"trailing.":    "",
		"a.b.c.pom":    "pom",
		".hidden":      "hidden",
	}
	for in, want := range cases {
		if got := guessExtension(in); got != want {
			t.Errorf("guessExtension(%q) = %q, want %q", in, got, want)
		}
	}
}
