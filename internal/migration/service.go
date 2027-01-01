package migration

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const maxJobNameLength = 200

type Store interface {
	CreateMigrationJob(ctx context.Context, j model.MigrationJob) (model.MigrationJob, error)
	GetMigrationJob(ctx context.Context, id int64) (model.MigrationJob, error)
	ListMigrationJobs(ctx context.Context, cursor string, limit int) (model.Page[model.MigrationJob], error)
	ClaimMigrationJob(ctx context.Context, owner string, now, until time.Time) (model.MigrationJob, bool, error)
	RenewMigrationLease(ctx context.Context, id int64, owner string, now, until time.Time) error
	SaveMigrationProgress(ctx context.Context, p model.MigrationProgress) error
	FinishMigrationJob(ctx context.Context, id int64, owner string, status model.MigrationJobStatus, message string, at time.Time) error
	ReleaseMigrationLease(ctx context.Context, id int64, owner string, at time.Time) error
	TransitionMigrationJob(ctx context.Context, id int64, from []model.MigrationJobStatus, to model.MigrationJobStatus, at time.Time) (model.MigrationJob, error)
	ListMigrationItems(ctx context.Context, jobID int64, status model.MigrationItemStatus, cursor string, limit int) (model.Page[model.MigrationItem], error)
}

type Repositories interface {
	Get(ctx context.Context, name string) (engine.Repository, error)
	Create(ctx context.Context, repo engine.Repository, actor string) (engine.Repository, error)
	Update(ctx context.Context, repo engine.Repository, actor string) (engine.Repository, error)
}

type Auditor interface {
	Audit(ctx context.Context, e model.AuditEntry)
}

type Config struct {
	Interval time.Duration
	Lease    time.Duration
	Timeout  time.Duration
}

func (c Config) withDefaults() Config {
	if c.Interval <= 0 {
		c.Interval = 5 * time.Second
	}
	if c.Lease <= 0 {
		c.Lease = 2 * time.Minute
	}
	if c.Timeout <= 0 {
		c.Timeout = time.Minute
	}
	return c
}

type Options struct {
	Store        Store
	Engine       *engine.Engine
	Repositories Repositories
	Formats      *format.Registry
	Clock        clock.Clock
	Logger       *slog.Logger
	Metrics      *obs.Metrics
	Audit        Auditor
	Transport    http.RoundTripper
	NodeID       string
	Config       Config
}

type Service struct {
	store     Store
	eng       *engine.Engine
	repos     Repositories
	formats   *format.Registry
	importers map[model.Format]engine.Importer
	clock     clock.Clock
	log       *slog.Logger
	metrics   *obs.Metrics
	audit     Auditor
	transport http.RoundTripper
	node      string
	cfg       Config
}

func New(o Options) *Service {
	imps := map[model.Format]engine.Importer{}
	if o.Formats != nil {
		for _, m := range o.Formats.Modules() {
			if imp, ok := m.(format.Importer); ok {
				imps[m.Format()] = imp
			}
		}
	}
	return &Service{
		store: o.Store, eng: o.Engine, repos: o.Repositories, formats: o.Formats, importers: imps, clock: o.Clock, log: o.Logger,
		metrics: o.Metrics, audit: o.Audit, transport: o.Transport, node: o.NodeID, cfg: o.Config.withDefaults(),
	}
}

func (s *Service) Config() Config {
	return s.cfg
}

func (s *Service) Connect(ctx context.Context, conn Connection) ([]NexusRepository, error) {
	c, err := newClient(conn, s.transport, s.cfg.Timeout)
	if err != nil {
		return nil, err
	}
	repos, err := c.Repositories(ctx)
	if err != nil {
		return nil, err
	}
	for i := range repos {
		if r, err := s.repos.Get(ctx, repos[i].Name); err == nil {
			repos[i].PackhouseExists, repos[i].PackhouseType = true, r.Type
		}
		if m, ok := s.formats.NexusModule(repos[i].Format); ok {
			repos[i].PackhouseFormat = m.Format()
			_, repos[i].Supported = s.importers[m.Format()]
		}
	}
	slices.SortFunc(repos, func(a, b NexusRepository) int { return strings.Compare(a.Name, b.Name) })
	return repos, nil
}

