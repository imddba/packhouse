package jobs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	restoreActor       = "restore-metadata"
	sourceLocal        = "local"
	restoreSecretBytes = 24
)

type RestoreStore interface {
	CreateRepository(ctx context.Context, r model.Repository) (model.Repository, error)
	CreateNamespace(ctx context.Context, n model.Namespace) (model.Namespace, error)
	CreateUser(ctx context.Context, u model.User) (model.User, error)
	GetUserByName(ctx context.Context, username string) (model.User, error)
	SetUserGroups(ctx context.Context, userID int64, groups []string) error
	CreateToken(ctx context.Context, t model.Token) (model.Token, error)
	FindTokenByHash(ctx context.Context, hash []byte) (model.Token, error)
	CreateGrant(ctx context.Context, g model.Grant) (model.Grant, error)
	CreateWebhook(ctx context.Context, w model.Webhook) (model.Webhook, error)
	PutSetting(ctx context.Context, key string, value []byte) error
}

type RestoreCount struct {
	Created int `json:"created"`
	Skipped int `json:"skipped"`
}

type RestoreReport struct {
	DryRun   bool                    `json:"dry_run"`
	Counts   map[string]RestoreCount `json:"counts"`
	Warnings []string                `json:"warnings"`
}

func (r *RestoreReport) created(kind string) {
	c := r.Counts[kind]
	c.Created++
	r.Counts[kind] = c
}

func (r *RestoreReport) skipped(kind string) {
	c := r.Counts[kind]
	c.Skipped++
	r.Counts[kind] = c
}

func (r *RestoreReport) warn(msg string) {
	r.Warnings = append(r.Warnings, msg)
}

type restore struct {
	s      *Service
	h      ExportHeader
	dry    bool
	report RestoreReport
	repos  map[string]model.Repository
	users  map[string]int64
}

const LatestExportName = "latest"

func (s *Service) OpenExportFrom(ctx context.Context, from string) (*ExportReader, string, error) {
	if from == "" || from == LatestExportName {
		key, err := s.LatestExport(ctx)
		if err != nil {
			return nil, "", err
		}
		r, err := s.OpenExport(ctx, key)
		return r, s.cfg.MetadataBucket + "/" + key, err
	}
	if info, err := os.Stat(from); err == nil && info.Mode().IsRegular() {
		f, err := os.Open(filepath.Clean(from))
		if err != nil {
			return nil, "", apperr.Wrap(apperr.Invalid, "open "+from, err)
		}
		r, err := ReadExport(f, from)
		return r, from, err
	}
	key := strings.TrimPrefix(from, s.cfg.MetadataBucket+"/")
	r, err := s.OpenExport(ctx, key)
	return r, s.cfg.MetadataBucket + "/" + key, err
}

func (s *Service) RestoreMetadata(ctx context.Context, h ExportHeader, dryRun bool) (RestoreReport, error) {
	r := &restore{s: s, h: h, dry: dryRun, report: RestoreReport{DryRun: dryRun, Counts: map[string]RestoreCount{}}, repos: map[string]model.Repository{}, users: map[string]int64{}}
	steps := []func(context.Context) error{r.settings, r.repositories, r.namespaces, r.accounts, r.tokens, r.grants, r.webhooks, r.policies}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return r.report, err
		}
	}
	sort.Strings(r.report.Warnings)
	state := "applied"
	if dryRun {
		state = "dry_run"
	}
	s.log.InfoContext(ctx, "metadata restored", obs.FieldState, state, obs.FieldCount, len(r.report.Warnings))
	if !dryRun && s.audit != nil {
		s.audit.Audit(ctx, model.AuditEntry{
			Actor: restoreActor, Action: "restore_metadata", Result: "success",
			Details: map[string]any{"exported_at": h.ExportedAt, "counts": r.report.Counts, "warnings": len(r.report.Warnings)},
		})
	}
	return r.report, nil
}

func (r *restore) settings(ctx context.Context) error {
	current, err := r.s.store.ListSettings(ctx)
	if err != nil {
		return err
	}
	for _, key := range sortedKeys(r.h.Settings) {
		value := r.h.Settings[key]
		if have, ok := current[key]; ok && jsonEqual(have, value) {
			r.report.skipped("settings")
			continue
		}
		if !r.dry {
			if err := r.s.store.PutSetting(ctx, key, value); err != nil {
				return err
			}
		}
		r.report.created("settings")
	}
	return nil
}

