package main

import (
	"bytes"
	"errors"
	"regexp"
)

var (
	errUnterminatedComment = errors.New("unterminated block comment")
	errUnterminatedString  = errors.New("unterminated string literal")
)

func blockComment(src []byte, i int) (int, error) {
	end := bytes.Index(src[i+2:], []byte("*/"))
	if end < 0 {
		return 0, errUnterminatedComment
	}
	return i + 2 + end + 2, nil
}

func quoted(src []byte, i int, q byte, backslash bool) (int, error) {
	for j := i + 1; j < len(src); j++ {
		switch {
		case backslash && src[j] == '\\':
			j++
		case src[j] == q:
			if !backslash && j+1 < len(src) && src[j+1] == q {
				j++
				continue
			}
			return j + 1, nil
		}
	}
	return 0, errUnterminatedString
}

func cssComments(src []byte) ([]comment, error) {
	var out []comment
	for i := 0; i < len(src); {
		switch {
		case src[i] == '"' || src[i] == '\'':
			next, err := quoted(src, i, src[i], true)
			if err != nil {
				return nil, err
			}
			i = next
		case bytes.HasPrefix(src[i:], []byte("/*")):
			next, err := blockComment(src, i)
			if err != nil {
				return nil, err
			}
			out = append(out, comment{line: lineAt(src, i), text: string(src[i:next])})
			i = next
		default:
			i++
		}
	}
	return out, nil
}

var dollarTag = regexp.MustCompile(`^\$[A-Za-z_]*\$`)

func sqlComments(src []byte) ([]comment, error) {
	var out []comment
	for i := 0; i < len(src); {
		switch {
		case src[i] == '\'' || src[i] == '"' || src[i] == '`':
			next, err := quoted(src, i, src[i], false)
			if err != nil {
				return nil, err
			}
			i = next
		case src[i] == '$' && dollarTag.Match(src[i:]):
			tag := dollarTag.Find(src[i:])
			end := bytes.Index(src[i+len(tag):], tag)
			if end < 0 {
				return nil, errUnterminatedString
			}
			i += len(tag) + end + len(tag)
		case bytes.HasPrefix(src[i:], []byte("--")):
			end := bytes.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			out = append(out, comment{line: lineAt(src, i), text: string(src[i : i+end])})
			i += end
		case bytes.HasPrefix(src[i:], []byte("/*")):
			next, err := blockComment(src, i)
			if err != nil {
				return nil, err
			}
			out = append(out, comment{line: lineAt(src, i), text: string(src[i:next])})
			i = next
		default:
			i++
		}
	}
	return out, nil
}
