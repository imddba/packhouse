package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

const (
	defaultMetadataTTL = 300 * time.Second
	defaultNegativeTTL = 60 * time.Second
	defaultStaleGrace  = 24 * time.Hour
	fetchLeaseFor      = 2 * time.Minute
	leaseWaitStep      = 250 * time.Millisecond
	leaseWaitMax       = 30 * time.Second
	holdBackSize       = 32 * 1024
)

type Sink interface {
	Begin(info ObjectInfo) error
	Write(p []byte) error
	Abort()
}

type ProxyOptions struct {
	Mutable  bool
	Expected func(ctx context.Context) (Checksums, error)
	Range    *ByteRange
	Sink     Sink
}

func ttls(cfg *ProxyConfig) (metadata, negative, grace time.Duration) {
	if cfg == nil {
		return defaultMetadataTTL, defaultNegativeTTL, defaultStaleGrace
	}
	return secondsOr(cfg.MetadataTTLSeconds, defaultMetadataTTL),
		secondsOr(cfg.NegativeTTLSeconds, defaultNegativeTTL),
		secondsOr(cfg.StaleGraceSeconds, defaultStaleGrace)
}

func (e *Engine) OpenProxy(ctx context.Context, repo Repository, p string, opt ProxyOptions) (Content, error) {
	if repo.Type != TypeProxy {
		return Content{}, apperr.New(apperr.Invalid, "not a proxy repository")
	}
	if repo.MigrationState() == MigrationPassthrough {
		return e.OpenNexus(ctx, repo, p, opt.Range)
	}
	if err := e.deniedPath(ctx, repo, p); err != nil {
		return Content{}, err
	}
	if err := e.internalNamespace(ctx, repo, p); err != nil {
		return Content{}, err
	}
	entry, err := e.store.FindProxyEntry(ctx, repo.ID, p)
	found := err == nil && !entry.FetchedAt.IsZero()
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		return Content{}, err
	}
	now := e.clock.Now()
	if found && fresh(entry, now) {
		if entry.Negative {
			e.countCache(repo, "negative_hit")
			return Content{}, apperr.New(apperr.NotFound, "file not found upstream")
		}
		c, err := e.openCached(ctx, repo, entry, opt.Range)
		if err == nil {
			e.countCache(repo, "hit")
			return c, nil
		}
		if !apperr.Is(err, apperr.NotFound) {
			return Content{}, err
		}
		found = false
	}
	if repo.Config.Proxy != nil && repo.Config.Proxy.Mode == ProxyCacheOnly {
		if found && !entry.Negative {
			return e.openCached(ctx, repo, entry, opt.Range)
		}
		return Content{}, apperr.New(apperr.NotFound, "file not cached and repository is cache-only")
	}
	e.countCache(repo, "miss")
	key := strconv.FormatInt(repo.ID, 10) + "\x00" + p
	streamed := false
	_, ferr, _ := e.flights.Do(key, func() (any, error) {
		s, err := e.fetchWithLease(ctx, repo, p, entry, found, opt)
		streamed = s
		return nil, err
	})
	if streamed {
		return Content{Source: repo.Name, Streamed: true}, nil
	}
	if ferr != nil {
		return e.fallback(ctx, repo, p, ferr, opt.Range)
	}
	return e.openFresh(ctx, repo, p, opt.Range)
}

func fresh(entry ProxyEntry, now time.Time) bool {
	if entry.Negative || entry.Mutable {
		return now.Before(entry.ExpiresAt)
	}
	return true
}

func (e *Engine) openFresh(ctx context.Context, repo Repository, p string, rng *ByteRange) (Content, error) {
	entry, err := e.store.FindProxyEntry(ctx, repo.ID, p)
	if err != nil || entry.FetchedAt.IsZero() {
		return Content{}, apperr.New(apperr.Unavailable, "upstream fetch did not complete")
	}
	if entry.Negative {
		return Content{}, apperr.New(apperr.NotFound, "file not found upstream")
	}
	return e.openCached(ctx, repo, entry, rng)
}

func (e *Engine) openCached(ctx context.Context, repo Repository, entry ProxyEntry, rng *ByteRange) (Content, error) {
	body, info, err := e.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(entry.Path), rng)
	if err != nil {
		return Content{}, err
	}
	if info.ContentType == "" {
		info.ContentType = entry.ContentType
	}
	e.cached.Record(repo.ID, entry.ID)
	return Content{
		Asset:  Asset{RepositoryID: repo.ID, ID: entry.ID, Path: entry.Path, Size: entry.Size, Checksums: Checksums{SHA256: entry.SHA256, SHA1: entry.SHA1}},
		Body:   body,
		Info:   info,
		Source: repo.Name,
		ETag:   entry.ETag,
	}, nil
}

