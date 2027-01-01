package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/migration"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

type RepositoryWriter struct {
	store        engine.RepositoryStore
	repos        *engine.RepoCache
	blobs        engine.Blobs
	auth         *auth.Service
	bucketPrefix string
	autoCreate   bool
}

type RepositoryWriterDeps struct {
	Store             engine.RepositoryStore
	Repos             *engine.RepoCache
	Blobs             engine.Blobs
	Auth              *auth.Service
	BucketPrefix      string
	AutoCreateBuckets bool
}

func NewRepositoryWriter(d RepositoryWriterDeps) *RepositoryWriter {
	return &RepositoryWriter{store: d.Store, repos: d.Repos, blobs: d.Blobs, auth: d.Auth, bucketPrefix: d.BucketPrefix, autoCreate: d.AutoCreateBuckets}
}

var _ migration.Repositories = (*RepositoryWriter)(nil)

func (w *RepositoryWriter) Get(ctx context.Context, name string) (engine.Repository, error) {
	return w.store.GetRepository(ctx, name)
}

func (w *RepositoryWriter) Create(ctx context.Context, repo engine.Repository, actor string) (engine.Repository, error) {
	if !repoNamePattern.MatchString(repo.Name) {
		return engine.Repository{}, apperr.New(apperr.Invalid, "repository name may contain letters, digits, dot, underscore and hyphen")
	}
	repo.Bucket = engine.BucketName(w.bucketPrefix, repo.Format, repo.Type)
	if err := ensureBucket(ctx, w.blobs, w.autoCreate, repo.Bucket); err != nil {
		return engine.Repository{}, err
	}
	created, err := w.store.CreateRepository(ctx, repo)
	if err != nil {
		return engine.Repository{}, err
	}
	w.repos.Invalidate()
	w.auth.Audit(ctx, auth.AuditEntry{Actor: actor, Action: "repository_create", Repository: created.Name, Result: "success", Details: map[string]any{"source": "nexus_migration"}})
	return created, nil
}

func (w *RepositoryWriter) Update(ctx context.Context, repo engine.Repository, actor string) (engine.Repository, error) {
	updated, err := w.store.UpdateRepository(ctx, repo)
	if err != nil {
		return engine.Repository{}, err
	}
	w.repos.Invalidate()
	w.auth.Audit(ctx, auth.AuditEntry{Actor: actor, Action: "repository_update", Repository: updated.Name, Result: "success", Details: map[string]any{"source": "nexus_migration"}})
	return updated, nil
}

func toNexusSource(n *model.NexusSource) *gen.NexusSource {
	if n == nil || n.URL == "" {
		return nil
	}
	has := n.Password != ""
	return &gen.NexusSource{Url: n.URL, Repository: strPtr(n.Repository), Username: strPtr(n.Username), HasPassword: &has}
}

func validNexusURL(raw string) (string, error) {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", apperr.New(apperr.Invalid, "nexus url must be an absolute http or https URL")
	}
	if u.User != nil {
		return "", apperr.New(apperr.Invalid, "nexus url must not contain credentials")
	}
	return raw, nil
}

func applyNexusSource(prev *model.NexusSource, in *gen.NexusSource) (*model.NexusSource, error) {
	if in == nil {
		return prev, nil
	}
	if strings.TrimSpace(in.Url) == "" {
		return nil, nil
	}
	u, err := validNexusURL(in.Url)
	if err != nil {
		return nil, err
	}
	out := &model.NexusSource{URL: u, Repository: strings.TrimSpace(deref(in.Repository)), Username: strings.TrimSpace(deref(in.Username)), Password: deref(in.Password)}
	if strings.ContainsAny(out.Repository, "/?#") {
		return nil, apperr.New(apperr.Invalid, "nexus repository must be a repository name")
	}
	if out.Password == "" && prev != nil && out.Username == prev.Username {
		out.Password = prev.Password
	}
	return out, nil
}

