package engine

import (
	"context"
	"io"

	"example.com/packhouse/internal/apperr"
)

type reindexKey struct{}

func WithReindex(ctx context.Context) context.Context {
	return context.WithValue(ctx, reindexKey{}, true)
}

func Reindexing(ctx context.Context) bool {
	v, _ := ctx.Value(reindexKey{}).(bool)
	return v
}

func (e *Engine) indexStored(ctx context.Context, repo Repository, p string, req PutRequest) (Checksums, int64, error) {
	info, err := e.blobs.Head(ctx, repo.Bucket, repo.ObjectKey(p))
	if apperr.Is(err, apperr.NotFound) {
		return e.upload(ctx, repo, p, req)
	}
	if err != nil {
		return Checksums{}, 0, err
	}
	hr := newHashingReader(req.Body, 0)
	if _, err := io.Copy(io.Discard, hr); err != nil {
		return Checksums{}, 0, apperr.Wrap(apperr.Unavailable, "read stored object", err)
	}
	if hr.Size() != info.Size {
		return Checksums{}, 0, apperr.New(apperr.ChecksumMismatch, "the indexed content differs from the stored object")
	}
	sums := hr.Sums()
	if field := sums.Mismatch(req.Expected); field != "" {
		return Checksums{}, 0, apperr.New(apperr.ChecksumMismatch, field+" checksum does not match the stored object")
	}
	return sums, hr.Size(), nil
}
