package engine

import (
	"context"
	"sort"

	"example.com/packhouse/internal/apperr"
)

func SortMembers(ms []Member) []Member {
	out := append([]Member(nil), ms...)
	sort.SliceStable(out, func(i, j int) bool {
		hi, hj := out[i].Type == TypeHosted, out[j].Type == TypeHosted
		if hi != hj {
			return hi
		}
		return out[i].Priority < out[j].Priority
	})
	return out
}

type OpenOptions struct {
	Mutable   bool
	Expected  func(ctx context.Context, member Repository) (Checksums, error)
	Range     *ByteRange
	Sink      Sink
	CanRead   func(Repository) bool
	SkipProxy bool
}

func (e *Engine) Open(ctx context.Context, repo Repository, members []Repository, p string, opt OpenOptions) (Content, error) {
	switch repo.Type {
	case TypeHosted:
		return e.openThrough(ctx, repo, p, opt.Range, func() (Content, error) { return e.OpenHosted(ctx, repo, p, opt.Range) })
	case TypeProxy:
		return e.OpenProxy(ctx, repo, p, e.proxyOptions(repo, opt))
	case TypeGroup:
		return e.openGroup(ctx, members, p, opt)
	}
	return Content{}, apperr.New(apperr.Invalid, "unknown repository type")
}

func (e *Engine) proxyOptions(repo Repository, opt OpenOptions) ProxyOptions {
	po := ProxyOptions{Mutable: opt.Mutable, Range: opt.Range, Sink: opt.Sink}
	if opt.Expected != nil {
		po.Expected = func(ctx context.Context) (Checksums, error) { return opt.Expected(ctx, repo) }
	}
	return po
}

func (e *Engine) openGroup(ctx context.Context, members []Repository, p string, opt OpenOptions) (Content, error) {
	var firstErr error
	for _, m := range members {
		if m.Type == TypeGroup {
			continue
		}
		if m.Type == TypeProxy && opt.SkipProxy {
			continue
		}
		if opt.CanRead != nil && !opt.CanRead(m) {
			continue
		}
		c, err := e.Open(ctx, m, nil, p, opt)
		if err == nil {
			return c, nil
		}
		if apperr.Is(err, apperr.NotFound) {
			continue
		}
		if firstErr == nil {
			firstErr = err
		}
		if c.Streamed {
			return c, err
		}
	}
	if firstErr != nil {
		return Content{}, firstErr
	}
	return Content{}, apperr.New(apperr.NotFound, "file not found in any member")
}
