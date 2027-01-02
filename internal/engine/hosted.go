package engine

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path"
	"strconv"
	"strings"

	"golang.org/x/sync/singleflight"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/obs"
)

const DefaultMaxFileSize int64 = 1 << 30

type Engine struct {
	store      Store
	blobs      Blobs
	clock      clock.Clock
	log        *slog.Logger
	downloads  *DownloadRecorder
	cached     *DownloadRecorder
	fills      *FillRecorder
	upstreams  *Upstreams
	namespaces *Namespaces
	metrics    *obs.Metrics
	events     EventSink
	nodeID     string
	flights    singleflight.Group
}

type Options struct {
	Store      Store
	Blobs      Blobs
	Clock      clock.Clock
	Logger     *slog.Logger
	Metrics    *obs.Metrics
	NodeID     string
	Upstreams  *Upstreams
	Namespaces *Namespaces
	Events     EventSink
}

func New(o Options) *Engine {
	if o.Upstreams == nil {
		o.Upstreams = NewUpstreams(o.Clock, nil)
	}
	return &Engine{
		store:      o.Store,
		blobs:      o.Blobs,
		clock:      o.Clock,
		log:        o.Logger,
		downloads:  NewDownloadRecorder(o.Clock),
		cached:     NewDownloadRecorder(o.Clock),
		fills:      NewFillRecorder(maxPendingFills),
		upstreams:  o.Upstreams,
		namespaces: o.Namespaces,
		metrics:    o.Metrics,
		events:     o.Events,
		nodeID:     o.NodeID,
	}
}

func (e *Engine) Store() Store {
	return e.store
}

func (e *Engine) Clock() clock.Clock {
	return e.clock
}

func (e *Engine) Downloads() *DownloadRecorder {
	return e.downloads
}

func (e *Engine) CacheDownloads() *DownloadRecorder {
	return e.cached
}

type PutRequest struct {
	Repo        Repository
	Path        string
	Body        io.Reader
	ContentType string
	Coordinates *Coordinates
	Mutable     bool
	Actor       string
	Expected    Checksums
	Import      bool
}

