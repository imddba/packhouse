package engine

import "testing"

func TestParseContentRange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in           string
		start, total int64
		ok           bool
	}{
		{"bytes 100-199/200", 100, 200, true},
		{"bytes 0-9/*", 0, -1, true},
		{"items 0-9/10", 0, 0, false},
		{"bytes 0-9", 0, 0, false},
		{"bytes 09/10", 0, 0, false},
		{"bytes x-9/10", 0, 0, false},
		{"bytes 0-9/y", 0, 0, false},
	}
	for _, c := range cases {
		start, total, ok := parseContentRange(c.in)
		if ok != c.ok || (ok && (start != c.start || total != c.total)) {
			t.Errorf("parseContentRange(%q) = %d, %d, %v", c.in, start, total, ok)
		}
	}
}
