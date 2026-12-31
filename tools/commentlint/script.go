package main

import (
	"bytes"
	"errors"
	"slices"
)

var (
	errNotJSX           = errors.New("not a jsx element")
	errUnterminatedJSX  = errors.New("unterminated jsx element")
	errUnterminatedExpr = errors.New("unterminated expression")
	errUnbalanced       = errors.New("unbalanced closing brace")
)

var regexKeywords = []string{
	"return", "typeof", "instanceof", "in", "of", "new", "delete", "void",
	"throw", "case", "do", "else", "yield", "await",
}

type scriptLexer struct {
	src  []byte
	jsx  bool
	out  []comment
	expr bool
}

func scriptComments(src []byte, jsx bool) ([]comment, error) {
	l := &scriptLexer{src: src, jsx: jsx, expr: true}
	end, err := l.code(0, false)
	if err != nil {
		return nil, err
	}
	if end != len(src) {
		return nil, errUnbalanced
	}
	return l.out, nil
}

func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func (l *scriptLexer) add(start, end int) {
	l.out = append(l.out, comment{line: lineAt(l.src, start), text: string(l.src[start:end])})
}

func (l *scriptLexer) comment(i int) (int, bool, error) {
	if i+1 >= len(l.src) || l.src[i] != '/' {
		return i, false, nil
	}
	switch l.src[i+1] {
	case '/':
		end := bytes.IndexByte(l.src[i:], '\n')
		if end < 0 {
			end = len(l.src) - i
		}
		l.add(i, i+end)
		return i + end, true, nil
	case '*':
		next, err := blockComment(l.src, i)
		if err != nil {
			return 0, false, err
		}
		l.add(i, next)
		return next, true, nil
	}
	return i, false, nil
}

func (l *scriptLexer) code(i int, closing bool) (int, error) {
	depth := 0
	for i < len(l.src) {
		c := l.src[i]
		if next, ok, err := l.comment(i); err != nil {
			return 0, err
		} else if ok {
			i = next
			continue
		}
		switch {
		case isSpace(c):
			i++
		case c == '\'' || c == '"':
			next, err := quoted(l.src, i, c, true)
			if err != nil {
				return 0, err
			}
			i, l.expr = next, false
		case c == '`':
			next, err := l.template(i)
			if err != nil {
				return 0, err
			}
			i, l.expr = next, false
		case c == '/' && l.expr:
			next, err := l.regex(i)
			if err != nil {
				return 0, err
			}
			i, l.expr = next, false
		case c == '<' && l.expr && l.jsx:
			saved := len(l.out)
			next, err := l.element(i)
			if errors.Is(err, errNotJSX) {
				l.out = l.out[:saved]
				i++
				continue
			}
			if err != nil {
				return 0, err
			}
			i, l.expr = next, false
		case isIdentByte(c):
			start := i
			for i < len(l.src) && isIdentByte(l.src[i]) {
				i++
			}
			l.expr = slices.Contains(regexKeywords, string(l.src[start:i]))
		case c == '{':
			depth++
			i++
			l.expr = true
		case c == '}':
			if depth == 0 {
				if closing {
					return i, nil
				}
				return 0, errUnbalanced
			}
			depth--
			i++
			l.expr = false
		case c == ')' || c == ']':
			i++
			l.expr = false
		default:
			i++
			l.expr = true
		}
	}
	if closing {
		return 0, errUnterminatedExpr
	}
	return i, nil
}

func (l *scriptLexer) template(i int) (int, error) {
	for j := i + 1; j < len(l.src); j++ {
		switch {
		case l.src[j] == '\\':
			j++
		case l.src[j] == '`':
			return j + 1, nil
		case l.src[j] == '$' && j+1 < len(l.src) && l.src[j+1] == '{':
			l.expr = true
			end, err := l.code(j+2, true)
			if err != nil {
				return 0, err
			}
			j = end
		}
	}
	return 0, errUnterminatedString
}

func (l *scriptLexer) regex(i int) (int, error) {
	class := false
	for j := i + 1; j < len(l.src); j++ {
		switch l.src[j] {
		case '\\':
			j++
		case '\n':
			return 0, errUnterminatedString
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if class {
				continue
			}
			j++
			for j < len(l.src) && isIdentByte(l.src[j]) {
				j++
			}
			return j, nil
		}
	}
	return 0, errUnterminatedString
}

func (l *scriptLexer) skipSpaceAndComments(i int) (int, error) {
	for i < len(l.src) {
		if isSpace(l.src[i]) {
			i++
			continue
		}
		next, ok, err := l.comment(i)
		if err != nil {
			return 0, err
		}
		if !ok {
			return i, nil
		}
		i = next
	}
	return i, nil
}

func (l *scriptLexer) name(i int) int {
	for i < len(l.src) && (isIdentByte(l.src[i]) || l.src[i] == '.' || l.src[i] == ':' || l.src[i] == '-') {
		i++
	}
	return i
}

func (l *scriptLexer) braced(i int) (int, error) {
	l.expr = true
	end, err := l.code(i+1, true)
	if err != nil {
		return 0, err
	}
	return end + 1, nil
}

func (l *scriptLexer) element(i int) (int, error) {
	i++
	if i < len(l.src) && l.src[i] == '>' {
		return l.children(i + 1)
	}
	end := l.name(i)
	if end == i || !isLetter(l.src[i]) {
		return 0, errNotJSX
	}
	i = end
	first := true
	for {
		var err error
		if i, err = l.skipSpaceAndComments(i); err != nil {
			return 0, errNotJSX
		}
		if i >= len(l.src) {
			return 0, errNotJSX
		}
		switch c := l.src[i]; {
		case c == '/' && i+1 < len(l.src) && l.src[i+1] == '>':
			return i + 2, nil
		case c == '>':
			return l.children(i + 1)
		case c == '{':
			if i, err = l.braced(i); err != nil {
				return 0, errNotJSX
			}
		case isIdentByte(c):
			end := l.name(i)
			if first && string(l.src[i:end]) == "extends" {
				return 0, errNotJSX
			}
			if i, err = l.attrValue(end); err != nil {
				return 0, err
			}
		default:
			return 0, errNotJSX
		}
		first = false
	}
}

func (l *scriptLexer) attrValue(i int) (int, error) {
	j, err := l.skipSpaceAndComments(i)
	if err != nil || j >= len(l.src) || l.src[j] != '=' {
		return i, nil
	}
	j, err = l.skipSpaceAndComments(j + 1)
	if err != nil || j >= len(l.src) {
		return 0, errNotJSX
	}
	switch l.src[j] {
	case '"', '\'':
		end := bytes.IndexByte(l.src[j+1:], l.src[j])
		if end < 0 {
			return 0, errNotJSX
		}
		return j + 1 + end + 1, nil
	case '{':
		end, err := l.braced(j)
		if err != nil {
			return 0, errNotJSX
		}
		return end, nil
	case '<':
		return l.element(j)
	}
	return 0, errNotJSX
}

func (l *scriptLexer) children(i int) (int, error) {
	for i < len(l.src) {
		switch l.src[i] {
		case '<':
			if i+1 < len(l.src) && l.src[i+1] == '/' {
				end := bytes.IndexByte(l.src[i:], '>')
				if end < 0 {
					return 0, errUnterminatedJSX
				}
				return i + end + 1, nil
			}
			next, err := l.element(i)
			if err != nil {
				return 0, errUnterminatedJSX
			}
			i = next
		case '{':
			next, err := l.braced(i)
			if err != nil {
				return 0, err
			}
			i = next
		default:
			i++
		}
	}
	return 0, errUnterminatedJSX
}
