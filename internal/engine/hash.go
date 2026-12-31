package engine

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"

	"example.com/packhouse/internal/apperr"
)

type hashingReader struct {
	r      io.Reader
	limit  int64
	n      int64
	md5    hash.Hash
	sha1   hash.Hash
	sha256 hash.Hash
	sha512 hash.Hash
	w      io.Writer
}

func newHashingReader(r io.Reader, limit int64) *hashingReader {
	h := &hashingReader{
		r:      r,
		limit:  limit,
		md5:    md5.New(),
		sha1:   sha1.New(),
		sha256: sha256.New(),
		sha512: sha512.New(),
	}
	h.w = io.MultiWriter(h.md5, h.sha1, h.sha256, h.sha512)
	return h
}

func (h *hashingReader) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if n > 0 {
		h.n += int64(n)
		if h.limit > 0 && h.n > h.limit {
			return 0, apperr.New(apperr.TooLarge, "file exceeds the repository size limit")
		}
		_, _ = h.w.Write(p[:n])
	}
	return n, err
}

func (h *hashingReader) Size() int64 {
	return h.n
}

func (h *hashingReader) Sums() Checksums {
	return Checksums{
		SHA256: hex.EncodeToString(h.sha256.Sum(nil)),
		SHA1:   hex.EncodeToString(h.sha1.Sum(nil)),
		MD5:    hex.EncodeToString(h.md5.Sum(nil)),
		SHA512: hex.EncodeToString(h.sha512.Sum(nil)),
	}
}

func SumBytes(b []byte) Checksums {
	h := newHashingReader(nil, 0)
	_, _ = h.w.Write(b)
	h.n = int64(len(b))
	return h.Sums()
}