type Mapping struct {
	Source string
	Target string
	Create bool
}

type JobInput struct {
	Name       string
	Connection Connection
	Mode       model.MigrationMode
	Options    model.MigrationOptions
	Mappings   []Mapping
}

func (in *JobInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) > maxJobNameLength {
		return apperr.New(apperr.Invalid, "name must be at most 200 characters")
	}
	if in.Mode == "" {
		in.Mode = model.MigrationImport
	}
	if in.Mode != model.MigrationImport && in.Mode != model.MigrationAssess {
		return apperr.New(apperr.Invalid, "mode must be import or assess")
	}
	if in.Options.Conflict == "" {
		in.Options.Conflict = model.ConflictSkip
	}
	if in.Options.Conflict != model.ConflictSkip && in.Options.Conflict != model.ConflictOverwrite {
		return apperr.New(apperr.Invalid, "conflict must be skip or overwrite")
	}
	if in.Options.BytesPerSecond < 0 || in.Options.FilesPerSecond < 0 {
		return apperr.New(apperr.Invalid, "rate limits must not be negative")
	}
	if in.Options.Since != nil && in.Options.Until != nil && !in.Options.Since.Before(*in.Options.Until) {
		return apperr.New(apperr.Invalid, "since must be before until")
	}
	if len(in.Mappings) == 0 {
		return apperr.New(apperr.Invalid, "at least one repository is required")
	}
	seen := map[string]bool{}
	for i, m := range in.Mappings {
		m.Source, m.Target = strings.TrimSpace(m.Source), strings.TrimSpace(m.Target)
		if m.Source == "" {
			return apperr.New(apperr.Invalid, "source repository is required")
		}
		if m.Target == "" {
			m.Target = m.Source
		}
		if seen[m.Source] {
			return apperr.New(apperr.Invalid, "repository "+m.Source+" is listed twice")
		}
		seen[m.Source] = true
		in.Mappings[i] = m
	}
	return nil
}

func typeRank(t string) int {
	switch t {
	case string(model.TypeHosted):
		return 0
	case string(model.TypeProxy):
		return 1
	}
	return 2
}

func (s *Service) Create(ctx context.Context, in JobInput, actor string) (model.MigrationJob, error) {
	if err := in.normalize(); err != nil {
		return model.MigrationJob{}, err
	}
	nexusRepos, err := s.Connect(ctx, in.Connection)
	if err != nil {
		return model.MigrationJob{}, err
	}
	byName := map[string]NexusRepository{}
	for _, r := range nexusRepos {
		byName[r.Name] = r
	}
	plan := make([]planned, 0, len(in.Mappings))
	for _, m := range in.Mappings {
		src, ok := byName[m.Source]
		if !ok {
			return model.MigrationJob{}, apperr.New(apperr.Invalid, "nexus has no repository named "+m.Source)
		}
		plan = append(plan, planned{mapping: m, source: src})
	}
	slices.SortStableFunc(plan, func(a, b planned) int { return typeRank(a.source.Type) - typeRank(b.source.Type) })
	targets := map[string]string{}
	for _, p := range plan {
		targets[p.source.Name] = p.mapping.Target
	}
	conn := in.Connection
	conn.URL = strings.TrimSuffix(strings.TrimSpace(conn.URL), "/")
	repos := make([]model.MigrationRepo, 0, len(plan))
	for _, p := range plan {
		repos = append(repos, s.apply(ctx, in.Mode, conn, p, targets, actor))
	}
	now := s.clock.Now()
	name := in.Name
	if name == "" {
		name = "nexus " + now.Format("2006-01-02 15:04")
	}
	job, err := s.store.CreateMigrationJob(ctx, model.MigrationJob{
		Name: name, Mode: in.Mode, Status: model.JobQueued, NexusURL: conn.URL, Username: conn.Username, Password: conn.Password,
		Options: in.Options, Repos: repos, CreatedBy: actor, CreatedAt: now,
	})
	if err != nil {
		return model.MigrationJob{}, err
	}
	s.log.InfoContext(ctx, "migration job created", obs.FieldJob, job.ID, obs.FieldUser, actor, "mode", string(job.Mode), obs.FieldCount, len(repos))
	return job, nil
}