func (e *Engine) Put(ctx context.Context, req PutRequest) (Asset, error) {
	repo := req.Repo
	if repo.Type != TypeHosted {
		return Asset{}, apperr.New(apperr.MethodNotAllowed, "only hosted repositories accept uploads")
	}
	if !req.Import && repo.MigrationState() == MigrationPassthrough {
		return Asset{}, apperr.New(apperr.Conflict, "repository "+repo.Name+" is in passthrough mode; uploads go to Nexus until it is switched to dual_read or local").
			WithReason(apperr.RepositoryPassthrough, map[string]any{"repository": repo.Name})
	}
	if !req.Import && repo.Config.WritePolicy == WriteReadOnly {
		return Asset{}, apperr.New(apperr.Forbidden, "repository is read-only").WithReason(apperr.RepositoryReadOnly, map[string]any{"repository": repo.Name})
	}
	p, err := CleanPath(req.Path)
	if err != nil {
		return Asset{}, err
	}
	if p == "" || strings.HasSuffix(p, "/") {
		return Asset{}, apperr.New(apperr.Invalid, "upload path must name a file")
	}
	if req.Coordinates != nil && !NameAllowed(repo.Config.AllowedNames, req.Coordinates.Package) {
		return Asset{}, apperr.New(apperr.Forbidden, "package name is not allowed in this repository").
			WithReason(apperr.NameNotAllowed, map[string]any{"repository": repo.Name, "package": req.Coordinates.Package})
	}
	if err := e.checkVersionReusable(ctx, req); err != nil {
		return Asset{}, err
	}
	existing, err := e.store.FindAsset(ctx, repo.ID, p)
	switch {
	case err == nil:
		return e.overwrite(ctx, req, p, existing)
	case !apperr.Is(err, apperr.NotFound):
		return Asset{}, err
	}
	now := e.clock.Now()
	pending, err := e.store.InsertPendingAsset(ctx, Asset{
		RepositoryID: repo.ID,
		Path:         p,
		Status:       AssetPending,
		ContentType:  req.ContentType,
		UploadedBy:   req.Actor,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	if err != nil {
		return Asset{}, err
	}
	store := e.upload
	if Reindexing(ctx) {
		store = e.indexStored
	}
	sums, size, err := store(ctx, repo, p, req)
	if err != nil {
		e.abandon(ctx, repo, pending, err)
		return Asset{}, err
	}
	pending.Size = size
	pending.Checksums = sums
	return e.commit(ctx, req, pending, p)
}

func (e *Engine) overwrite(ctx context.Context, req PutRequest, p string, existing Asset) (Asset, error) {
	repo := req.Repo
	switch existing.Status {
	case AssetPending:
		return Asset{}, apperr.New(apperr.Conflict, "an upload to this path is already in progress").WithReason(apperr.UploadInProgress, map[string]any{"path": p})
	case AssetPurging:
		return Asset{}, apperr.New(apperr.Conflict, "this file is being purged; finish the purge before uploading it again").WithReason(apperr.PurgeInProgress, map[string]any{"path": p})
	case AssetDeleted:
		if err := e.store.RemoveAssetRow(ctx, repo.ID, existing.ID); err != nil {
			return Asset{}, err
		}
		return e.Put(ctx, req)
	}
	if Reindexing(ctx) {
		return existing, nil
	}
	if !req.Mutable && repo.Config.WritePolicy != WriteAllowRedeploy {
		return Asset{}, apperr.New(apperr.Conflict, "file already exists and the repository does not allow redeployment").
			WithReason(apperr.VersionExists, versionDetails(repo, req.Coordinates, p))
	}
	sums, size, err := e.stagedUpload(ctx, repo, p, req)
	if err != nil {
		return Asset{}, err
	}
	existing.Size = size
	existing.Checksums = sums
	existing.UploadedBy = req.Actor
	if req.ContentType != "" {
		existing.ContentType = req.ContentType
	}
	return e.commit(ctx, req, existing, p)
}

func (e *Engine) stagedUpload(ctx context.Context, repo Repository, p string, req PutRequest) (Checksums, int64, error) {
	if req.Expected == (Checksums{}) {
		return e.upload(ctx, repo, p, req)
	}
	staging := p + ".pkg-staging-" + strconv.FormatInt(e.clock.Now().UnixNano(), 36)
	sums, size, err := e.upload(ctx, repo, staging, req)
	if err != nil {
		return Checksums{}, 0, err
	}
	key := repo.ObjectKey(staging)
	defer func() {
		if derr := e.blobs.Delete(context.WithoutCancel(ctx), repo.Bucket, key); derr != nil {
			e.log.WarnContext(ctx, "delete staging object failed", obs.FieldRepo, repo.Name, obs.FieldPath, staging, obs.FieldError, derr)
		}
	}()
	if err := e.blobs.Copy(ctx, repo.Bucket, key, repo.ObjectKey(p)); err != nil {
		return Checksums{}, 0, apperr.Wrap(apperr.Unavailable, "storage write failed", err)
	}
	return sums, size, nil
}

func (e *Engine) upload(ctx context.Context, repo Repository, p string, req PutRequest) (Checksums, int64, error) {
	limit := repo.Config.MaxFileSize
	if limit <= 0 {
		limit = DefaultMaxFileSize
	}
	hr := newHashingReader(req.Body, limit)
	if err := e.blobs.Put(ctx, repo.Bucket, repo.ObjectKey(p), hr, req.ContentType); err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return Checksums{}, 0, ae
		}
		return Checksums{}, 0, apperr.Wrap(apperr.Unavailable, "storage write failed", err)
	}
	sums := hr.Sums()
	if field := sums.Mismatch(req.Expected); field != "" {
		if derr := e.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(p)); derr != nil {
			e.log.WarnContext(ctx, "delete object after checksum mismatch failed", obs.FieldRepo, repo.Name, obs.FieldPath, p, obs.FieldError, derr)
		}
		return Checksums{}, 0, apperr.New(apperr.ChecksumMismatch, field+" checksum does not match the uploaded content")
	}
	return sums, hr.Size(), nil
}

func (e *Engine) abandon(ctx context.Context, repo Repository, pending Asset, cause error) {
	ctx = context.WithoutCancel(ctx)
	if err := e.store.RemoveAssetRow(ctx, repo.ID, pending.ID); err != nil {
		e.log.WarnContext(ctx, "remove pending asset failed", obs.FieldRepo, repo.Name, obs.FieldPath, pending.Path, obs.FieldError, err)
	}
	if !apperr.Is(cause, apperr.ChecksumMismatch) && !Reindexing(ctx) {
		if err := e.blobs.Delete(ctx, repo.Bucket, repo.ObjectKey(pending.Path)); err != nil {
			e.log.WarnContext(ctx, "delete partial object failed", obs.FieldRepo, repo.Name, obs.FieldPath, pending.Path, obs.FieldError, err)
		}
	}
}

