package npm

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"example.com/packhouse/internal/apperr"
)

var errMalformed = apperr.New(apperr.Invalid, "request body is not a valid package document")

type scanner struct {
	br     *bufio.Reader
	budget int64
}

func newScanner(r io.Reader, budget int64) *scanner {
	return &scanner{br: bufio.NewReaderSize(r, 64<<10), budget: budget}
}

func (s *scanner) next() (byte, error) {
	for {
		c, err := s.br.ReadByte()
		if err != nil {
			return 0, readErr(err)
		}
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		}
		return c, nil
	}
}

func readErr(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errMalformed
	}
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return apperr.New(apperr.TooLarge, "request body is too large")
	}
	return apperr.Wrap(apperr.Invalid, "read request body", err)
}

func (s *scanner) object(first byte, fn func(key string) error) error {
	if first != '{' {
		return errMalformed
	}
	c, err := s.next()
	if err != nil {
		return err
	}
	if c == '}' {
		return nil
	}
	for {
		if c != '"' {
			return errMalformed
		}
		raw, err := s.stringRaw()
		if err != nil {
			return err
		}
		var key string
		if json.Unmarshal(raw, &key) != nil {
			return errMalformed
		}
		if c, err = s.next(); err != nil {
			return err
		}
		if c != ':' {
			return errMalformed
		}
		if err := fn(key); err != nil {
			return err
		}
		if c, err = s.next(); err != nil {
			return err
		}
		switch c {
		case '}':
			return nil
		case ',':
			if c, err = s.next(); err != nil {
				return err
			}
		default:
			return errMalformed
		}
	}
}

func (s *scanner) charge(n int) error {
	s.budget -= int64(n)
	if s.budget < 0 {
		return apperr.New(apperr.TooLarge, "package metadata is too large")
	}
	return nil
}

func (s *scanner) stringRaw() ([]byte, error) {
	buf := []byte{'"'}
	escaped := false
	for {
		c, err := s.br.ReadByte()
		if err != nil {
			return nil, readErr(err)
		}
		if err := s.charge(1); err != nil {
			return nil, err
		}
		buf = append(buf, c)
		switch {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '"':
			return buf, nil
		}
	}
}

func (s *scanner) value() (json.RawMessage, error) {
	c, err := s.next()
	if err != nil {
		return nil, err
	}
	return s.valueFrom(c)
}

func (s *scanner) valueFrom(first byte) (json.RawMessage, error) {
	switch first {
	case '"':
		return s.stringRaw()
	case '{', '[':
		buf := []byte{first}
		depth := 1
		for depth > 0 {
			c, err := s.br.ReadByte()
			if err != nil {
				return nil, readErr(err)
			}
			if c == '"' {
				str, err := s.stringRaw()
				if err != nil {
					return nil, err
				}
				buf = append(buf, str...)
				continue
			}
			if err := s.charge(1); err != nil {
				return nil, err
			}
			buf = append(buf, c)
			switch c {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
		if !json.Valid(buf) {
			return nil, errMalformed
		}
		return buf, nil
	}
	buf := []byte{first}
	for {
		c, err := s.br.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, readErr(err)
		}
		if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			_ = s.br.UnreadByte()
			break
		}
		if err := s.charge(1); err != nil {
			return nil, err
		}
		buf = append(buf, c)
	}
	if !json.Valid(buf) {
		return nil, errMalformed
	}
	return buf, nil
}

type stringReader struct {
	s    *scanner
	done bool
}

func (r *stringReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) {
		c, err := r.s.br.ReadByte()
		if err != nil {
			return n, readErr(err)
		}
		switch c {
		case '"':
			r.done = true
			if n == 0 {
				return 0, io.EOF
			}
			return n, nil
		case '\\':
			e, err := r.s.br.ReadByte()
			if err != nil {
				return n, readErr(err)
			}
			switch e {
			case '/':
				c = '/'
			case 'n', 'r':
				continue
			default:
				return n, errMalformed
			}
		}
		p[n] = c
		n++
	}
	return n, nil
}

func (r *stringReader) drain() error {
	_, err := io.Copy(io.Discard, r)
	return err
}
