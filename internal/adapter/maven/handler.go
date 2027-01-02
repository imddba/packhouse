package maven

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	maxSmallBody     = 1 << 20
	maxChecksumBody  = 1024
	browsePageSize   = 500
	snapshotFileScan = 10000
)

type Adapter struct {
	eng   *engine.Engine
	repos *engine.RepoCache
	authz engine.Authorizer
	log   *slog.Logger
}

func New(eng *engine.Engine, repos *engine.RepoCache, authz engine.Authorizer, log *slog.Logger) *Adapter {
	return &Adapter{eng: eng, repos: repos, authz: authz, log: log}
}

func (a *Adapter) Format() model.Format {
	return model.FormatMaven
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
		a.log.ErrorContext(r.Context(), "maven request failed", obs.FieldPath, r.URL.Path, obs.FieldStatus, status, obs.FieldError, err)
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="packhouse"`)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, apperr.MessageOf(err)+"\n") //nolint:gosec
}

func (a *Adapter) deny(w http.ResponseWriter, r *http.Request, who engine.Principal) {
	if who.Anonymous {
		a.fail(w, r, apperr.New(apperr.Unauthenticated, "authentication required"))
		return
	}
	a.fail(w, r, apperr.New(apperr.Forbidden, "permission denied"))
}

func (a *Adapter) readable(ctx context.Context, who engine.Principal, repo engine.Repository, p string) ([]engine.Repository, error) {
	if repo.Type != engine.TypeGroup {
		return nil, nil
	}
	members, err := a.repos.Members(ctx, repo)
	if err != nil {
		return nil, err
	}
	out := members[:0:0]
	for _, m := range members {
		if a.authz.Can(ctx, who, m, p, engine.ActionRead) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (a *Adapter) get(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	ctx := r.Context()
	if !a.authz.Can(ctx, who, repo, p, engine.ActionRead) {
		a.deny(w, r, who)
		return
	}
	mp, err := Parse(p)
	if err != nil {
		a.fail(w, r, apperr.New(apperr.NotFound, "file not found"))
		return
	}
	members, err := a.readable(ctx, who, repo, p)
	if err == nil {
		members, err = a.shield(ctx, repo, members, packageOf(mp))
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	switch mp.Kind {
	case KindDirectory:
		a.browse(w, r, repo, members, mp.Raw)
	case KindMetadata:
		body, err := a.metadata(ctx, repo, members, mp)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		serveSmall(w, r, body, "application/xml", "no-cache")
	case KindChecksum:
		body, err := a.checksum(ctx, repo, members, mp)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		serveSmall(w, r, body, "text/plain; charset=utf-8", cacheControl(mp))
	case KindArtifact:
		a.file(w, r, repo, members, mp)
	}
}

func packageOf(mp Path) string {
	switch mp.Kind {
	case KindArtifact:
		return mp.Coord.PackageName()
	case KindChecksum:
		if mp.Base != nil {
			return packageOf(*mp.Base)
		}
	case KindMetadata:
		if mp.MetaGroup != "" && mp.MetaArt != "" {
			return mp.MetaGroup + ":" + mp.MetaArt
		}
	}
	return ""
}

func (a *Adapter) shield(ctx context.Context, repo engine.Repository, members []engine.Repository, pkg string) ([]engine.Repository, error) {
	if repo.Type != engine.TypeGroup || pkg == "" || !repo.Config.Group.ShieldEnabled(false) {
		return members, nil
	}
	all, err := a.repos.Members(ctx, repo)
	if err != nil {
		return nil, err
	}
	on, err := a.eng.Shielded(ctx, engine.ShieldCheck{Group: repo, Members: all, Package: pkg})
	if err != nil || !on {
		return members, err
	}
	return engine.WithoutProxies(members), nil
}

func cacheControl(mp Path) string {
	if mp.Coord.Snapshot {
		return "no-cache"
	}
	return "public, max-age=31536000, immutable"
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

func (a *Adapter) metadata(ctx context.Context, repo engine.Repository, members []engine.Repository, mp Path) ([]byte, error) {
	switch repo.Type {
	case engine.TypeHosted:
		return a.hostedMetadata(ctx, repo, mp)
	case engine.TypeProxy:
		return a.proxySmall(ctx, repo, mp.Raw, true)
	}
	var docs []Metadata
	for _, m := range members {
		var body []byte
		var err error
		switch m.Type {
		case engine.TypeHosted:
			body, err = a.hostedMetadata(ctx, m, mp)
		case engine.TypeProxy:
			body, err = a.proxySmall(ctx, m, mp.Raw, true)
		default:
			continue
		}
		if err != nil {
			if apperr.Is(err, apperr.NotFound) || apperr.Is(err, apperr.Unavailable) {
				continue
			}
			return nil, err
		}
		doc, err := ParseMetadata(body)
		if err != nil {
			a.log.WarnContext(ctx, "skipping unparsable member metadata", obs.FieldRepo, m.Name, obs.FieldPath, mp.Raw, obs.FieldError, err)
			continue
		}
		docs = append(docs, doc)
	}
	if len(docs) == 0 {
		return nil, apperr.New(apperr.NotFound, "metadata not found")
	}
	return Merge(docs).Marshal(), nil
}

func (a *Adapter) hostedMetadata(ctx context.Context, repo engine.Repository, mp Path) ([]byte, error) {
	return a.eng.ReadThrough(ctx, repo, mp.Raw, maxSmallBody, func() ([]byte, error) { return a.localMetadata(ctx, repo, mp) })
}

func (a *Adapter) localMetadata(ctx context.Context, repo engine.Repository, mp Path) ([]byte, error) {
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, repo.ID, mp.MetaGroup+":"+mp.MetaArt)
	if err != nil {
		if !apperr.Is(err, apperr.NotFound) {
			return nil, err
		}
		return a.storedMetadata(ctx, repo, mp.Raw)
	}
	if mp.MetaVer != "" {
		dir := ArtifactDir(mp.MetaGroup, mp.MetaArt) + "/" + mp.MetaVer
		assets, err := store.ListAssetsUnder(ctx, repo.ID, dir, snapshotFileScan)
		if err != nil {
			return nil, err
		}
		var files []SnapshotFile
		for _, as := range assets {
			ap, err := Parse(as.Path)
			if err != nil || ap.Kind != KindArtifact {
				continue
			}
			files = append(files, SnapshotFile{Coord: ap.Coord, Updated: as.UpdatedAt})
		}
		if len(files) == 0 {
			return nil, apperr.New(apperr.NotFound, "metadata not found")
		}
		return SnapshotMetadata(mp.MetaGroup, mp.MetaArt, mp.MetaVer, files).Marshal(), nil
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(versions))
	for _, v := range versions {
		names = append(names, v.Version)
	}
	if len(names) == 0 {
		return nil, apperr.New(apperr.NotFound, "metadata not found")
	}
	return ArtifactMetadata(mp.MetaGroup, mp.MetaArt, names, pkg.UpdatedAt).Marshal(), nil
}

func (a *Adapter) storedMetadata(ctx context.Context, repo engine.Repository, p string) ([]byte, error) {
	c, err := a.eng.OpenHosted(ctx, repo, p, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Body.Close() }()
	return io.ReadAll(io.LimitReader(c.Body, maxSmallBody))
}

func (a *Adapter) proxySmall(ctx context.Context, repo engine.Repository, p string, mutable bool) ([]byte, error) {
	c, err := a.eng.OpenProxy(ctx, repo, p, engine.ProxyOptions{Mutable: mutable})
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Body.Close() }()
	return io.ReadAll(io.LimitReader(c.Body, maxSmallBody))
}

func (a *Adapter) checksum(ctx context.Context, repo engine.Repository, members []engine.Repository, mp Path) ([]byte, error) {
	base := *mp.Base
	if base.Kind == KindMetadata {
		body, err := a.metadata(ctx, repo, members, base)
		if err != nil {
			return nil, err
		}
		return []byte(pickSum(engine.SumBytes(body), mp.Algo)), nil
	}
	candidates := []engine.Repository{repo}
	if repo.Type == engine.TypeGroup {
		candidates = members
	}
	var firstErr error
	for _, m := range candidates {
		var body []byte
		var err error
		switch m.Type {
		case engine.TypeHosted:
			body, err = a.eng.ReadThrough(ctx, m, mp.Raw, maxChecksumBody, func() ([]byte, error) { return a.storedChecksum(ctx, m, base.Raw, mp.Algo) })
		case engine.TypeProxy:
			body, err = a.proxySmall(ctx, m, mp.Raw, base.Coord.Snapshot)
		default:
			continue
		}
		if err == nil {
			return body, nil
		}
		if !apperr.Is(err, apperr.NotFound) && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, apperr.New(apperr.NotFound, "file not found")
}

func (a *Adapter) storedChecksum(ctx context.Context, repo engine.Repository, p, algo string) ([]byte, error) {
	as, err := a.eng.FindVisibleAsset(ctx, repo, p)
	if err != nil {
		return nil, err
	}
	sum := pickSum(as.Checksums, algo)
	if sum == "" {
		return nil, apperr.New(apperr.NotFound, "checksum not available")
	}
	return []byte(sum), nil
}

func pickSum(c engine.Checksums, algo string) string {
	switch algo {
	case "sha1":
		return c.SHA1
	case "md5":
		return c.MD5
	case "sha256":
		return c.SHA256
	case "sha512":
		return c.SHA512
	}
	return ""
}

func (a *Adapter) file(w http.ResponseWriter, r *http.Request, repo engine.Repository, members []engine.Repository, mp Path) {
	ctx := r.Context()
	rng := parseRange(r.Header.Get("Range"))
	var sink *responseSink
	if r.Method == http.MethodGet && rng == nil && repo.Type != engine.TypeHosted {
		sink = &responseSink{w: w, contentType: contentType(mp.Raw), cache: cacheControl(mp)}
	}
	opt := engine.OpenOptions{Mutable: mp.Coord.Snapshot, Range: rng}
	if sink != nil {
		opt.Sink = sink
	}
	if !mp.Coord.Snapshot {
		opt.Expected = func(ctx context.Context, member engine.Repository) (engine.Checksums, error) {
			return a.expectedSHA1(ctx, member, mp.Raw)
		}
	}
	c, err := a.eng.Open(ctx, repo, members, mp.Raw, opt)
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
	ct := c.Info.ContentType
	if ct == "" || ct == "application/octet-stream" || ct == "binary/octet-stream" {
		ct = contentType(mp.Raw)
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", cacheControl(mp))
	h.Set("Accept-Ranges", "bytes")
	if c.Asset.Checksums.SHA1 != "" {
		h.Set("ETag", `"`+c.Asset.Checksums.SHA1+`"`)
		if r.Header.Get("If-None-Match") == `"`+c.Asset.Checksums.SHA1+`"` {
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
		total := c.Asset.Size
		end := rng.End
		if end < 0 || end >= total {
			end = total - 1
		}
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rng.Start, end, total))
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
		a.log.DebugContext(ctx, "client download interrupted", obs.FieldPath, mp.Raw, obs.FieldError, err)
	}
}

func (a *Adapter) expectedSHA1(ctx context.Context, member engine.Repository, p string) (engine.Checksums, error) {
	body, err := a.proxySmall(ctx, member, p+".sha1", false)
	if err != nil {
		if apperr.Is(err, apperr.NotFound) {
			return engine.Checksums{}, err
		}
		return engine.Checksums{}, nil
	}
	sum := firstField(body)
	if len(sum) != 40 {
		return engine.Checksums{}, nil
	}
	return engine.Checksums{SHA1: strings.ToLower(sum)}, nil
}

func firstField(b []byte) string {
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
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
	cache       string
	aborted     bool
}

func (s *responseSink) Begin(info engine.ObjectInfo) error {
	h := s.w.Header()
	ct := info.ContentType
	if ct == "" || ct == "application/octet-stream" {
		ct = s.contentType
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", s.cache)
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

func contentType(p string) string {
	switch {
	case strings.HasSuffix(p, ".jar"), strings.HasSuffix(p, ".war"), strings.HasSuffix(p, ".ear"):
		return "application/java-archive"
	case strings.HasSuffix(p, ".pom"), strings.HasSuffix(p, ".xml"):
		return "application/xml"
	case strings.HasSuffix(p, ".zip"):
		return "application/zip"
	case strings.HasSuffix(p, ".gz"), strings.HasSuffix(p, ".tgz"):
		return "application/gzip"
	case strings.HasSuffix(p, ".asc"), strings.HasSuffix(p, ".txt"):
		return "text/plain; charset=utf-8"
	case strings.HasSuffix(p, ".json"), strings.HasSuffix(p, ".module"):
		return "application/json"
	}
	return "application/octet-stream"
}

func (a *Adapter) writeTarget(ctx context.Context, repo engine.Repository) (engine.Repository, error) {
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

func (a *Adapter) put(w http.ResponseWriter, r *http.Request, repo engine.Repository, p string, who engine.Principal) {
	ctx := r.Context()
	target, err := a.writeTarget(ctx, repo)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !a.authz.Can(ctx, who, target, p, engine.ActionWrite) {
		a.deny(w, r, who)
		return
	}
	mp, err := Parse(p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	switch mp.Kind {
	case KindDirectory:
		err = apperr.New(apperr.Invalid, "cannot upload to a directory")
	case KindMetadata:
		err = a.putMetadata(ctx, target, mp, r, who)
	case KindChecksum:
		err = a.putChecksum(ctx, target, mp, r, who)
	case KindArtifact:
		_, err = a.putArtifact(ctx, target, mp, r.Body, who)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *Adapter) putMetadata(ctx context.Context, repo engine.Repository, mp Path, r *http.Request, who engine.Principal) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSmallBody+1))
	if err != nil {
		return apperr.Wrap(apperr.Invalid, "read request body", err)
	}
	if len(body) > maxSmallBody {
		return apperr.New(apperr.TooLarge, "metadata file too large")
	}
	if !bytes.Contains(body, []byte("<plugins>")) {
		return nil
	}
	if _, err := ParseMetadata(body); err != nil {
		return err
	}
	_, err = a.eng.Put(ctx, engine.PutRequest{
		Repo: repo, Path: mp.Raw, Body: bytes.NewReader(body),
		ContentType: "application/xml", Mutable: true, Actor: who.Name(),
	})
	return err
}

func (a *Adapter) putChecksum(ctx context.Context, repo engine.Repository, mp Path, r *http.Request, who engine.Principal) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxChecksumBody))
	if err != nil {
		return apperr.Wrap(apperr.Invalid, "read request body", err)
	}
	if mp.Base.Kind != KindArtifact {
		return nil
	}
	as, err := a.eng.FindVisibleAsset(ctx, repo, mp.Base.Raw)
	if err != nil {
		if apperr.Is(err, apperr.NotFound) {
			return nil
		}
		return err
	}
	want := pickSum(as.Checksums, mp.Algo)
	got := strings.ToLower(firstField(body))
	if want == "" || got == want {
		return nil
	}
	if _, derr := a.eng.DeleteAsset(ctx, repo, mp.Base.Raw, who.Name()); derr != nil {
		a.log.WarnContext(ctx, "delete asset after checksum mismatch failed", obs.FieldRepo, repo.Name, obs.FieldPath, mp.Base.Raw, obs.FieldError, derr)
	}
	return apperr.New(apperr.ChecksumMismatch, mp.Algo+" checksum does not match the uploaded file; the file was removed")
}

func checkVersionPolicy(repo engine.Repository, c Coord) error {
	switch RepoSettings(repo).VersionPolicy {
	case VersionRelease:
		if c.Snapshot {
			return apperr.New(apperr.Invalid, "release repository does not accept snapshot versions")
		}
	case VersionSnapshot:
		if !c.Snapshot {
			return apperr.New(apperr.Invalid, "snapshot repository does not accept release versions")
		}
	}
	return nil
}

func (a *Adapter) putArtifact(ctx context.Context, repo engine.Repository, mp Path, body io.Reader, who engine.Principal) (engine.Asset, error) {
	if err := checkVersionPolicy(repo, mp.Coord); err != nil {
		return engine.Asset{}, err
	}
	if err := a.checkPackageName(ctx, repo, mp); err != nil {
		return engine.Asset{}, err
	}
	return a.putCoordinates(ctx, engine.PutRequest{Repo: repo, Path: mp.Raw, Body: body, Actor: who.Name()}, mp)
}

func (a *Adapter) putCoordinates(ctx context.Context, req engine.PutRequest, mp Path) (engine.Asset, error) {
	meta, _ := json.Marshal(map[string]string{"group_id": mp.Coord.GroupID, "artifact_id": mp.Coord.ArtifactID})
	req.ContentType = contentType(mp.Raw)
	req.Coordinates = &engine.Coordinates{
		Package:   mp.Coord.PackageName(),
		Namespace: mp.Coord.GroupID,
		Version:   mp.Coord.Version,
		Metadata:  meta,
	}
	req.Mutable = mp.Coord.Snapshot && mp.Coord.Timestamp == ""
	var pom *capture
	if isMainPOM(mp.Coord) {
		pom = &capture{}
		req.Body = io.TeeReader(req.Body, pom)
	}
	asset, err := a.eng.Put(ctx, req)
	switch {
	case err != nil:
	case pom != nil:
		a.recordPOM(ctx, req.Repo, asset, pom)
	case isMainJar(mp.Coord):
		a.recordJar(ctx, req.Repo, asset)
	}
	return asset, err
}

func upstreamProbePath(groupID, artifactID string) string {
	return ArtifactDir(groupID, artifactID) + "/" + MetadataFile
}

func (a *Adapter) checkPackageName(ctx context.Context, repo engine.Repository, mp Path) error {
	if !repo.Config.UpstreamNameCheck() {
		return nil
	}
	upstreams, err := a.repos.UpstreamProxies(ctx, repo)
	if err != nil {
		return err
	}
	return a.eng.CheckPackageName(ctx, engine.NameCheck{
		Repo: repo, Package: mp.Coord.PackageName(), Path: mp.Raw,
		Probe: upstreamProbePath(mp.Coord.GroupID, mp.Coord.ArtifactID), Upstreams: upstreams,
	})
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

var browseTemplate = template.Must(template.New("browse").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>{{.Repo}}/{{.Dir}}</title></head>
<body><h1>{{.Repo}}/{{.Dir}}</h1><ul>
{{if .Dir}}<li><a href="../">../</a></li>{{end}}
{{range .Entries}}<li><a href="{{.Href}}">{{.Label}}</a></li>
{{end}}</ul>{{if .Next}}<p><a href="?cursor={{.Next}}">next</a></p>{{end}}</body></html>
`))

