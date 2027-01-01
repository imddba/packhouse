package gomod

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	maxSmallBody      = 4 << 20
	versionScanLimit  = 20000
	immutableCache    = "public, max-age=31536000, immutable"
	DefaultSumDBName  = "sum.golang.org"
	DefaultSumDBURL   = "https://sum.golang.org"
	DefaultUpstream   = "https://proxy.golang.org"
	contentList       = "text/plain; charset=utf-8"
	contentSumDBPlain = "text/plain; charset=utf-8"
)

type SumDBPolicy func(ctx context.Context, modulePath string) error

func NamespaceSumDB(ns *engine.Namespaces) SumDBPolicy {
	return func(ctx context.Context, modulePath string) error {
		esc, err := module.EscapePath(modulePath)
		if err != nil {
			return apperr.Wrap(apperr.Invalid, "invalid module path", err)
		}
		n, ok, err := ns.Match(ctx, model.FormatGo, esc+"/")
		if err != nil {
			return err
		}
		if ok {
			return apperr.New(apperr.Forbidden, "module "+modulePath+" belongs to internal namespace "+n.Prefix+"; add it to GONOSUMDB")
		}
		return nil
	}
}

func AllowAllSumDB(context.Context, string) error {
	return nil
}

type Options struct {
	Engine      *engine.Engine
	Repos       *engine.RepoCache
	Authz       engine.Authorizer
	Logger      *slog.Logger
	Metrics     *obs.Metrics
	SumDBPolicy SumDBPolicy
}

type Adapter struct {
	eng     *engine.Engine
	repos   *engine.RepoCache
	authz   engine.Authorizer
	log     *slog.Logger
	metrics *obs.Metrics
	sumdb   SumDBPolicy
}

func New(o Options) *Adapter {
	policy := o.SumDBPolicy
	if policy == nil {
		policy = AllowAllSumDB
	}
	return &Adapter{eng: o.Engine, repos: o.Repos, authz: o.Authz, log: o.Logger, metrics: o.Metrics, sumdb: policy}
}

func (a *Adapter) Format() model.Format {
	return model.FormatGo
}

