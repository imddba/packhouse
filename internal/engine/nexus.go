package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

type MigrationState = model.MigrationState

const (
	MigrationLocal       = model.MigrationLocal
	MigrationDualRead    = model.MigrationDualRead
	MigrationPassthrough = model.MigrationPassthrough
	nexusUpstreamKey     = "\x00nexus"
	modePassthrough      = "passthrough"
	modeDualRead         = "dual_read"
	packhouseTokenPrefix = "pkg_"
)

var hopHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Proxy-Connection": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
}

var droppedRequestHeaders = map[string]bool{"Host": true, "Cookie": true, "Authorization": true, "Content-Length": true, "X-Pkg-Client": true}

func (u *Upstreams) nexus(repo Repository) (*upstream, error) {
	base := repo.NexusURL()
	if base == "" {
		return nil, apperr.New(apperr.Unavailable, "repository "+repo.Name+" has no Nexus source configured")
	}
	cfg := ProxyConfig{UpstreamURL: base, Auth: repo.Config.Nexus.Auth(), Mode: ProxyOnline}
	return u.lookup(upstreamKey{repo: repo.ID, base: nexusUpstreamKey}, repo.Name, cfg)
}

func (e *Engine) countNexus(repo Repository, mode, result string) {
	if e.metrics != nil {
		e.metrics.NexusRequests.WithLabelValues(repo.Name, mode, result).Inc()
	}
}

func nexusMode(repo Repository) string {
	if repo.MigrationState() == MigrationPassthrough {
		return modePassthrough
	}
	return modeDualRead
}

func (e *Engine) OpenNexus(ctx context.Context, repo Repository, p string, rng *ByteRange) (Content, error) {
	mode := nexusMode(repo)
	up, err := e.upstreams.nexus(repo)
	if err != nil {
		e.countNexus(repo, mode, "error")
		return Content{}, err
	}
	resp, err := e.upstreams.send(ctx, up, upstreamRequest{path: p, rng: rng})
	if err != nil {
		e.countNexus(repo, mode, "error")
		if errors.Is(err, errUpstreamDown) || errors.Is(err, context.DeadlineExceeded) {
			return Content{}, apperr.Wrap(apperr.Unavailable, "nexus unavailable", err)
		}
		return Content{}, err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusNotFound, http.StatusGone:
		_ = resp.Body.Close()
		e.countNexus(repo, mode, "not_found")
		return Content{}, apperr.New(apperr.NotFound, "file not found in Nexus")
	default:
		_ = resp.Body.Close()
		e.countNexus(repo, mode, "error")
		return Content{}, apperr.New(apperr.BadGateway, "nexus returned status "+strconv.Itoa(resp.StatusCode))
	}
	e.countNexus(repo, mode, "forwarded")
	c := Content{
		Body:   resp.Body,
		Info:   ObjectInfo{Size: resp.ContentLength, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")},
		Source: repo.Name,
		Asset:  Asset{RepositoryID: repo.ID, Path: p, Size: resp.ContentLength},
	}
	if lm, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		c.Info.LastModified = lm
	}
	if rng != nil {
		if resp.StatusCode == http.StatusPartialContent {
			c.Asset.Size = totalFromContentRange(resp.Header.Get("Content-Range"), resp.ContentLength)
		} else {
			c.Body = sliceBody(resp.Body, *rng)
		}
	}
	return c, nil
}

