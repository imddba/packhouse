package npm

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
)

type scanned struct {
	fields     map[string]string
	attachment string
}

func scanDocument(body string, budget int64) (scanned, error) {
	out := scanned{fields: map[string]string{}}
	s := newScanner(strings.NewReader(body), budget)
	first, err := s.next()
	if err != nil {
		return out, err
	}
	err = s.object(first, func(key string) error {
		if key != "data" {
			raw, err := s.value()
			out.fields[key] = string(raw)
			return err
		}
		c, err := s.next()
		if err != nil {
			return err
		}
		if c != '"' {
			return errMalformed
		}
		sr := &stringReader{s: s}
		b, err := io.ReadAll(io.LimitReader(sr, 3))
		if err != nil {
			return err
		}
		out.attachment = string(b)
		if err := sr.drain(); err != nil {
			return err
		}
		rest, err := io.ReadAll(sr)
		if err != nil || len(rest) != 0 {
			return errors.New("drained reader returned data")
		}
		return nil
	})
	return out, err
}

func TestScannerReadsValues(t *testing.T) {
	t.Parallel()
	body := ` { "s" : "a\"b\\" , "n": -1.5e3, "t":true, "z":null, "o": {"k": ["x", {"y": "}]"}]}, "e":{}, "a":[],` +
		`"data": "aGVs\/bG8\n\r", "after": 1 }`
	got, err := scanDocument(body, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"s": `"a\"b\\"`, "n": "-1.5e3", "t": "true", "z": "null", "o": `{"k": ["x", {"y": "}]"}]}`, "e": "{}", "a": "[]", "after": "1"}
	for k, v := range want {
		if got.fields[k] != v {
			t.Errorf("%s = %q, want %q", k, got.fields[k], v)
		}
	}
	if got.attachment != "aGV" {
		t.Errorf("attachment = %q", got.attachment)
	}
	empty, err := scanDocument(`{}`, 10)
	if err != nil || len(empty.fields) != 0 {
		t.Errorf("empty object = %+v %v", empty, err)
	}
	last, err := scanDocument(`{"n":1}`, 10)
	if err != nil || last.fields["n"] != "1" {
		t.Errorf("number before brace = %+v %v", last, err)
	}
}

func TestScannerRejectsMalformedBodies(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		``, `[]`, `{"a"}`, `{"a":1 "b":2}`, `{1:2}`, `{"a":tru}`, `{"a":{"b":}}`, `{"a":"x`, `{"a":[1,2`, `{"a":1`,
		`{"data":"ab\u0041"}`, `{"data":5}`, `{"data":"abc`, `{"data":"ab\`, `{"\u12":1}`, `{"a":1,`,
	} {
		if _, err := scanDocument(body, 1<<20); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("scan %q error = %v", body, err)
		}
	}
	if _, err := scanDocument(`{"key":"`+strings.Repeat("x", 100)+`"}`, 50); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("budget error = %v", err)
	}
	if _, err := scanDocument(`{"key":[`+strings.Repeat("1,", 100)+`1]}`, 50); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("budget error = %v", err)
	}
	if _, err := scanDocument(`{"key":`+strings.Repeat("1", 100)+`}`, 50); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("budget error = %v", err)
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestReadErrors(t *testing.T) {
	t.Parallel()
	if err := readErr(io.ErrUnexpectedEOF); !errors.Is(err, errMalformed) {
		t.Errorf("EOF = %v", err)
	}
	if err := readErr(apperr.New(apperr.Forbidden, "x")); !apperr.Is(err, apperr.Forbidden) {
		t.Errorf("app error = %v", err)
	}
	if err := readErr(&http.MaxBytesError{Limit: 1}); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("max bytes = %v", err)
	}
	if err := readErr(errors.New("boom")); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("other = %v", err)
	}
	rec := httptest.NewRecorder()
	body := http.MaxBytesReader(rec, io.NopCloser(strings.NewReader(`{"a":"`+strings.Repeat("x", 100)+`"}`)), 20)
	s := newScanner(body, 1<<20)
	first, _ := s.next()
	if err := s.object(first, func(string) error { _, err := s.value(); return err }); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("limited body = %v", err)
	}
	s = newScanner(failingReader{err: errors.New("network")}, 10)
	if _, err := s.next(); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("failing reader = %v", err)
	}
}

func TestBase64Decoder(t *testing.T) {
	t.Parallel()
	b, err := io.ReadAll(base64Decoder(strings.NewReader("aGVsbG8=")))
	if err != nil || string(b) != "hello" {
		t.Errorf("decode = %q %v", b, err)
	}
	if _, err := io.ReadAll(base64Decoder(strings.NewReader("!!!!"))); !apperr.Is(err, apperr.Invalid) {
		t.Errorf("invalid base64 = %v", err)
	}
	if _, err := io.ReadAll(base64Decoder(failingReader{err: apperr.New(apperr.TooLarge, "big")})); !apperr.Is(err, apperr.TooLarge) {
		t.Errorf("app errors pass through = %v", err)
	}
}
