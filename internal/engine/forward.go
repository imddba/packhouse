package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"example.com/packhouse/internal/apperr"
)

type Forwarded struct {
	ContentType  string
	CacheControl string
	Size         int64
	Body         io.ReadCloser
}

func (e *Engine) Forward(ctx context.Context, repo Repository, baseURL, p string) (Forwarded, error) {
	if repo.Type != TypeProxy || repo.Config.Proxy == nil {
		return Forwarded{}, apperr.New(apperr.Invalid, "not a proxy repository")
	}
	if repo.Config.Proxy.Mode == ProxyCacheOnly {
		return Forwarded{}, apperr.New(apperr.NotFound, "repository is cache-only")
	}
	up, err := e.upstreams.getFor(repo, baseURL)
	if err != nil {
		return Forwarded{}, err
	}
	resp, err := e.upstreams.send(ctx, up, upstreamRequest{path: p})
	if err != nil {
		e.countUpstream(repo, "error")
		if errors.Is(err, errUpstreamDown) || errors.Is(err, context.DeadlineExceeded) {
			return Forwarded{}, apperr.Wrap(apperr.Unavailable, "upstream unavailable", err)
		}
		return Forwarded{}, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		e.countUpstream(repo, "forwarded")
		return Forwarded{
			ContentType:  resp.Header.Get("Content-Type"),
			CacheControl: resp.Header.Get("Cache-Control"),
			Size:         resp.ContentLength,
			Body:         resp.Body,
		}, nil
	case http.StatusNotFound, http.StatusGone:
		_ = resp.Body.Close()
		e.countUpstream(repo, "not_found")
		return Forwarded{}, apperr.New(apperr.NotFound, "not found upstream")
	}
	_ = resp.Body.Close()
	e.countUpstream(repo, "error")
	return Forwarded{}, apperr.New(apperr.BadGateway, "upstream returned status "+strconv.Itoa(resp.StatusCode))
}

func (e *Engine) ReadHosted(ctx context.Context, repo Repository, p string, limit int64) ([]byte, Asset, error) {
	a, err := e.FindVisibleAsset(ctx, repo, p)
	if err != nil {
		return nil, Asset{}, err
	}
	body, _, err := e.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(p), nil)
	if err != nil {
		return nil, Asset{}, err
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, Asset{}, apperr.Wrap(apperr.Unavailable, "storage read failed", err)
	}
	if int64(len(data)) > limit {
		return nil, Asset{}, apperr.New(apperr.TooLarge, "stored file is larger than expected")
	}
	return data, a, nil
}