func (r *restore) repositories(ctx context.Context) error {
	existing, err := r.s.store.ListRepositories(ctx)
	if err != nil {
		return err
	}
	for _, repo := range existing {
		r.repos[repo.Name] = repo
	}
	ordered := slices.Clone(r.h.Repositories)
	slices.SortStableFunc(ordered, func(a, b ExportRepository) int {
		return boolOrder(a.Type == model.TypeGroup) - boolOrder(b.Type == model.TypeGroup)
	})
	for _, er := range ordered {
		if have, ok := r.repos[er.Name]; ok {
			if have.Format != er.Format || have.Type != er.Type {
				r.report.warn("repository " + er.Name + " already exists as a " + string(have.Format) + " " + string(have.Type) + " repository; kept as it is")
			}
			r.report.skipped("repositories")
			continue
		}
		repo := model.Repository{Name: er.Name, Format: er.Format, Type: er.Type, Bucket: er.Bucket, Config: er.Config, Migration: model.MigrationState(er.Migration)}
		for i, name := range er.Members {
			m, ok := r.repos[name]
			if !ok {
				r.report.warn("group " + er.Name + ": member " + name + " is neither in the export nor in the database; left out")
				continue
			}
			repo.Members = append(repo.Members, model.Member{RepositoryID: m.ID, Name: m.Name, Type: m.Type, Priority: (i + 1) * 10})
		}
		if secrets := missingSecrets(er.Config); len(secrets) > 0 {
			r.report.warn("repository " + er.Name + ": re-enter " + strings.Join(secrets, " and ") + " on its edit page")
		}
		if !r.dry {
			created, err := r.s.store.CreateRepository(ctx, repo)
			if err != nil {
				return err
			}
			repo = created
		}
		r.repos[repo.Name] = repo
		r.report.created("repositories")
	}
	return nil
}

func missingSecrets(c model.RepoConfig) []string {
	var out []string
	if c.Proxy != nil && c.Proxy.Auth.Type != "" {
		out = append(out, "the upstream "+c.Proxy.Auth.Type+" credential")
	}
	if c.Nexus != nil && c.Nexus.Username != "" {
		out = append(out, "the Nexus password")
	}
	return out
}

func (r *restore) namespaces(ctx context.Context) error {
	existing, err := r.s.store.ListNamespaces(ctx, model.NamespaceFilter{})
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, n := range existing {
		have[string(n.Format)+"\x00"+n.Prefix] = true
	}
	for _, n := range r.h.Namespaces {
		key := string(n.Format) + "\x00" + n.Prefix
		if have[key] {
			r.report.skipped("namespaces")
			continue
		}
		have[key] = true
		if !r.dry {
			_, err := r.s.store.CreateNamespace(ctx, model.Namespace{
				Format: n.Format, Prefix: n.Prefix, OwnerGroup: n.OwnerGroup, Status: model.NamespaceStatus(n.Status), RequestedBy: n.RequestedBy, ReviewedBy: n.ReviewedBy,
			})
			if err != nil {
				return err
			}
		}
		r.report.created("namespaces")
	}
	return nil
}

func (r *restore) accounts(ctx context.Context) error {
	now := r.s.clock.Now()
	locals := 0
	for _, eu := range r.h.Users {
		existing, err := r.s.store.GetUserByName(ctx, eu.Username)
		if err == nil {
			r.users[eu.Username] = existing.ID
			r.report.skipped("users")
			continue
		}
		if !apperr.Is(err, apperr.NotFound) {
			return err
		}
		status := eu.Status
		if status == "" {
			status = "active"
		}
		u := model.User{
			Username: eu.Username, Source: eu.Source, DisplayName: eu.DisplayName, Email: eu.Email, Status: status,
			MustChangePassword: eu.Source == sourceLocal, CreatedAt: now, UpdatedAt: now,
		}
		if eu.Source == sourceLocal {
			locals++
		}
		if !r.dry {
			created, err := r.s.store.CreateUser(ctx, u)
			if err != nil {
				return err
			}
			if len(eu.Groups) > 0 {
				if err := r.s.store.SetUserGroups(ctx, created.ID, eu.Groups); err != nil {
					return err
				}
			}
			r.users[eu.Username] = created.ID
		} else {
			r.users[eu.Username] = 0
		}
		r.report.created("users")
	}
	if locals > 0 {
		r.report.warn("local accounts have no password until an administrator resets it; their tokens keep working")
	}
	groups := map[string]bool{}
	for _, eu := range r.h.Users {
		for _, g := range eu.Groups {
			groups[g] = true
		}
	}
	for _, g := range r.h.Groups {
		if !groups[g] {
			r.report.warn("group " + g + " has no member in the export; it reappears when a user joins it")
		}
	}
	return nil
}