func (e *Engine) fallback(ctx context.Context, repo Repository, p string, cause error, rng *ByteRange) (Content, error) {
	if apperr.Is(cause, apperr.NotFound) || apperr.Is(cause, apperr.ChecksumMismatch) {
		return Content{}, cause
	}
	entry, err := e.store.FindProxyEntry(ctx, repo.ID, p)
	if err == nil && !entry.FetchedAt.IsZero() && !entry.Negative {
		_, _, grace := ttls(repo.Config.Proxy)
		if e.clock.Now().Before(entry.ExpiresAt.Add(grace)) {
			c, oerr := e.openCached(ctx, repo, entry, rng)
			if oerr == nil {
				e.countCache(repo, "stale")
				c.Stale = true
				return c, nil
			}
		}
	}
	if errors.Is(cause, errUpstreamDown) || errors.Is(cause, context.DeadlineExceeded) {
		return Content{}, apperr.Wrap(apperr.Unavailable, "upstream unavailable and file not cached", cause)
	}
	return Content{}, cause
}

func (e *Engine) fetchWithLease(ctx context.Context, repo Repository, p string, entry ProxyEntry, found bool, opt ProxyOptions) (bool, error) {
	owner := e.nodeID
	now := e.clock.Now()
	got, err := e.store.AcquireFetchLease(ctx, repo.ID, p, owner, now, now.Add(fetchLeaseFor))
	if err != nil {
		return false, err
	}
	if !got {
		if e.waitForPeer(ctx, repo, p, entry.FetchedAt) {
			return false, nil
		}
	}
	defer func() {
		if rerr := e.store.ReleaseFetchLease(context.WithoutCancel(ctx), repo.ID, p, owner); rerr != nil {
			e.log.WarnContext(ctx, "release fetch lease failed", obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldError, rerr)
		}
	}()
	return e.fetch(ctx, repo, p, entry, found, opt)
}

func (e *Engine) waitForPeer(ctx context.Context, repo Repository, p string, before time.Time) bool {
	sleep := e.clock.Sleep
	for waited := time.Duration(0); waited < leaseWaitMax; waited += leaseWaitStep {
		if err := sleep(ctx, leaseWaitStep); err != nil {
			return false
		}
		cur, err := e.store.FindProxyEntry(ctx, repo.ID, p)
		if err == nil && cur.FetchedAt.After(before) {
			return true
		}
		if err == nil && cur.LeaseUntil == nil {
			return false
		}
	}
	return false
}