func (s *Server) SetRepositoryMigration(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.RepositoryMigrationInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	repo, err := s.eng.Store().GetRepository(ctx, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	state := model.MigrationState(in.State)
	if !model.ValidMigrationState(state) {
		s.fail(w, r, apperr.New(apperr.Invalid, "state must be local, dual_read or passthrough"))
		return
	}
	if state == model.MigrationDualRead && repo.Type != engine.TypeHosted {
		s.fail(w, r, apperr.New(apperr.Invalid, "dual_read is only available for hosted repositories"))
		return
	}
	nexus, err := applyNexusSource(repo.Config.Nexus, in.Nexus)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	repo.Config.Nexus = nexus
	if state != model.MigrationLocal && repo.NexusURL() == "" {
		s.fail(w, r, apperr.New(apperr.Invalid, "a Nexus source is required for passthrough and dual_read"))
		return
	}
	from := repo.MigrationState()
	repo.Migration = state
	updated, err := s.eng.Store().UpdateRepository(ctx, repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.repos.Invalidate()
	details := map[string]any{"from": from, "to": state}
	if nexus != nil {
		details["nexus_url"], details["nexus_repository"] = nexus.URL, repo.NexusURL()
	}
	s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "repository_migration_state", Repository: name, Result: "success", Details: details})
	s.log.InfoContext(ctx, "repository migration state changed", obs.FieldRepo, name, "from", string(from), obs.FieldState, string(state), obs.FieldUser, p.Username)
	writeJSON(w, http.StatusOK, s.toRepository(ctx, updated, p))
}

func toNexusRepository(n migration.NexusRepository) gen.NexusRepository {
	out := gen.NexusRepository{
		Name: n.Name, Format: n.Format, Type: n.Type, Url: strPtr(n.URL), Supported: n.Supported,
		PackhouseExists: n.PackhouseExists, RemoteUrl: strPtr(n.RemoteURL),
		PackhouseFormat: strPtr(string(n.PackhouseFormat)), PackhouseType: strPtr(string(n.PackhouseType)),
	}
	if n.Members != nil {
		members := append([]string{}, n.Members...)
		out.Members = &members
	}
	return out
}

func connection(in gen.NexusConnection) migration.Connection {
	return migration.Connection{URL: in.Url, Username: strings.TrimSpace(deref(in.Username)), Password: deref(in.Password)}
}

func (s *Server) ConnectNexus(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.NexusConnection
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	repos, err := s.migrations.Connect(r.Context(), connection(in))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.NexusRepositoryList{Items: make([]gen.NexusRepository, 0, len(repos))}
	for _, n := range repos {
		out.Items = append(out.Items, toNexusRepository(n))
	}
	writeJSON(w, http.StatusOK, out)
}

func toCounters(c model.MigrationCounters) gen.MigrationCounters {
	return gen.MigrationCounters{
		Listed: c.Listed, Imported: c.Imported, Skipped: c.Skipped, Failed: c.Failed,
		Derived: c.Derived, OutOfWindow: c.OutOfWindow, Bytes: c.Bytes,
	}
}

func toMigrationJob(j model.MigrationJob) gen.MigrationJob {
	out := gen.MigrationJob{
		Id: j.ID, Name: j.Name, Mode: gen.MigrationMode(j.Mode), Status: gen.MigrationJobStatus(j.Status), NexusUrl: j.NexusURL,
		Username: strPtr(j.Username), Conflict: gen.MigrationConflict(j.Options.Conflict), Since: timePtr(j.Options.Since),
		Until: timePtr(j.Options.Until), Totals: toCounters(j.Totals()), Error: strPtr(j.Error), CreatedBy: j.CreatedBy,
		CreatedAt: j.CreatedAt.UTC(), StartedAt: timePtr(j.StartedAt), FinishedAt: timePtr(j.FinishedAt), UpdatedAt: j.UpdatedAt.UTC(),
		Repositories: make([]gen.MigrationJobRepository, 0, len(j.Repos)),
	}
	if j.Options.BytesPerSecond > 0 {
		v := j.Options.BytesPerSecond
		out.RateLimitBytesPerSecond = &v
	}
	if j.Options.FilesPerSecond > 0 {
		v := j.Options.FilesPerSecond
		out.RateLimitFilesPerSecond = &v
	}
	for _, r := range j.Repos {
		out.Repositories = append(out.Repositories, gen.MigrationJobRepository{
			Source: r.Source, SourceType: r.SourceType, SourceFormat: r.SourceFormat, Target: r.Target,
			Action: gen.MigrationAction(r.Action), Message: strPtr(r.Message), Done: r.Done, Counters: toCounters(r.Counters),
		})
	}
	if (j.Status == model.JobRunning || j.Status == model.JobQueued) && j.Index < len(j.Repos) {
		out.CurrentRepository = strPtr(j.Repos[j.Index].Source)
	}
	return out
}