func (r *restore) tokens(ctx context.Context) error {
	for _, et := range r.h.Tokens {
		if et.RevokedAt != nil {
			r.report.skipped("tokens")
			continue
		}
		hash, err := hex.DecodeString(et.HashHex)
		if err != nil || len(hash) == 0 {
			r.report.warn("token " + et.Name + " has an unreadable hash; left out")
			continue
		}
		if _, err := r.s.store.FindTokenByHash(ctx, hash); err == nil {
			r.report.skipped("tokens")
			continue
		} else if !apperr.Is(err, apperr.NotFound) {
			return err
		}
		t := model.Token{
			Name: et.Name, Hash: hash, DisplayPrefix: et.DisplayPrefix, OwnerGroup: et.OwnerGroup, Repositories: et.Repositories,
			ExpiresAt: et.ExpiresAt, CreatedBy: et.CreatedBy, CreatedAt: et.CreatedAt,
		}
		for _, sc := range et.Scopes {
			t.Scopes = append(t.Scopes, model.Action(sc))
		}
		if et.OwnerUser != "" {
			id, ok := r.users[et.OwnerUser]
			if !ok {
				r.report.warn("token " + et.Name + ": owner " + et.OwnerUser + " is not in the export; left out")
				continue
			}
			t.OwnerUserID = &id
		} else if et.OwnerGroup == "" {
			r.report.warn("token " + et.Name + " has no owner; left out")
			continue
		}
		if !r.dry {
			if _, err := r.s.store.CreateToken(ctx, t); err != nil {
				return err
			}
		}
		r.report.created("tokens")
	}
	return nil
}

func (r *restore) grants(ctx context.Context) error {
	existing, err := r.s.store.ListGrants(ctx)
	if err != nil {
		return err
	}
	key := func(g ExportGrant) string {
		return strings.Join([]string{g.SubjectType, g.Subject, g.Repository, g.RepositoryFormat, g.PathPrefix, g.Action}, "\x00")
	}
	have := map[string]bool{}
	for _, g := range existing {
		have[key(ExportGrant{SubjectType: g.SubjectType, Subject: g.Subject, Repository: g.Repository, RepositoryFormat: g.RepositoryFormat, PathPrefix: g.PathPrefix, Action: string(g.Action)})] = true
	}
	for _, g := range r.h.Grants {
		if have[key(g)] {
			r.report.skipped("grants")
			continue
		}
		have[key(g)] = true
		if g.Repository != "" {
			if _, ok := r.repos[g.Repository]; !ok {
				r.report.warn("grant for " + g.Subject + ": repository " + g.Repository + " does not exist; left out")
				continue
			}
		}
		if !r.dry {
			_, err := r.s.store.CreateGrant(ctx, model.Grant{
				SubjectType: g.SubjectType, Subject: g.Subject, Repository: g.Repository, RepositoryFormat: g.RepositoryFormat,
				PathPrefix: g.PathPrefix, Action: model.Action(g.Action), CreatedAt: r.s.clock.Now(),
			})
			if err != nil {
				return err
			}
		}
		r.report.created("grants")
	}
	return nil
}

func (r *restore) webhooks(ctx context.Context) error {
	existing, err := r.s.store.ListWebhooks(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, w := range existing {
		have[w.Name] = true
	}
	restored := 0
	for _, ew := range r.h.Webhooks {
		if have[ew.Name] {
			r.report.skipped("webhooks")
			continue
		}
		have[ew.Name] = true
		if !r.dry {
			secret := make([]byte, restoreSecretBytes)
			if _, err := rand.Read(secret); err != nil {
				return apperr.Wrap(apperr.Internal, "generate webhook secret", err)
			}
			w := model.Webhook{
				Name: ew.Name, URL: ew.URL, Secret: hex.EncodeToString(secret), Repository: ew.Repository, PackagePattern: ew.PackagePattern,
				CreatedBy: restoreActor, CreatedAt: r.s.clock.Now(),
			}
			for _, e := range ew.Events {
				w.Events = append(w.Events, model.EventType(e))
			}
			if _, err := r.s.store.CreateWebhook(ctx, w); err != nil {
				return err
			}
		}
		restored++
		r.report.created("webhooks")
	}
	if restored > 0 {
		r.report.warn("restored webhooks are disabled with a new random secret; set the receiver's secret and enable them")
	}
	return nil
}

func (r *restore) policies(ctx context.Context) error {
	existing, err := r.s.store.ListCleanupPolicies(ctx, 0)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, p := range existing {
		have[p.Repository+"\x00"+p.Name] = true
	}
	restored := 0
	for _, ep := range r.h.CleanupPolicies {
		key := ep.Repository + "\x00" + ep.Name
		if have[key] {
			r.report.skipped("cleanup_policies")
			continue
		}
		have[key] = true
		repo, ok := r.repos[ep.Repository]
		if !ok {
			r.report.warn("cleanup policy " + ep.Name + ": repository " + ep.Repository + " does not exist; left out")
			continue
		}
		if !r.dry {
			_, err := r.s.store.CreateCleanupPolicy(ctx, model.CleanupPolicy{
				RepositoryID: repo.ID, Name: ep.Name, Rules: ep.Rules, CreatedBy: restoreActor, CreatedAt: r.s.clock.Now(),
			})
			if err != nil {
				return err
			}
		}
		restored++
		r.report.created("cleanup_policies")
	}
	if restored > 0 {
		r.report.warn("restored cleanup policies are disabled: download history starts empty after reindex, preview each policy before enabling it")
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}