func totalFromContentRange(v string, fallback int64) int64 {
	if i := strings.LastIndex(v, "/"); i >= 0 {
		if n, err := strconv.ParseInt(v[i+1:], 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

type slicedBody struct {
	io.Reader
	closer io.Closer
}

func (b slicedBody) Close() error {
	return b.closer.Close()
}

func sliceBody(body io.ReadCloser, rng ByteRange) io.ReadCloser {
	if _, err := io.CopyN(io.Discard, body, rng.Start); err != nil {
		return slicedBody{Reader: strings.NewReader(""), closer: body}
	}
	if rng.End < 0 {
		return body
	}
	return slicedBody{Reader: io.LimitReader(body, rng.End-rng.Start+1), closer: body}
}

func (e *Engine) ReadNexus(ctx context.Context, repo Repository, p string, limit int64) ([]byte, error) {
	c, err := e.OpenNexus(ctx, repo, p, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(c.Body, limit+1))
	if err != nil {
		return nil, apperr.Wrap(apperr.Unavailable, "nexus transfer failed", err)
	}
	if int64(len(data)) > limit {
		return nil, apperr.New(apperr.TooLarge, "nexus response is larger than expected")
	}
	return data, nil
}

func (e *Engine) ReadThrough(ctx context.Context, repo Repository, p string, limit int64, local func() ([]byte, error)) ([]byte, error) {
	switch repo.MigrationState() {
	case MigrationPassthrough:
		return e.ReadNexus(ctx, repo, p, limit)
	case MigrationDualRead:
		body, err := local()
		if apperr.Is(err, apperr.NotFound) {
			return e.ReadNexus(ctx, repo, p, limit)
		}
		return body, err
	}
	return local()
}

func (e *Engine) openThrough(ctx context.Context, repo Repository, p string, rng *ByteRange, local func() (Content, error)) (Content, error) {
	switch repo.MigrationState() {
	case MigrationPassthrough:
		return e.OpenNexus(ctx, repo, p, rng)
	case MigrationDualRead:
		c, err := local()
		if apperr.Is(err, apperr.NotFound) {
			return e.OpenNexus(ctx, repo, p, rng)
		}
		return c, err
	}
	return local()
}

type PassthroughRequest struct {
	Method        string
	RawPath       string
	RawQuery      string
	Header        http.Header
	Body          io.Reader
	ContentLength int64
}

func (e *Engine) Passthrough(ctx context.Context, repo Repository, in PassthroughRequest) (*http.Response, error) {
	up, err := e.upstreams.nexus(repo)
	if err != nil {
		e.countNexus(repo, modePassthrough, "error")
		return nil, err
	}
	target := up.base.String() + strings.TrimPrefix(in.RawPath, "/")
	if in.RawQuery != "" {
		target += "?" + in.RawQuery
	}
	var body io.Reader
	if in.Body != nil && in.ContentLength != 0 {
		body = in.Body
	}
	req, err := http.NewRequestWithContext(ctx, in.Method, target, body)
	if err != nil {
		e.countNexus(repo, modePassthrough, "error")
		return nil, apperr.Wrap(apperr.Invalid, "build nexus request", err)
	}
	if body != nil {
		req.ContentLength = in.ContentLength
	}
	for k, vs := range in.Header {
		ck := http.CanonicalHeaderKey(k)
		if hopHeaders[ck] || droppedRequestHeaders[ck] {
			continue
		}
		req.Header[ck] = append([]string(nil), vs...)
	}
	if v := in.Header.Get("Authorization"); v != "" && !packhouseCredential(v) {
		req.Header.Set("Authorization", v)
	} else if readMethod(in.Method) && repo.Config.Visibility != VisibilityPrivate {
		applyUpstreamAuth(req, up.cfg.Auth)
	}
	client := &http.Client{
		Transport:     up.client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := e.upstreams.roundTrip(ctx, up, client, req, true)
	if err != nil {
		e.countNexus(repo, modePassthrough, "error")
		e.log.WarnContext(ctx, "nexus passthrough failed", obs.FieldRepo, repo.Name, obs.FieldPath, in.RawPath, obs.FieldError, err)
		if errors.Is(err, errUpstreamDown) || errors.Is(err, context.DeadlineExceeded) {
			return nil, apperr.Wrap(apperr.Unavailable, "nexus unavailable", err)
		}
		return nil, err
	}
	switch {
	case resp.StatusCode >= 500:
		e.countNexus(repo, modePassthrough, "error")
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		e.countNexus(repo, modePassthrough, "not_found")
	default:
		e.countNexus(repo, modePassthrough, "forwarded")
	}
	return resp, nil
}

func (e *Engine) PassthroughResponseHeader(repo Repository, localBase string, src http.Header) http.Header {
	out := http.Header{}
	nexusBase := repo.NexusURL()
	for k, vs := range src {
		ck := http.CanonicalHeaderKey(k)
		if hopHeaders[ck] || ck == "Set-Cookie" {
			continue
		}
		out[ck] = append([]string(nil), vs...)
	}
	if loc := out.Get("Location"); loc != "" && nexusBase != "" {
		if rest, ok := strings.CutPrefix(loc, nexusBase); ok {
			out.Set("Location", localBase+rest)
		}
	}
	return out
}

func readMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead
}

func packhouseCredential(h string) bool {
	if v, ok := strings.CutPrefix(h, "Bearer "); ok {
		return strings.HasPrefix(strings.TrimSpace(v), packhouseTokenPrefix)
	}
	if v, ok := strings.CutPrefix(h, "Basic "); ok {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v))
		if err != nil {
			return false
		}
		_, pass, _ := strings.Cut(string(raw), ":")
		return strings.HasPrefix(pass, packhouseTokenPrefix)
	}
	return false
}