type planned struct {
	mapping Mapping
	source  NexusRepository
}

func skipRepo(r model.MigrationRepo, msg string) model.MigrationRepo {
	r.Action, r.Message, r.Done = model.ActionSkipRepo, msg, true
	return r
}

func (s *Service) apply(ctx context.Context, mode model.MigrationMode, conn Connection, p planned, targets map[string]string, actor string) model.MigrationRepo {
	src := p.source
	r := model.MigrationRepo{Source: src.Name, SourceType: src.Type, SourceFormat: src.Format, Format: src.PackhouseFormat, Target: p.mapping.Target}
	if !src.Supported {
		return skipRepo(r, "format "+src.Format+" is not supported")
	}
	existing, err := s.repos.Get(ctx, r.Target)
	exists := err == nil
	if err != nil && !apperr.Is(err, apperr.NotFound) {
		return skipRepo(r, apperr.MessageOf(err))
	}
	if exists && (existing.Format != src.PackhouseFormat || string(existing.Type) != src.Type) {
		return skipRepo(r, "target "+r.Target+" exists as a "+string(existing.Format)+" "+string(existing.Type)+" repository")
	}
	if !exists && !p.mapping.Create {
		return skipRepo(r, "target "+r.Target+" does not exist")
	}
	nexus := &model.NexusSource{URL: conn.URL, Repository: src.Name, Username: conn.Username, Password: conn.Password}
	switch src.Type {
	case string(model.TypeHosted):
		r.Action = model.ActionImportFiles
		if mode == model.MigrationAssess {
			return r
		}
		if !exists {
			repo := engine.Repository{Name: r.Target, Format: src.PackhouseFormat, Type: model.TypeHosted, Config: s.hostedConfig(src)}
			repo.Config.Nexus = nexus
			if _, err := s.repos.Create(ctx, repo, actor); err != nil {
				return skipRepo(r, "create "+r.Target+": "+apperr.MessageOf(err))
			}
			r.Message = "created hosted repository"
			return r
		}
		return s.attachSource(ctx, r, existing, nexus, actor)
	case string(model.TypeProxy):
		r.Action, r.Done = model.ActionConfigure, true
		if mode == model.MigrationAssess {
			r.Message = "proxy configuration is not applied in assess mode"
			return r
		}
		if exists {
			return s.attachSource(ctx, r, existing, nexus, actor)
		}
		if src.RemoteURL == "" {
			return skipRepo(r, "nexus did not report the remote URL of this proxy")
		}
		repo := engine.Repository{Name: r.Target, Format: src.PackhouseFormat, Type: model.TypeProxy, Config: model.RepoConfig{
			Visibility: model.VisibilityPublic, Proxy: &model.ProxyConfig{UpstreamURL: src.RemoteURL, Mode: model.ProxyOnline}, Nexus: nexus,
		}}
		if _, err := s.repos.Create(ctx, repo, actor); err != nil {
			return skipRepo(r, "create "+r.Target+": "+apperr.MessageOf(err))
		}
		r.Message = "created proxy repository for " + src.RemoteURL + "; the cache is not copied"
		return r
	case string(model.TypeGroup):
		return s.applyGroup(ctx, mode, r, src, exists, existing, nexus, targets, actor)
	}
	return skipRepo(r, "repository type "+src.Type+" is not supported")
}

func (s *Service) attachSource(ctx context.Context, r model.MigrationRepo, existing engine.Repository, nexus *model.NexusSource, actor string) model.MigrationRepo {
	if existing.Config.Nexus != nil && existing.Config.Nexus.URL != "" {
		r.Message = "existing repository"
		return r
	}
	existing.Config.Nexus = nexus
	if _, err := s.repos.Update(ctx, existing, actor); err != nil {
		r.Message = "existing repository; setting its Nexus source failed: " + apperr.MessageOf(err)
		return r
	}
	r.Message = "existing repository; Nexus source set"
	return r
}

