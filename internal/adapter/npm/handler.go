package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/obs"
)

const (
	maxPackument   = 256 << 20
	immutableCache = "public, max-age=31536000, immutable"
	contentTarball = "application/octet-stream"
)

func (a *Adapter) ServeRepository(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	route, err := ParseRoute(p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	switch route.Kind {
	case KindPing:
		writeJSON(w, r, http.StatusOK, map[string]any{})
	case KindWhoami:
		a.whoami(w, r, who)
	case KindUnsupported:
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, route.Feature))
	case KindSearch:
		a.read(w, r, repo, route, who, a.search)
	case KindAudit:
		a.audit(w, r, repo, route, who)
	case KindDistTags:
		a.read(w, r, repo, route, who, a.listTags)
	case KindDistTag:
		a.distTag(w, r, repo, route, who)
	case KindPackument:
		a.packument(w, r, repo, route, who)
	case KindVersion:
		a.read(w, r, repo, route, who, a.versionDocument)
	case KindTarball:
		a.tarballRequest(w, r, repo, route, who)
	case KindRevision:
		a.revision(w, r, repo, route, who)
	case KindTarballRevision:
		a.onlyMethods(w, r, func() { a.deleteTarball(w, r, repo, route, who) }, http.MethodDelete)
	}
}

func (a *Adapter) onlyMethods(w http.ResponseWriter, r *http.Request, fn func(), methods ...string) {
	for _, m := range methods {
		if r.Method == m {
			fn()
			return
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
}

type reader func(ctx context.Context, r *http.Request, repo engine.Repository, route Route, who engine.Principal) (any, error)

func (a *Adapter) read(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal, fn reader) {
	a.onlyMethods(w, r, func() {
		ctx := r.Context()
		if !a.authz.Can(ctx, who, repo, route.Name.Full, engine.ActionRead) {
			a.deny(w, r, who)
			return
		}
		out, err := fn(ctx, r, repo, route, who)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, out)
	}, http.MethodGet, http.MethodHead)
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "encode response", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", contentFull)
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (a *Adapter) fail(w http.ResponseWriter, r *http.Request, err error) {
	code := apperr.CodeOf(err)
	status := apperr.HTTPStatus(code)
	switch {
	case r.Context().Err() != nil:
		a.log.DebugContext(r.Context(), "npm client went away", obs.FieldPath, r.URL.Path, obs.FieldError, err)
	case status >= 500:
		a.log.ErrorContext(r.Context(), "npm request failed", obs.FieldPath, r.URL.Path, obs.FieldStatus, status, obs.FieldError, err)
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="packhouse"`)
	}
	body, _ := json.Marshal(map[string]string{"error": apperr.MessageOf(err)})
	w.Header().Set("Content-Type", contentFull)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (a *Adapter) deny(w http.ResponseWriter, r *http.Request, who engine.Principal) {
	a.fail(w, r, denied(who))
}

func denied(who engine.Principal) error {
	if who.Anonymous {
		return apperr.New(apperr.Unauthenticated, "authentication required; add an _authToken for this registry to .npmrc")
	}
	return apperr.New(apperr.Forbidden, "permission denied")
}

func (a *Adapter) whoami(w http.ResponseWriter, r *http.Request, who engine.Principal) {
	if who.Anonymous {
		a.deny(w, r, who)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]string{"username": who.Name()})
}

type sources struct {
	all      []engine.Repository
	readable []engine.Repository
}

func (a *Adapter) sources(ctx context.Context, who engine.Principal, repo engine.Repository, p string) (sources, error) {
	if repo.Type != engine.TypeGroup {
		return sources{all: []engine.Repository{repo}, readable: []engine.Repository{repo}}, nil
	}
	members, err := a.repos.Members(ctx, repo)
	if err != nil {
		return sources{}, err
	}
	out := sources{all: members}
	for _, m := range members {
		if m.Type != engine.TypeGroup && a.authz.Can(ctx, who, m, p, engine.ActionRead) {
			out.readable = append(out.readable, m)
		}
	}
	return out, nil
}

func (a *Adapter) shielded(ctx context.Context, repo engine.Repository, src sources, n Name) ([]engine.Repository, error) {
	if repo.Type != engine.TypeGroup {
		return src.readable, nil
	}
	on, err := a.eng.Shielded(ctx, engine.ShieldCheck{Group: repo, Members: src.all, Package: n.Full, FormatDefault: a.SameNameShieldDefault()})
	if err != nil {
		return nil, err
	}
	if on {
		return engine.WithoutProxies(src.readable), nil
	}
	return src.readable, nil
}

func skippable(err error) bool {
	return apperr.Is(err, apperr.NotFound) || apperr.Is(err, apperr.Unavailable) || apperr.Is(err, apperr.BadGateway)
}

type resolved struct {
	doc   *document
	stale bool
}

func (a *Adapter) document(ctx context.Context, who engine.Principal, repo engine.Repository, n Name, write bool) (resolved, error) {
	switch repo.Type {
	case engine.TypeHosted:
		d, err := a.hostedDocument(ctx, repo, n)
		return resolved{doc: d}, err
	case engine.TypeProxy:
		return a.proxyDocument(ctx, repo, n)
	}
	if write {
		target, err := a.writeTarget(ctx, repo)
		if err != nil {
			return resolved{}, err
		}
		if !a.authz.Can(ctx, who, target, n.Full, engine.ActionRead) {
			return resolved{}, denied(who)
		}
		d, err := a.hostedDocument(ctx, target, n)
		return resolved{doc: d}, err
	}
	src, err := a.sources(ctx, who, repo, n.Full)
	if err != nil {
		return resolved{}, err
	}
	members, err := a.shielded(ctx, repo, src, n)
	if err != nil {
		return resolved{}, err
	}
	var docs []*document
	var firstErr error
	stale := false
	for _, m := range members {
		var res resolved
		switch m.Type {
		case engine.TypeHosted:
			res.doc, err = a.hostedDocument(ctx, m, n)
		case engine.TypeProxy:
			res, err = a.proxyDocument(ctx, m, n)
		default:
			continue
		}
		if err != nil {
			if !skippable(err) {
				return resolved{}, err
			}
			if !apperr.Is(err, apperr.NotFound) {
				a.log.WarnContext(ctx, "skipping unavailable member package document", obs.FieldRepo, m.Name, obs.FieldPackage, n.Full, obs.FieldError, err)
				if firstErr == nil {
					firstErr = err
				}
			}
			continue
		}
		stale = stale || res.stale
		docs = append(docs, res.doc)
	}
	if len(docs) == 0 {
		if firstErr != nil {
			return resolved{}, firstErr
		}
		return resolved{}, apperr.New(apperr.NotFound, "package "+n.Full+" not found")
	}
	merged := merge(docs)
	merged.normalizeTags()
	return resolved{doc: merged, stale: stale}, nil
}

func (a *Adapter) writeDocumentMissing(ctx context.Context, repo engine.Repository, n Name, missing error) error {
	target := repo
	if repo.Type == engine.TypeGroup {
		t, err := a.writeTarget(ctx, repo)
		if err != nil {
			return missing
		}
		target = t
	}
	if err := a.publishConflict(ctx, target, n); err != nil {
		return err
	}
	return missing
}

func wantsAbbreviated(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	return strings.Contains(accept, contentAbbrev) && !strings.Contains(r.URL.RawQuery, "write=true")
}

func (a *Adapter) packument(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodPut:
		a.putPackument(w, r, repo, route, who)
		return
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
		return
	}
	ctx := r.Context()
	if !a.authz.Can(ctx, who, repo, route.Name.Full, engine.ActionRead) {
		a.deny(w, r, who)
		return
	}
	write := r.URL.Query().Get("write") == "true"
	res, err := a.document(ctx, who, repo, route.Name, write)
	if err != nil {
		if write && apperr.Is(err, apperr.NotFound) {
			err = a.writeDocumentMissing(ctx, repo, route.Name, err)
		}
		a.fail(w, r, err)
		return
	}
	abbreviated := wantsAbbreviated(r)
	body, err := res.doc.render(route.Name, a.repoURL(repo), abbreviated)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	contentType := contentFull
	if abbreviated {
		contentType = contentAbbrev
	}
	h := w.Header()
	h.Set("Vary", "Accept")
	if res.stale {
		h.Set("X-Pkg-Stale", "true")
	}
	serveSmall(w, r, body, contentType)
}

func serveSmall(w http.ResponseWriter, r *http.Request, body []byte, contentType string) {
	etag := `"` + engine.SumBytes(body).SHA1 + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "no-cache")
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body) //nolint:gosec
	}
}

func (a *Adapter) versionDocument(ctx context.Context, r *http.Request, repo engine.Repository, route Route, who engine.Principal) (any, error) {
	res, err := a.document(ctx, who, repo, route.Name, false)
	if err != nil {
		return nil, err
	}
	version := route.Version
	if v, ok := res.doc.Tags[version]; ok {
		version = v
	}
	raw, ok := res.doc.Versions[version]
	if !ok {
		return nil, apperr.New(apperr.NotFound, "version "+route.Version+" of "+route.Name.Full+" not found")
	}
	return renderVersion(raw, route.Name, version, a.repoURL(repo), false)
}

func (a *Adapter) listTags(ctx context.Context, r *http.Request, repo engine.Repository, route Route, who engine.Principal) (any, error) {
	res, err := a.document(ctx, who, repo, route.Name, false)
	if err != nil {
		return nil, err
	}
	return res.doc.Tags, nil
}

func (a *Adapter) tarballRequest(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		a.tarball(w, r, repo, route, who)
	case http.MethodPut:
		a.putTarball(w, r, repo, route, who)
	case http.MethodDelete:
		a.deleteTarball(w, r, repo, route, who)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
	}
}