func (e *Engine) fetch(ctx context.Context, repo Repository, p string, entry ProxyEntry, found bool, opt ProxyOptions) (bool, error) {
	req := upstreamRequest{path: p}
	if found && !entry.Negative {
		req.etag = entry.ETag
		req.lastModified = entry.LastModified
	}
	resp, err := e.upstreams.do(ctx, repo, req)
	if err != nil {
		e.countUpstream(repo, "error")
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	metaTTL, negTTL, _ := ttls(repo.Config.Proxy)
	now := e.clock.Now()
	switch {
	case resp.StatusCode == http.StatusNotModified && found && !entry.Negative:
		e.countUpstream(repo, "not_modified")
		entry.ExpiresAt = now.Add(metaTTL)
		_, err := e.store.SaveProxyEntry(ctx, entry)
		return false, err
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		e.countUpstream(repo, "not_found")
		if found && !entry.Negative {
			entry.ExpiresAt = now.Add(metaTTL)
			_, err := e.store.SaveProxyEntry(ctx, entry)
			return false, err
		}
		_, err := e.store.SaveProxyEntry(ctx, ProxyEntry{
			RepositoryID: repo.ID, Path: p, Mutable: opt.Mutable, Negative: true,
			FetchedAt: now, ExpiresAt: now.Add(negTTL),
		})
		if err != nil {
			return false, err
		}
		return false, apperr.New(apperr.NotFound, "file not found upstream")
	case resp.StatusCode != http.StatusOK:
		e.countUpstream(repo, "error")
		return false, apperr.New(apperr.BadGateway, "upstream returned status "+strconv.Itoa(resp.StatusCode))
	}
	e.countUpstream(repo, "fetched")
	var expected Checksums
	if opt.Expected != nil {
		exp, err := opt.Expected(ctx)
		if err != nil && !apperr.Is(err, apperr.NotFound) {
			return false, err
		}
		expected = exp
	}
	info := ObjectInfo{Size: resp.ContentLength, ContentType: resp.Header.Get("Content-Type"), ETag: resp.Header.Get("ETag")}
	var hs *heldSink
	if opt.Sink != nil && opt.Range == nil {
		hs = &heldSink{sink: opt.Sink}
	}
	var body io.Reader = resp.Body
	if !opt.Mutable {
		rb := newResumingBody(ctx, e, repo, p, resp)
		defer func() { _ = rb.Close() }()
		body = rb
	}
	sums, size, err := e.copyToStore(ctx, repo, p, body, info, expected, hs)
	if err != nil {
		return hs.started(), err
	}
	saved := ProxyEntry{
		RepositoryID: repo.ID, Path: p, Mutable: opt.Mutable,
		ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified"),
		ContentType: info.ContentType, Size: size, SHA256: sums.SHA256, SHA1: sums.SHA1,
		FetchedAt: now, ExpiresAt: now.Add(metaTTL),
	}
	if !opt.Mutable {
		saved.ExpiresAt = now
	}
	stored, err := e.store.SaveProxyEntry(context.WithoutCancel(ctx), saved)
	if err != nil {
		hs.abort()
		return hs.started(), err
	}
	if !opt.Mutable {
		e.fills.Record(repo.ID, stored.ID, p)
	}
	hs.finish()
	return hs.started(), nil
}

func (e *Engine) copyToStore(ctx context.Context, repo Repository, p string, body io.Reader, info ObjectInfo, expected Checksums, hs *heldSink) (Checksums, int64, error) {
	key := repo.ObjectKey(p)
	writeCtx := context.WithoutCancel(ctx)
	pr, pw := io.Pipe()
	hr := newHashingReader(pr, 0)
	putErr := make(chan error, 1)
	go func() {
		err := e.blobs.Put(writeCtx, repo.Bucket, key, hr, info.ContentType)
		_ = pr.CloseWithError(err)
		putErr <- err
	}()
	copyErr := hs.pump(body, pw, info)
	_ = pw.CloseWithError(copyErr)
	err := <-putErr
	if copyErr != nil || err != nil {
		hs.abort()
		_ = e.blobs.Delete(writeCtx, repo.Bucket, key)
		if copyErr != nil {
			return Checksums{}, 0, apperr.Wrap(apperr.Unavailable, "upstream transfer failed", copyErr)
		}
		return Checksums{}, 0, apperr.Wrap(apperr.Unavailable, "storage write failed", err)
	}
	sums := hr.Sums()
	if field := sums.Mismatch(expected); field != "" {
		hs.abort()
		_ = e.blobs.Delete(writeCtx, repo.Bucket, key)
		e.log.WarnContext(ctx, "upstream content failed checksum verification", obs.FieldRepo, repo.Name, obs.FieldPath, p, "field", field)
		return Checksums{}, 0, apperr.New(apperr.ChecksumMismatch, "upstream content does not match its published "+field)
	}
	return sums, hr.Size(), nil
}

type heldSink struct {
	sink     Sink
	begun    bool
	clientOK bool
	held     []byte
}

func (h *heldSink) started() bool {
	return h != nil && h.begun
}

func (h *heldSink) pump(src io.Reader, dst io.Writer, info ObjectInfo) error {
	if h != nil {
		h.begun = true
		h.clientOK = h.sink.Begin(info) == nil
	}
	buf := make([]byte, holdBackSize)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			h.hold(buf[:n])
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

func (h *heldSink) hold(chunk []byte) {
	if h == nil {
		return
	}
	if h.clientOK && len(h.held) > 0 {
		if err := h.sink.Write(h.held); err != nil {
			h.clientOK = false
		}
	}
	h.held = append(h.held[:0], chunk...)
}

func (h *heldSink) finish() {
	if h == nil || !h.clientOK || len(h.held) == 0 {
		return
	}
	if err := h.sink.Write(h.held); err != nil {
		h.clientOK = false
	}
}

func (h *heldSink) abort() {
	if h != nil && h.begun {
		h.sink.Abort()
	}
}

func (e *Engine) countCache(repo Repository, result string) {
	if e.metrics != nil {
		e.metrics.CacheResults.WithLabelValues(repo.Name, result).Inc()
	}
}

func (e *Engine) countUpstream(repo Repository, result string) {
	if e.metrics != nil {
		e.metrics.UpstreamFetches.WithLabelValues(repo.Name, result).Inc()
	}
}