type browseEntry struct {
	Href  string
	Label string
}

func (a *Adapter) browse(w http.ResponseWriter, r *http.Request, repo engine.Repository, members []engine.Repository, dir string) {
	ctx := r.Context()
	dir = strings.TrimSuffix(dir, "/")
	cursor := r.URL.Query().Get("cursor")
	sources := []engine.Repository{repo}
	if repo.Type == engine.TypeGroup {
		sources = members
		cursor = ""
	}
	seen := map[string]bool{}
	var entries []browseEntry
	next := ""
	for _, src := range sources {
		names, nc, err := a.listDir(ctx, src, dir, cursor)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if repo.Type != engine.TypeGroup {
			next = nc
		}
		for _, n := range names {
			if !seen[n] {
				seen[n] = true
				entries = append(entries, browseEntry{Href: n, Label: n})
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Label < entries[j].Label })
	if dir != "" && len(entries) == 0 {
		a.fail(w, r, apperr.New(apperr.NotFound, "directory not found"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_ = browseTemplate.Execute(w, map[string]any{"Repo": repo.Name, "Dir": dir, "Entries": entries, "Next": next})
}

func (a *Adapter) listDir(ctx context.Context, repo engine.Repository, dir, cursor string) ([]string, string, error) {
	store := a.eng.Store()
	switch repo.Type {
	case engine.TypeHosted:
		page, err := store.ListDirectory(ctx, repo.ID, dir, cursor, browsePageSize)
		if err != nil {
			return nil, "", err
		}
		names := make([]string, 0, len(page.Items))
		for _, e := range page.Items {
			if e.IsDir {
				names = append(names, e.Name+"/")
			} else {
				names = append(names, e.Name)
			}
		}
		return names, page.NextCursor, nil
	case engine.TypeProxy:
		page, err := store.ListProxyEntries(ctx, repo.ID, dir, cursor, browsePageSize)
		if err != nil {
			return nil, "", err
		}
		prefix := ""
		if dir != "" {
			prefix = dir + "/"
		}
		set := map[string]bool{}
		var names []string
		for _, e := range page.Items {
			if e.Negative {
				continue
			}
			rest := strings.TrimPrefix(e.Path, prefix)
			name := rest
			if i := strings.Index(rest, "/"); i >= 0 {
				name = rest[:i+1]
			}
			if !set[name] {
				set[name] = true
				names = append(names, name)
			}
		}
		return names, page.NextCursor, nil
	}
	return nil, "", nil
}