func (a *Adapter) tarball(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	p := route.TarballPath()
	if !a.authz.Can(ctx, who, repo, p, engine.ActionRead) {
		a.deny(w, r, who)
		return
	}
	src, err := a.sources(ctx, who, repo, p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	members, err := a.shielded(ctx, repo, src, route.Name)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	rng := parseRange(r.Header.Get("Range"))
	opt := engine.OpenOptions{Range: rng, Expected: func(ctx context.Context, member engine.Repository) (engine.Checksums, error) {
		return a.expected(ctx, member, route.Name, route.File)
	}}
	var sink *responseSink
	if r.Method == http.MethodGet && rng == nil && repo.Type != engine.TypeHosted {
		sink = &responseSink{w: w}
		opt.Sink = sink
	}
	c, err := a.eng.Open(ctx, repo, members, p, opt)
	if sink != nil && sink.aborted {
		panic(http.ErrAbortHandler)
	}
	if c.Streamed {
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer func() { _ = c.Body.Close() }()
	h := w.Header()
	h.Set("Content-Type", contentTarball)
	h.Set("Cache-Control", immutableCache)
	h.Set("Accept-Ranges", "bytes")
	if sum := c.Asset.Checksums.SHA1; sum != "" {
		etag := `"` + sum + `"`
		h.Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if c.Stale {
		h.Set("X-Pkg-Stale", "true")
	}
	status := http.StatusOK
	if rng != nil {
		end := rng.End
		if end < 0 || end >= c.Asset.Size {
			end = c.Asset.Size - 1
		}
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rng.Start, end, c.Asset.Size))
		h.Set("Content-Length", strconv.FormatInt(end-rng.Start+1, 10))
		status = http.StatusPartialContent
	} else if c.Info.Size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(c.Info.Size, 10))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, c.Body); err != nil {
		a.log.DebugContext(ctx, "client download interrupted", obs.FieldPath, p, obs.FieldError, err)
	}
}

func parseRange(h string) *engine.ByteRange {
	spec, ok := strings.CutPrefix(h, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return nil
	}
	startS, endS, ok := strings.Cut(spec, "-")
	if !ok || startS == "" {
		return nil
	}
	start, err := strconv.ParseInt(startS, 10, 64)
	if err != nil || start < 0 {
		return nil
	}
	end := int64(-1)
	if endS != "" {
		end, err = strconv.ParseInt(endS, 10, 64)
		if err != nil || end < start {
			return nil
		}
	}
	return &engine.ByteRange{Start: start, End: end}
}

type responseSink struct {
	w       http.ResponseWriter
	aborted bool
}

func (s *responseSink) Begin(info engine.ObjectInfo) error {
	h := s.w.Header()
	h.Set("Content-Type", contentTarball)
	h.Set("Cache-Control", immutableCache)
	if info.Size > 0 {
		h.Set("Content-Length", strconv.FormatInt(info.Size, 10))
	}
	s.w.WriteHeader(http.StatusOK)
	return nil
}

func (s *responseSink) Write(p []byte) error {
	_, err := s.w.Write(p)
	return err
}

func (s *responseSink) Abort() {
	s.aborted = true
}
