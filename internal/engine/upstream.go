package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/obs"
)

const (
	defaultConnectTimeout = 5 * time.Second
	defaultReadTimeout    = 60 * time.Second
	defaultMaxConcurrency = 32
	breakerThreshold      = 3
	breakerOpenFor        = 60 * time.Second
)

type breaker struct {
	mu        sync.Mutex
	failures  int
	openUntil time.Time
	probing   bool
}

func (b *breaker) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failures < breakerThreshold {
		return true
	}
	if now.Before(b.openUntil) || b.probing {
		return false
	}
	b.probing = true
	return true
}

func (b *breaker) success() {
	b.mu.Lock()
	b.failures = 0
	b.probing = false
	b.mu.Unlock()
}

func (b *breaker) failure(now time.Time) {
	b.mu.Lock()
	b.failures++
	b.probing = false
	if b.failures >= breakerThreshold {
		b.openUntil = now.Add(breakerOpenFor)
	}
	b.mu.Unlock()
}

func (b *breaker) tripped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failures >= breakerThreshold
}

func (b *breaker) open(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failures >= breakerThreshold && now.Before(b.openUntil)
}

type upstream struct {
	repo    string
	cfg     ProxyConfig
	base    *url.URL
	client  *http.Client
	sem     chan struct{}
	breaker *breaker
}

type upstreamKey struct {
	repo int64
	base string
}

type Upstreams struct {
	mu        sync.Mutex
	clock     clock.Clock
	transport http.RoundTripper
	byRepo    map[upstreamKey]*upstream
}

func NewUpstreams(c clock.Clock, transport http.RoundTripper) *Upstreams {
	return &Upstreams{clock: c, transport: transport, byRepo: map[upstreamKey]*upstream{}}
}

func (u *Upstreams) get(repo Repository) (*upstream, error) {
	cfg := repo.Config.Proxy
	if cfg == nil || cfg.UpstreamURL == "" {
		return nil, apperr.New(apperr.Invalid, "proxy repository has no upstream configured")
	}
	return u.lookup(upstreamKey{repo: repo.ID}, repo.Name, *cfg)
}

func (u *Upstreams) getFor(repo Repository, baseURL string) (*upstream, error) {
	cfg := repo.Config.Proxy
	if cfg == nil {
		return nil, apperr.New(apperr.Invalid, "proxy repository has no upstream configured")
	}
	alt := *cfg
	alt.UpstreamURL = baseURL
	alt.Auth = UpstreamAuth{}
	return u.lookup(upstreamKey{repo: repo.ID, base: baseURL}, repo.Name, alt)
}

func (u *Upstreams) lookup(key upstreamKey, name string, cfg ProxyConfig) (*upstream, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if existing, ok := u.byRepo[key]; ok && sameConnection(existing.cfg, cfg) {
		existing.repo = name
		return existing, nil
	}
	base, err := url.Parse(strings.TrimSuffix(cfg.UpstreamURL, "/") + "/")
	if err != nil || base.Host == "" {
		return nil, apperr.New(apperr.Invalid, "proxy upstream URL is invalid")
	}
	up := &upstream{
		repo:    name,
		cfg:     cfg,
		base:    base,
		sem:     make(chan struct{}, positiveOr(cfg.MaxConcurrency, defaultMaxConcurrency)),
		breaker: &breaker{},
	}
	up.client = &http.Client{
		Transport:     u.transportFor(cfg),
		CheckRedirect: followRedirects(base, cfg.Auth),
	}
	u.byRepo[key] = up
	return up, nil
}

func sameConnection(a, b ProxyConfig) bool {
	a.DenyPaths, b.DenyPaths = nil, nil
	return reflect.DeepEqual(a, b)
}

func (u *Upstreams) transportFor(cfg ProxyConfig) http.RoundTripper {
	if u.transport != nil {
		return u.transport
	}
	connect := secondsOr(cfg.ConnectTimeoutSeconds, defaultConnectTimeout)
	t := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: connect, Control: refuseLinkLocal}).DialContext,
		TLSHandshakeTimeout:   connect,
		ResponseHeaderTimeout: secondsOr(cfg.ReadTimeoutSeconds, defaultReadTimeout),
		MaxIdleConnsPerHost:   positiveOr(cfg.MaxConcurrency, defaultMaxConcurrency),
		IdleConnTimeout:       90 * time.Second,
	}
	if cfg.HTTPProxy != "" {
		if pu, err := url.Parse(cfg.HTTPProxy); err == nil {
			t.Proxy = http.ProxyURL(pu)
		}
	}
	return t
}