func (a *Adapter) ExtractToken(r *http.Request) string {
	if _, pass, ok := r.BasicAuth(); ok {
		return pass
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func (a *Adapter) ServeRepository(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		a.get(w, r, repo, p, who)
	case http.MethodPut:
		a.put(w, r, repo, p, who)
	case http.MethodDelete:
		a.delete(w, r, repo, p, who)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
	}
}

func (a *Adapter) fail(w http.ResponseWriter, r *http.Request, err error) {
	code := apperr.CodeOf(err)
	status := apperr.HTTPStatus(code)
	if status >= 500 {
		a.log.ErrorContext(r.Context(), "go request failed", obs.FieldPath, r.URL.Path, obs.FieldStatus, status, obs.FieldError, err)
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="packhouse"`)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, apperr.MessageOf(err)+"\n")
}

func (a *Adapter) deny(w http.ResponseWriter, r *http.Request, who engine.Principal) {
	if who.Anonymous {
		a.fail(w, r, apperr.New(apperr.Unauthenticated, "authentication required"))
		return
	}
	a.fail(w, r, apperr.New(apperr.Forbidden, "permission denied"))
}

func (a *Adapter) sources(ctx context.Context, who engine.Principal, repo engine.Repository, p string) ([]engine.Repository, error) {
	if repo.Type != engine.TypeGroup {
		return []engine.Repository{repo}, nil
	}
	members, err := a.repos.Members(ctx, repo)
	if err != nil {
		return nil, err
	}
	out := members[:0:0]
	for _, m := range members {
		if m.Type != engine.TypeGroup && a.authz.Can(ctx, who, m, p, engine.ActionRead) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (a *Adapter) shield(ctx context.Context, repo engine.Repository, srcs []engine.Repository, mod string) ([]engine.Repository, error) {
	if repo.Type != engine.TypeGroup || mod == "" || !repo.Config.Group.ShieldEnabled(false) {
		return srcs, nil
	}
	all, err := a.repos.Members(ctx, repo)
	if err != nil {
		return nil, err
	}
	on, err := a.eng.Shielded(ctx, engine.ShieldCheck{Group: repo, Members: all, Package: mod})
	if err != nil || !on {
		return srcs, err
	}
	return engine.WithoutProxies(srcs), nil
}

func (a *Adapter) get(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	ctx := r.Context()
	if !a.authz.Can(ctx, who, repo, p, engine.ActionRead) {
		a.deny(w, r, who)
		return
	}
	gp, err := Parse(p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	srcs, err := a.sources(ctx, who, repo, p)
	if err == nil && gp.Kind != KindSumDB {
		srcs, err = a.shield(ctx, repo, srcs, gp.Module)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var body []byte
	var contentType, cache string
	switch gp.Kind {
	case KindSumDB:
		a.serveSumDB(w, r, srcs, gp)
		return
	case KindMod, KindZip:
		a.file(w, r, repo, srcs, gp)
		return
	case KindList:
		body, err = a.list(ctx, repo, srcs, gp)
		contentType, cache = contentList, "no-cache"
	case KindLatest:
		body, err = a.latest(ctx, repo, srcs, gp)
		contentType, cache = contentJSON, "no-cache"
	case KindInfo:
		body, err = a.info(ctx, srcs, gp)
		contentType, cache = contentJSON, "no-cache"
		if gp.Canonical() {
			cache = immutableCache
		}
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	serveSmall(w, r, body, contentType, cache)
}

func serveSmall(w http.ResponseWriter, r *http.Request, body []byte, contentType, cache string) {
	etag := `"` + engine.SumBytes(body).SHA1 + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", cache)
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (a *Adapter) proxySmall(ctx context.Context, repo engine.Repository, p string, mutable bool) ([]byte, error) {
	c, err := a.eng.OpenProxy(ctx, repo, p, engine.ProxyOptions{Mutable: mutable})
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Body.Close() }()
	return io.ReadAll(io.LimitReader(c.Body, maxSmallBody))
}

func skippable(err error) bool {
	return apperr.Is(err, apperr.NotFound) || apperr.Is(err, apperr.Unavailable) || apperr.Is(err, apperr.BadGateway)
}

type memberResult struct {
	found    bool
	firstErr error
}

func (m *memberResult) record(err error) error {
	if err == nil {
		m.found = true
		return nil
	}
	if !skippable(err) {
		return err
	}
	if !apperr.Is(err, apperr.NotFound) && m.firstErr == nil {
		m.firstErr = err
	}
	return nil
}

func (m *memberResult) missing() error {
	if m.firstErr != nil {
		return m.firstErr
	}
	return apperr.New(apperr.NotFound, "module not found")
}

func (a *Adapter) list(ctx context.Context, repo engine.Repository, srcs []engine.Repository, gp Path) ([]byte, error) {
	if repo.Type == engine.TypeProxy {
		return a.proxySmall(ctx, repo, gp.Raw, true)
	}
	var lists [][]string
	var res memberResult
	for _, m := range srcs {
		var versions []string
		var err error
		switch m.Type {
		case engine.TypeHosted:
			var body []byte
			body, err = a.eng.ReadThrough(ctx, m, gp.Raw, maxSmallBody, func() ([]byte, error) { return a.hostedList(ctx, m, gp.EscModule) })
			versions = ParseList(body)
		case engine.TypeProxy:
			var body []byte
			body, err = a.proxySmall(ctx, m, gp.Raw, true)
			versions = ParseList(body)
		}
		if ferr := res.record(err); ferr != nil {
			return nil, ferr
		}
		if err != nil && !apperr.Is(err, apperr.NotFound) {
			a.log.WarnContext(ctx, "skipping unavailable member version list", obs.FieldRepo, m.Name, obs.FieldPath, gp.Raw, obs.FieldError, err)
		}
		lists = append(lists, versions)
	}
	if !res.found {
		return nil, res.missing()
	}
	return FormatList(MergeLists(lists...)), nil
}

type latestCandidate struct {
	info Info
	body []byte
}

func (a *Adapter) latest(ctx context.Context, repo engine.Repository, srcs []engine.Repository, gp Path) ([]byte, error) {
	if repo.Type == engine.TypeProxy {
		return a.proxySmall(ctx, repo, gp.Raw, true)
	}
	var best *latestCandidate
	var res memberResult
	for _, m := range srcs {
		var cand *latestCandidate
		var err error
		switch m.Type {
		case engine.TypeHosted:
			var body []byte
			body, err = a.eng.ReadThrough(ctx, m, gp.Raw, maxSmallBody, func() ([]byte, error) { return a.hostedLatest(ctx, m, gp.EscModule) })
			if in, ok := ParseInfo(body); ok {
				cand = &latestCandidate{info: in, body: body}
			}
		case engine.TypeProxy:
			var body []byte
			body, err = a.proxySmall(ctx, m, gp.Raw, true)
			if in, ok := ParseInfo(body); ok {
				cand = &latestCandidate{info: in, body: body}
			}
		}
		if ferr := res.record(err); ferr != nil {
			return nil, ferr
		}
		if cand != nil && (best == nil || Newer(cand.info.Version, best.info.Version)) {
			best = cand
		}
	}
	if best == nil {
		return nil, res.missing()
	}
	return best.body, nil
}

func (a *Adapter) info(ctx context.Context, srcs []engine.Repository, gp Path) ([]byte, error) {
	var res memberResult
	for _, m := range srcs {
		var body []byte
		var err error
		switch m.Type {
		case engine.TypeHosted:
			body, err = a.eng.ReadThrough(ctx, m, gp.Raw, maxSmallBody, func() ([]byte, error) { return a.hostedInfo(ctx, m, gp) })
		case engine.TypeProxy:
			body, err = a.proxySmall(ctx, m, gp.Raw, !gp.Canonical())
		default:
			continue
		}
		if err == nil {
			return body, nil
		}
		if ferr := res.record(err); ferr != nil {
			return nil, ferr
		}
	}
	return nil, res.missing()
}

func infoTime(version string, published time.Time) time.Time {
	if module.IsPseudoVersion(version) {
		if t, err := module.PseudoVersionTime(version); err == nil {
			return t
		}
	}
	return published.UTC()
}

func (a *Adapter) hostedInfo(ctx context.Context, repo engine.Repository, gp Path) ([]byte, error) {
	if !gp.Canonical() {
		return nil, apperr.New(apperr.NotFound, "unknown revision "+gp.Version)
	}
	prefix := gp.EscModule + "/@v/" + gp.EscVersion
	zipAsset, err := a.eng.FindVisibleAsset(ctx, repo, prefix+".zip")
	if err != nil {
		return nil, err
	}
	if _, err := a.eng.FindVisibleAsset(ctx, repo, prefix+".mod"); err != nil {
		return nil, err
	}
	return Info{Version: gp.Version, Time: infoTime(gp.Version, zipAsset.CreatedAt)}.Marshal(), nil
}

func (a *Adapter) hostedList(ctx context.Context, repo engine.Repository, escModule string) ([]byte, error) {
	infos, err := a.hostedVersions(ctx, repo, escModule)
	if err != nil {
		return nil, err
	}
	versions := make([]string, 0, len(infos))
	for _, in := range infos {
		versions = append(versions, in.Version)
	}
	return FormatList(versions), nil
}

func (a *Adapter) hostedLatest(ctx context.Context, repo engine.Repository, escModule string) ([]byte, error) {
	infos, err := a.hostedVersions(ctx, repo, escModule)
	if err != nil {
		return nil, err
	}
	in, _ := Latest(infos)
	return in.Marshal(), nil
}

func (a *Adapter) hostedVersions(ctx context.Context, repo engine.Repository, escModule string) ([]Info, error) {
	assets, err := a.eng.Store().ListAssetsUnder(ctx, repo.ID, escModule+"/@v", versionScanLimit)
	if err != nil {
		return nil, err
	}
	mods := map[string]bool{}
	zips := map[string]time.Time{}
	for _, as := range assets {
		name := engine.BaseName(as.Path)
		if esc, ok := strings.CutSuffix(name, ".mod"); ok {
			mods[esc] = true
		} else if esc, ok := strings.CutSuffix(name, ".zip"); ok {
			zips[esc] = as.CreatedAt
		}
	}
	var out []Info
	for esc, created := range zips {
		if !mods[esc] {
			continue
		}
		v, err := module.UnescapeVersion(esc)
		if err != nil || module.CanonicalVersion(v) != v {
			continue
		}
		out = append(out, Info{Version: v, Time: infoTime(v, created)})
	}
	if len(out) == 0 {
		return nil, apperr.New(apperr.NotFound, "module not found")
	}
	sort.Slice(out, func(i, j int) bool { return semver.Compare(out[i].Version, out[j].Version) < 0 })
	return out, nil
}

func (a *Adapter) file(w http.ResponseWriter, r *http.Request, repo engine.Repository, srcs []engine.Repository, gp Path) {
	ctx := r.Context()
	ct := contentMod
	if gp.Kind == KindZip {
		ct = contentZip
	}
	rng := parseRange(r.Header.Get("Range"))
	var sink *responseSink
	if r.Method == http.MethodGet && rng == nil && repo.Type != engine.TypeHosted {
		sink = &responseSink{w: w, contentType: ct}
	}
	opt := engine.OpenOptions{Range: rng}
	if sink != nil {
		opt.Sink = sink
	}
	c, err := a.eng.Open(ctx, repo, srcs, gp.Raw, opt)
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
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", immutableCache)
	h.Set("Accept-Ranges", "bytes")
	if sum := c.Asset.Checksums.SHA256; sum != "" {
		etag := `"` + sum + `"`
		h.Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if !c.Info.LastModified.IsZero() {
		h.Set("Last-Modified", c.Info.LastModified.UTC().Format(http.TimeFormat))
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
		a.log.DebugContext(ctx, "client download interrupted", obs.FieldPath, gp.Raw, obs.FieldError, err)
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
	w           http.ResponseWriter
	contentType string
	aborted     bool
}

func (s *responseSink) Begin(info engine.ObjectInfo) error {
	h := s.w.Header()
	h.Set("Content-Type", s.contentType)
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

func SumDBConfig(repo engine.Repository) (name, url string, ok bool) {
	if repo.Type != engine.TypeProxy || repo.Config.Proxy == nil {
		return "", "", false
	}
	settings := RepoSettings(repo)
	name, url = settings.SumDBName, settings.SumDBURL
	if name == "" {
		name = DefaultSumDBName
	}
	if url == "" {
		url = DefaultSumDBURL
	}
	return name, url, true
}

func (a *Adapter) serveSumDB(w http.ResponseWriter, r *http.Request, srcs []engine.Repository, gp Path) {
	ctx := r.Context()
	if mod := gp.LookupModule(); mod != "" {
		if err := a.sumdb(ctx, mod); err != nil {
			a.log.InfoContext(ctx, "checksum database lookup refused", obs.FieldPath, gp.Raw, "module", mod, obs.FieldError, err)
			a.fail(w, r, err)
			return
		}
	}
	var src engine.Repository
	var target string
	for _, m := range srcs {
		if name, url, ok := SumDBConfig(m); ok && name == gp.SumDBName {
			src, target = m, url
			break
		}
	}
	if target == "" {
		a.fail(w, r, apperr.New(apperr.NotFound, "checksum database not served by this repository"))
		return
	}
	if gp.SumDBPath == "supported" {
		serveSmall(w, r, nil, contentSumDBPlain, "no-cache")
		return
	}
	fw, err := a.eng.Forward(ctx, src, target, gp.SumDBPath)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer func() { _ = fw.Body.Close() }()
	h := w.Header()
	ct := fw.ContentType
	if ct == "" {
		ct = contentSumDBPlain
	}
	h.Set("Content-Type", ct)
	if fw.CacheControl != "" {
		h.Set("Cache-Control", fw.CacheControl)
	}
	if fw.Size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(fw.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, fw.Body); err != nil {
		a.log.DebugContext(ctx, "checksum database response interrupted", obs.FieldPath, gp.Raw, obs.FieldError, err)
	}
}

func (a *Adapter) WriteTarget(ctx context.Context, repo engine.Repository) (engine.Repository, error) {
	if repo.Type == engine.TypeHosted {
		return repo, nil
	}
	if repo.Type == engine.TypeGroup && repo.Config.Group != nil && repo.Config.Group.WriteMember != "" {
		target, err := a.repos.Get(ctx, repo.Config.Group.WriteMember)
		if err != nil {
			return engine.Repository{}, err
		}
		if target.Type == engine.TypeHosted {
			return target, nil
		}
	}
	return engine.Repository{}, apperr.New(apperr.MethodNotAllowed, "this repository does not accept uploads")
}

func (a *Adapter) Upload(ctx context.Context, repo engine.Repository, who engine.Principal, pub Publication) (engine.Repository, []engine.Asset, error) {
	if repo.Format != model.FormatGo {
		return engine.Repository{}, nil, apperr.New(apperr.Invalid, "repository is not a Go repository")
	}
	target, err := a.WriteTarget(ctx, repo)
	if err != nil {
		return engine.Repository{}, nil, err
	}
	zipPath, err := FilePath(pub.Module, pub.Version, ".zip")
	if err != nil {
		return engine.Repository{}, nil, err
	}
	if !a.authz.Can(ctx, who, target, zipPath, engine.ActionWrite) {
		if who.Anonymous {
			return engine.Repository{}, nil, apperr.New(apperr.Unauthenticated, "authentication required")
		}
		return engine.Repository{}, nil, apperr.New(apperr.Forbidden, "permission denied")
	}
	pub.Actor = who.Name()
	assets, err := a.Publish(ctx, target, pub)
	return target, assets, err
}

func (a *Adapter) put(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	ctx := r.Context()
	target, err := a.WriteTarget(ctx, repo)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !a.authz.Can(ctx, who, target, p, engine.ActionWrite) {
		a.deny(w, r, who)
		return
	}
	gp, err := Parse(p)
	if err != nil || (gp.Kind != KindMod && gp.Kind != KindZip) {
		a.fail(w, r, apperr.New(apperr.Invalid, "uploads must target <module>/@v/<version>.mod or .zip with a canonical version"))
		return
	}
	if gp.Kind == KindMod {
		_, err = a.PutMod(ctx, target, gp.Module, gp.Version, r.Body, who.Name())
	} else {
		_, err = a.Publish(ctx, target, Publication{Module: gp.Module, Version: gp.Version, Zip: r.Body, Actor: who.Name()})
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *Adapter) delete(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	ctx := r.Context()
	if repo.Type != engine.TypeHosted {
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "only hosted repositories support deletion"))
		return
	}
	if !a.authz.Can(ctx, who, repo, p, engine.ActionDelete) {
		a.deny(w, r, who)
		return
	}
	if _, err := a.eng.DeleteAsset(ctx, repo, p, who.Name()); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