func reusesPurgedVersion(req PutRequest) bool {
	return req.Mutable || req.Repo.Config.WritePolicy == WriteAllowRedeploy
}

func (e *Engine) checkVersionReusable(ctx context.Context, req PutRequest) error {
	if req.Coordinates == nil || reusesPurgedVersion(req) {
		return nil
	}
	pkg, err := e.store.FindPackage(ctx, req.Repo.ID, req.Coordinates.Package)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	v, err := e.store.FindVersion(ctx, pkg.ID, req.Coordinates.Version)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if v.Status == VersionPurged {
		return apperr.New(apperr.Conflict, "version "+v.Version+" of "+pkg.Name+" was purged and its version number cannot be published again; publish a new version").
			WithReason(apperr.VersionPurged, map[string]any{"repository": req.Repo.Name, "package": pkg.Name, "version": v.Version})
	}
	return nil
}

func (e *Engine) commit(ctx context.Context, req PutRequest, a Asset, p string) (Asset, error) {
	a.Status = AssetVisible
	committed, err := e.store.CommitAsset(context.WithoutCancel(ctx), CommitAsset{
		Asset:       a,
		Coordinates: req.Coordinates,
		Directories: ParentDirs(p),
		ReusePurged: reusesPurgedVersion(req),
		Now:         e.clock.Now(),
	})
	if err != nil {
		return Asset{}, err
	}
	if req.Import {
		return committed, nil
	}
	ev := Event{Type: EventAssetPublished, Actor: req.Actor}
	if req.Coordinates != nil {
		ev.Package, ev.Version = req.Coordinates.Package, req.Coordinates.Version
	}
	e.notify(ctx, req.Repo, ev, committed)
	return committed, nil
}

func (e *Engine) FindVisibleAsset(ctx context.Context, repo Repository, p string) (Asset, error) {
	a, err := e.store.FindAsset(ctx, repo.ID, p)
	if err != nil {
		return Asset{}, err
	}
	if a.Status != AssetVisible {
		return Asset{}, apperr.New(apperr.NotFound, "file not found")
	}
	return a, nil
}

type Content struct {
	Asset    Asset
	Body     io.ReadCloser
	Info     ObjectInfo
	Stale    bool
	Source   string
	ETag     string
	Streamed bool
}

func (e *Engine) OpenHosted(ctx context.Context, repo Repository, p string, rng *ByteRange) (Content, error) {
	a, err := e.FindVisibleAsset(ctx, repo, p)
	if err != nil {
		return Content{}, err
	}
	body, info, err := e.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(p), rng)
	if err != nil {
		return Content{}, err
	}
	e.downloads.Record(repo.ID, a.ID)
	return Content{Asset: a, Body: body, Info: info, Source: repo.Name}, nil
}

func (e *Engine) DeleteAsset(ctx context.Context, repo Repository, p, actor string) (Asset, error) {
	a, err := e.FindVisibleAsset(ctx, repo, p)
	if err != nil {
		return Asset{}, err
	}
	if err := e.store.MarkAssetDeleted(ctx, repo.ID, a.ID, e.clock.Now(), actor); err != nil {
		return Asset{}, err
	}
	e.notify(ctx, repo, e.describe(ctx, Event{Type: EventAssetDeleted, Actor: actor}, a), a)
	return a, nil
}

func (e *Engine) RestoreAsset(ctx context.Context, repo Repository, id int64, actor string) error {
	if err := e.store.RestoreAsset(ctx, repo.ID, id, e.clock.Now()); err != nil {
		return err
	}
	if e.events != nil {
		if a, err := e.store.GetAsset(ctx, repo.ID, id); err == nil {
			e.notify(ctx, repo, e.describe(ctx, Event{Type: EventAssetRestored, Actor: actor}, a), a)
		}
	}
	return nil
}

func NameAllowed(patterns []string, name string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pat := range patterns {
		if ok, err := path.Match(pat, name); err == nil && ok {
			return true
		}
	}
	return false
}

func versionDetails(repo Repository, c *Coordinates, path string) map[string]any {
	out := map[string]any{"repository": repo.Name, "path": path}
	if c != nil {
		out["package"], out["version"] = c.Package, c.Version
	}
	return out
}