func toMigrationItem(it model.MigrationItem) gen.MigrationItem {
	return gen.MigrationItem{
		Id: it.ID, Repository: it.Repository, Target: it.Target, Path: it.Path, Status: gen.MigrationItemStatus(it.Status),
		Reason: strPtr(it.Reason), Size: it.Size, Sha1: strPtr(it.SHA1), Sha256: strPtr(it.SHA256),
		Checksum: gen.MigrationItemChecksum(it.Checksum), CreatedAt: it.CreatedAt.UTC(),
	}
}

func (s *Server) ListMigrations(w http.ResponseWriter, r *http.Request, params gen.ListMigrationsParams) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.migrations.List(r.Context(), deref(params.Cursor), deref(params.Limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.MigrationJobPage{Items: make([]gen.MigrationJob, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, j := range page.Items {
		out.Items = append(out.Items, toMigrationJob(j))
	}
	writeJSON(w, http.StatusOK, out)
}

func jobInput(in gen.MigrationJobInput) migration.JobInput {
	out := migration.JobInput{
		Name: deref(in.Name), Connection: connection(in.Connection), Mode: model.MigrationMode(deref(in.Mode)),
		Options: model.MigrationOptions{
			Conflict: model.ConflictPolicy(deref(in.Conflict)), BytesPerSecond: deref(in.RateLimitBytesPerSecond),
			FilesPerSecond: deref(in.RateLimitFilesPerSecond), Since: timePtr(in.Since), Until: timePtr(in.Until),
		},
	}
	for _, m := range in.Repositories {
		create := true
		if m.Create != nil {
			create = *m.Create
		}
		out.Mappings = append(out.Mappings, migration.Mapping{Source: m.Source, Target: deref(m.Target), Create: create})
	}
	return out
}

func (s *Server) auditJob(r *http.Request, actor, action string, j model.MigrationJob, err error) {
	result := "success"
	details := map[string]any{"job_id": j.ID, "name": j.Name, "mode": j.Mode, "nexus_url": j.NexusURL}
	if err != nil {
		result = "failure"
		details["error"] = apperr.MessageOf(err)
	}
	s.auth.Audit(r.Context(), auth.AuditEntry{Actor: actor, RemoteAddr: remoteAddr(r), Action: action, Result: result, Details: details})
}

func (s *Server) CreateMigration(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.MigrationJobInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	job, err := s.migrations.Create(r.Context(), jobInput(in), p.Username)
	if err != nil {
		s.auditJob(r, p.Username, "migration_create", model.MigrationJob{Name: deref(in.Name), NexusURL: in.Connection.Url}, err)
		s.fail(w, r, err)
		return
	}
	s.auditJob(r, p.Username, "migration_create", job, nil)
	writeJSON(w, http.StatusCreated, toMigrationJob(job))
}

func (s *Server) GetMigration(w http.ResponseWriter, r *http.Request, id gen.ID) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	job, err := s.migrations.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toMigrationJob(job))
}

func (s *Server) transitionJob(w http.ResponseWriter, r *http.Request, id int64, action string, fn func(context.Context, int64) (model.MigrationJob, error)) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	job, err := fn(r.Context(), id)
	if err != nil {
		if !apperr.Is(err, apperr.NotFound) {
			s.auditJob(r, p.Username, action, job, err)
		}
		s.fail(w, r, err)
		return
	}
	s.auditJob(r, p.Username, action, job, nil)
	s.log.InfoContext(r.Context(), "migration job "+action, obs.FieldJob, id, obs.FieldUser, p.Username)
	writeJSON(w, http.StatusOK, toMigrationJob(job))
}

func (s *Server) CancelMigration(w http.ResponseWriter, r *http.Request, id gen.ID) {
	s.transitionJob(w, r, id, "migration_cancel", s.migrations.Cancel)
}

func (s *Server) ResumeMigration(w http.ResponseWriter, r *http.Request, id gen.ID) {
	s.transitionJob(w, r, id, "migration_resume", s.migrations.Resume)
}

func (s *Server) ListMigrationItems(w http.ResponseWriter, r *http.Request, id gen.ID, params gen.ListMigrationItemsParams) {
	if _, err := s.requireAdmin(r); err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.migrations.Items(r.Context(), id, model.MigrationItemStatus(deref(params.Status)), deref(params.Cursor), deref(params.Limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := gen.MigrationItemPage{Items: make([]gen.MigrationItem, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, it := range page.Items {
		out.Items = append(out.Items, toMigrationItem(it))
	}
	writeJSON(w, http.StatusOK, out)
}
