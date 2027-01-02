package maven

import (
	"regexp"
	"strconv"
	"strings"

	"example.com/packhouse/internal/model"
)

type item interface {
	compare(other item) int
	isNull() bool
}

type intItem string

type stringItem string

type listItem []item

var qualifierOrder = []string{"alpha", "beta", "milestone", "rc", "snapshot", "", "sp"}

var qualifierAliases = map[string]string{"ga": "", "final": "", "release": "", "cr": "rc"}

const releaseIndex = "5"

func newIntItem(s string) intItem {
	s = strings.TrimLeft(s, "0")
	return intItem(s)
}

func (i intItem) isNull() bool {
	return i == ""
}

func compareDigits(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func (i intItem) compare(other item) int {
	switch o := other.(type) {
	case nil:
		if i.isNull() {
			return 0
		}
		return 1
	case intItem:
		return compareDigits(string(i), string(o))
	default:
		return 1
	}
}

func newStringItem(s string, followedByDigit bool) stringItem {
	if followedByDigit && len(s) == 1 {
		switch s {
		case "a":
			s = "alpha"
		case "b":
			s = "beta"
		case "m":
			s = "milestone"
		}
	}
	if alias, ok := qualifierAliases[s]; ok {
		s = alias
	}
	return stringItem(s)
}

func comparableQualifier(q string) string {
	for i, known := range qualifierOrder {
		if known == q {
			return strconv.Itoa(i)
		}
	}
	return strconv.Itoa(len(qualifierOrder)) + "-" + q
}

func (s stringItem) isNull() bool {
	return s == ""
}

func (s stringItem) compare(other item) int {
	switch o := other.(type) {
	case nil:
		return strings.Compare(comparableQualifier(string(s)), releaseIndex)
	case stringItem:
		return strings.Compare(comparableQualifier(string(s)), comparableQualifier(string(o)))
	default:
		return -1
	}
}

func (l listItem) isNull() bool {
	return len(l) == 0
}

func (l listItem) compare(other item) int {
	switch o := other.(type) {
	case nil:
		if len(l) == 0 {
			return 0
		}
		return l[0].compare(nil)
	case intItem:
		return -1
	case stringItem:
		return 1
	case listItem:
		for i := 0; i < len(l) || i < len(o); i++ {
			var left, right item
			if i < len(l) {
				left = l[i]
			}
			if i < len(o) {
				right = o[i]
			}
			var r int
			switch {
			case left == nil && right == nil:
				r = 0
			case left == nil:
				r = -right.compare(nil)
			default:
				r = left.compare(right)
			}
			if r != 0 {
				return r
			}
		}
		return 0
	}
	return 0
}

func (l listItem) normalize() listItem {
	for i := len(l) - 1; i >= 0; i-- {
		if l[i].isNull() {
			l = append(l[:i], l[i+1:]...)
			continue
		}
		if _, ok := l[i].(listItem); !ok {
			break
		}
	}
	return l
}

func parseItem(isDigit bool, s string) item {
	if isDigit {
		return newIntItem(s)
	}
	return newStringItem(s, false)
}

type node struct {
	list     *listItem
	children []*node
	parent   *node
	index    int
}

func parseVersion(v string) listItem {
	v = strings.ToLower(v)
	root := &node{list: &listItem{}}
	cur := root
	add := func(it item) {
		*cur.list = append(*cur.list, it)
	}
	descend := func() {
		child := &node{list: &listItem{}, parent: cur, index: len(*cur.list)}
		*cur.list = append(*cur.list, nil)
		cur.children = append(cur.children, child)
		cur = child
	}
	isDigit := false
	start := 0
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '.':
			if i == start {
				add(intItem(""))
			} else {
				add(parseItem(isDigit, v[start:i]))
			}
			start = i + 1
		case c == '-':
			if i == start {
				add(intItem(""))
			} else {
				add(parseItem(isDigit, v[start:i]))
			}
			start = i + 1
			descend()
		case c >= '0' && c <= '9':
			if !isDigit && i > start {
				add(newStringItem(v[start:i], true))
				start = i
				descend()
			}
			isDigit = true
		default:
			if isDigit && i > start {
				add(parseItem(true, v[start:i]))
				start = i
				descend()
			}
			isDigit = false
		}
	}
	if len(v) > start {
		add(parseItem(isDigit, v[start:]))
	}
	return materialize(root)
}

func materialize(n *node) listItem {
	out := *n.list
	for _, c := range n.children {
		out[c.index] = materialize(c)
	}
	return out.normalize()
}

func CompareVersions(a, b string) int {
	return parseVersion(a).compare(parseVersion(b))
}

var timestampedSnapshot = regexp.MustCompile(`-\d{8}\.\d{6}-\d+$`)

var prereleaseQualifiers = map[string]bool{
	"alpha": true, "beta": true, "milestone": true, "rc": true, "cr": true, "preview": true, "pre": true, "ea": true, "dev": true,
}

var shortQualifiers = map[string]bool{"a": true, "b": true, "m": true}

func ReleaseType(v string) model.ReleaseType {
	if strings.HasSuffix(strings.ToUpper(v), "-SNAPSHOT") || timestampedSnapshot.MatchString(v) {
		return model.ReleaseSnapshot
	}
	if hasPreQualifier(parseVersion(v)) {
		return model.ReleasePrerelease
	}
	for _, tok := range strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return r == '.' || r == '-' || r == '_' }) {
		word := strings.TrimRight(tok, "0123456789")
		if prereleaseQualifiers[word] || (shortQualifiers[word] && len(word) < len(tok)) {
			return model.ReleasePrerelease
		}
	}
	return model.ReleaseStable
}