func (s *Service) applyGroup(ctx context.Context, mode model.MigrationMode, r model.MigrationRepo, src NexusRepository, exists bool, existing engine.Repository, nexus *model.NexusSource, targets map[string]string, actor string) model.MigrationRepo {
	r.Action, r.Done = model.ActionConfigure, true
	if mode == model.MigrationAssess {
		r.Message = "group configuration is not applied in assess mode"
		return r
	}
	if exists {
		return s.attachSource(ctx, r, existing, nexus, actor)
	}
	var members []model.Member
	var missing []string
	for i, name := range src.Members {
		target := name
		if t, ok := targets[name]; ok {
			target = t
		}
		m, err := s.repos.Get(ctx, target)
		if err != nil || m.Format != src.PackhouseFormat || m.Type == model.TypeGroup {
			missing = append(missing, name)
			continue
		}
		members = append(members, model.Member{RepositoryID: m.ID, Name: m.Name, Type: m.Type, Priority: (i + 1) * 10})
	}
	repo := engine.Repository{Name: r.Target, Format: src.PackhouseFormat, Type: model.TypeGroup, Members: members, Config: model.RepoConfig{
		Visibility: model.VisibilityPublic, Group: &model.GroupConfig{}, Nexus: nexus,
	}}
	if _, err := s.repos.Create(ctx, repo, actor); err != nil {
		return skipRepo(r, "create "+r.Target+": "+apperr.MessageOf(err))
	}
	r.Message = "created group repository"
	if len(missing) > 0 {
		r.Message += "; members not found in Packhouse: " + strings.Join(missing, ", ")
	}
	return r
}

func (s *Service) hostedConfig(src NexusRepository) model.RepoConfig {
	c := model.RepoConfig{Visibility: model.VisibilityPublic, WritePolicy: model.WriteDenyRedeploy}
	if n, ok := format.Capability[format.NexusFormats](s.formats, src.PackhouseFormat); ok {
		c.Settings = n.NexusSettings(src.Attributes)
	}
	var defaultWrite model.WritePolicy
	if st, ok := format.Capability[format.Settings](s.formats, src.PackhouseFormat); ok {
		if normalized, err := st.NormalizeSettings(model.TypeHosted, nil, c.Settings); err == nil {
			c.Settings = normalized
		}
		defaultWrite = st.DefaultWritePolicy(c.Settings)
	}
	switch strings.ToUpper(src.WritePolicy) {
	case "ALLOW":
		c.WritePolicy = model.WriteAllowRedeploy
	case "DENY":
		c.WritePolicy = model.WriteReadOnly
	case "":
		if defaultWrite != "" {
			c.WritePolicy = defaultWrite
		}
	}
	return c
}

func (s *Service) Get(ctx context.Context, id int64) (model.MigrationJob, error) {
	return s.store.GetMigrationJob(ctx, id)
}

func (s *Service) List(ctx context.Context, cursor string, limit int) (model.Page[model.MigrationJob], error) {
	return s.store.ListMigrationJobs(ctx, cursor, limit)
}

func (s *Service) Items(ctx context.Context, id int64, status model.MigrationItemStatus, cursor string, limit int) (model.Page[model.MigrationItem], error) {
	if _, err := s.store.GetMigrationJob(ctx, id); err != nil {
		return model.Page[model.MigrationItem]{}, err
	}
	switch status {
	case "", model.ItemImported, model.ItemSkipped, model.ItemFailed:
	default:
		return model.Page[model.MigrationItem]{}, apperr.New(apperr.Invalid, "status must be imported, skipped or failed")
	}
	return s.store.ListMigrationItems(ctx, id, status, cursor, limit)
}

func (s *Service) Cancel(ctx context.Context, id int64) (model.MigrationJob, error) {
	return s.store.TransitionMigrationJob(ctx, id, []model.MigrationJobStatus{model.JobQueued, model.JobRunning}, model.JobCancelled, s.clock.Now())
}

func (s *Service) Resume(ctx context.Context, id int64) (model.MigrationJob, error) {
	return s.store.TransitionMigrationJob(ctx, id, []model.MigrationJobStatus{model.JobCancelled, model.JobFailed}, model.JobQueued, s.clock.Now())
}
