package main

import (
	"go/scanner"
	"go/token"
)

func goComments(src []byte) ([]comment, error) {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var errs scanner.ErrorList
	var s scanner.Scanner
	s.Init(file, src, func(pos token.Position, msg string) { errs.Add(pos, msg) }, scanner.ScanComments)
	var out []comment
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			out = append(out, comment{line: file.Line(pos), text: lit})
		}
	}
	if errs.Len() > 0 {
		return nil, errs.Err()
	}
	return out, nil
}
