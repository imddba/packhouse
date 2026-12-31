package engine

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
)

func TestSumBytesKnownDigests(t *testing.T) {
	t.Parallel()
	got := SumBytes([]byte("abc"))
	want := Checksums{
		MD5:    "900150983cd24fb0d6963f7d28e17f72",
		SHA1:   "a9993e364706816aba3e25717850c26c9cd0d89d",
		SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		SHA512: "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f",
	}
	if got != want {
		t.Fatalf("SumBytes = %+v, want %+v", got, want)
	}
}

func TestHashingReaderTracksSizeAndSums(t *testing.T) {
	t.Parallel()
	h := newHashingReader(strings.NewReader("abc"), 3)
	if _, err := io.ReadAll(h); err != nil {
		t.Fatal(err)
	}
	if h.Size() != 3 {
		t.Fatalf("Size = %d", h.Size())
	}
	if h.Sums() != SumBytes([]byte("abc")) {
		t.Fatal("streamed sums differ from SumBytes")
	}
}

func TestHashingReaderRejectsOversizedBody(t *testing.T) {
	t.Parallel()
	h := newHashingReader(bytes.NewReader(make([]byte, 10)), 4)
	_, err := io.ReadAll(h)
	if !apperr.Is(err, apperr.TooLarge) {
		t.Fatalf("error = %v, want too large", err)
	}
}

func TestHashingReaderWithoutLimitPassesErrorsThrough(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	h := newHashingReader(io.MultiReader(strings.NewReader("ab"), errReader{boom}), 0)
	_, err := io.ReadAll(h)
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want boom", err)
	}
	if h.Size() != 2 {
		t.Fatalf("Size = %d", h.Size())
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }
