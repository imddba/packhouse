package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"example.com/packhouse/internal/obs"
)

const maxUpstreamResumes = 3

var errNotResumable = errors.New("upstream did not resume the transfer")

type resumingBody struct {
	ctx       context.Context
	e         *Engine
	repo      Repository
	path      string
	body      io.ReadCloser
	owned     bool
	validator string
	total     int64
	read      int64
	resumes   int
}

func newResumingBody(ctx context.Context, e *Engine, repo Repository, p string, resp *http.Response) *resumingBody {
	validator := resp.Header.Get("ETag")
	if validator == "" || strings.HasPrefix(validator, "W/") {
		validator = resp.Header.Get("Last-Modified")
	}
	return &resumingBody{ctx: ctx, e: e, repo: repo, path: p, body: resp.Body, validator: validator, total: resp.ContentLength}
}

func (b *resumingBody) Read(p []byte) (int, error) {
	for {
		n, err := b.body.Read(p)
		b.read += int64(n)
		if err == nil || errors.Is(err, io.EOF) || !b.canResume() {
			return n, err
		}
		if rerr := b.resume(err); rerr != nil {
			return n, err
		}
		if n > 0 {
			return n, nil
		}
	}
}

func (b *resumingBody) Close() error {
	if b.owned {
		return b.body.Close()
	}
	return nil
}

func (b *resumingBody) canResume() bool {
	return b.validator != "" && b.resumes < maxUpstreamResumes && b.ctx.Err() == nil && (b.total < 0 || b.read < b.total)
}

func (b *resumingBody) resume(cause error) error {
	b.resumes++
	if b.owned {
		_ = b.body.Close()
	}
	b.body, b.owned = io.NopCloser(strings.NewReader("")), false
	resp, err := b.e.upstreams.do(b.ctx, b.repo, upstreamRequest{
		path:   b.path,
		rng:    &ByteRange{Start: b.read, End: -1},
		header: http.Header{"If-Range": {b.validator}},
	})
	if err != nil {
		return err
	}
	start, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
	if resp.StatusCode != http.StatusPartialContent || !ok || start != b.read || (b.total >= 0 && total != b.total) {
		_ = resp.Body.Close()
		return errNotResumable
	}
	b.e.log.WarnContext(b.ctx, "upstream transfer interrupted; resuming",
		obs.FieldRepo, b.repo.Name, obs.FieldPath, b.path, obs.FieldOffset, b.read, obs.FieldAttempt, b.resumes, obs.FieldError, cause)
	b.e.countUpstream(b.repo, "resumed")
	b.body, b.owned = resp.Body, true
	return nil
}

func parseContentRange(v string) (start, total int64, ok bool) {
	spec, found := strings.CutPrefix(v, "bytes ")
	if !found {
		return 0, 0, false
	}
	rng, size, found := strings.Cut(spec, "/")
	if !found {
		return 0, 0, false
	}
	first, _, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	total = -1
	if size != "*" {
		if total, err = strconv.ParseInt(size, 10, 64); err != nil {
			return 0, 0, false
		}
	}
	return start, total, true
}