func (u *Upstreams) BreakerOpen(repoID int64) bool {
	u.mu.Lock()
	up, ok := u.byRepo[upstreamKey{repo: repoID}]
	u.mu.Unlock()
	return ok && up.breaker.open(u.clock.Now())
}

func (u *Upstreams) Breakers() []obs.BreakerState {
	u.mu.Lock()
	defer u.mu.Unlock()
	index := map[[2]string]int{}
	var out []obs.BreakerState
	for _, up := range u.byRepo {
		k := [2]string{up.repo, up.base.Host}
		open := up.breaker.tripped()
		if i, ok := index[k]; ok {
			out[i].Open = out[i].Open || open
			continue
		}
		index[k] = len(out)
		out = append(out, obs.BreakerState{Repo: up.repo, Upstream: up.base.Host, Open: open})
	}
	return out
}

func followRedirects(base *url.URL, auth UpstreamAuth) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
			return fmt.Errorf("redirect to scheme %q refused", req.URL.Scheme)
		}
		if base.Scheme == "https" && req.URL.Scheme != "https" {
			return fmt.Errorf("redirect from https to %s refused", req.URL.Redacted())
		}
		if req.URL.Host != base.Host {
			req.Header.Del("Authorization")
			if auth.Type == "header" && auth.Header != "" {
				req.Header.Del(auth.Header)
			}
		}
		return nil
	}
}

func refuseLinkLocal(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return fmt.Errorf("connection to link-local address %s refused", host)
	}
	return nil
}

type upstreamRequest struct {
	method       string
	path         string
	etag         string
	lastModified string
	rng          *ByteRange
	header       http.Header
	body         io.Reader
	length       int64
}

var errUpstreamDown = errors.New("upstream unavailable")

func (u *Upstreams) do(ctx context.Context, repo Repository, r upstreamRequest) (*http.Response, error) {
	up, err := u.get(repo)
	if err != nil {
		return nil, err
	}
	return u.send(ctx, up, r)
}

func (u *Upstreams) send(ctx context.Context, up *upstream, r upstreamRequest) (*http.Response, error) {
	target := up.base.ResolveReference(&url.URL{Path: r.path})
	method := r.method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), r.body)
	if err != nil {
		return nil, apperr.Wrap(apperr.Invalid, "build upstream request", err)
	}
	if r.body != nil {
		req.ContentLength = r.length
	}
	for k, vs := range r.header {
		req.Header[k] = vs
	}
	applyUpstreamAuth(req, up.cfg.Auth)
	if r.etag != "" {
		req.Header.Set("If-None-Match", r.etag)
	}
	if r.lastModified != "" {
		req.Header.Set("If-Modified-Since", r.lastModified)
	}
	if r.rng != nil {
		req.Header.Set("Range", rangeHeader(*r.rng))
	}
	req.Header.Set("User-Agent", "packhouse")
	return u.roundTrip(ctx, up, up.client, req, false)
}

func rangeHeader(r ByteRange) string {
	if r.End < 0 {
		return fmt.Sprintf("bytes=%d-", r.Start)
	}
	return fmt.Sprintf("bytes=%d-%d", r.Start, r.End)
}

func (u *Upstreams) roundTrip(ctx context.Context, up *upstream, client *http.Client, req *http.Request, relayErrors bool) (*http.Response, error) {
	if !up.breaker.allow(u.clock.Now()) {
		return nil, fmt.Errorf("%w: circuit open", errUpstreamDown)
	}
	select {
	case up.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	resp, err := client.Do(req)
	if err != nil {
		<-up.sem
		up.breaker.failure(u.clock.Now())
		return nil, fmt.Errorf("%w: %w", errUpstreamDown, err)
	}
	if resp.StatusCode >= 500 {
		up.breaker.failure(u.clock.Now())
		if !relayErrors {
			_ = resp.Body.Close()
			<-up.sem
			return nil, fmt.Errorf("%w: status %d", errUpstreamDown, resp.StatusCode)
		}
	} else {
		up.breaker.success()
	}
	resp.Body = &releasingBody{ReadCloser: resp.Body, release: func() { <-up.sem }}
	return resp, nil
}

func applyUpstreamAuth(req *http.Request, a UpstreamAuth) {
	switch a.Type {
	case "basic":
		req.SetBasicAuth(a.Username, a.Password)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+a.Token)
	case "header":
		if a.Header != "" {
			req.Header.Set(a.Header, a.Value)
		}
	}
}

type releasingBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *releasingBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

func positiveOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func secondsOr(v int, def time.Duration) time.Duration {
	if v > 0 {
		return time.Duration(v) * time.Second
	}
	return def
}
