package jobs

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	ExportSchemaVersion = 1
	ExportPrefix        = "metadata/"
	exportFilePrefix    = ExportPrefix + "packhouse-metadata-"
	exportSuffix        = ".json.gz"
	exportTimeLayout    = "20060102T150405Z"
	redactedValue       = ""
)

type ExportHeader struct {
	SchemaVersion   int                        `json:"schema_version"`
	ExportedAt      time.Time                  `json:"exported_at"`
	Version         string                     `json:"packhouse_version"`
	Redacted        []string                   `json:"redacted"`
	Settings        map[string]json.RawMessage `json:"settings"`
	Repositories    []ExportRepository         `json:"repositories"`
	Namespaces      []ExportNamespace          `json:"namespaces"`
	Groups          []string                   `json:"groups"`
	Users           []ExportUser               `json:"users"`
	Tokens          []ExportToken              `json:"tokens"`
	Grants          []ExportGrant              `json:"grants"`
	Webhooks        []ExportWebhook            `json:"webhooks"`
	CleanupPolicies []ExportPolicy             `json:"cleanup_policies"`
}

type ExportRepository struct {
	Name      string           `json:"name"`
	Format    model.Format     `json:"format"`
	Type      model.RepoType   `json:"type"`
	Bucket    string           `json:"bucket"`
	Migration string           `json:"migration_state"`
	Members   []string         `json:"members,omitempty"`
	Config    model.RepoConfig `json:"config"`
}

type ExportNamespace struct {
	Format      model.Format `json:"format"`
	Prefix      string       `json:"prefix"`
	OwnerGroup  string       `json:"owner_group"`
	Status      string       `json:"status"`
	RequestedBy string       `json:"requested_by"`
	ReviewedBy  string       `json:"reviewed_by"`
}

type ExportUser struct {
	Username    string   `json:"username"`
	Source      string   `json:"source"`
	DisplayName string   `json:"display_name,omitempty"`
	Email       string   `json:"email,omitempty"`
	Status      string   `json:"status"`
	Groups      []string `json:"groups,omitempty"`
}

type ExportToken struct {
	Name          string     `json:"name"`
	HashHex       string     `json:"hash"`
	DisplayPrefix string     `json:"display_prefix"`
	OwnerUser     string     `json:"owner_user,omitempty"`
	OwnerGroup    string     `json:"owner_group,omitempty"`
	Scopes        []string   `json:"scopes"`
	Repositories  []string   `json:"repositories,omitempty"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	CreatedBy     string     `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
}

type ExportGrant struct {
	SubjectType      string `json:"subject_type"`
	Subject          string `json:"subject"`
	Repository       string `json:"repository,omitempty"`
	RepositoryFormat string `json:"repository_format,omitempty"`
	PathPrefix       string `json:"path_prefix,omitempty"`
	Action           string `json:"action"`
}

type ExportWebhook struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	Events         []string `json:"events"`
	Repository     string   `json:"repository,omitempty"`
	PackagePattern string   `json:"package_pattern,omitempty"`
	Enabled        bool     `json:"enabled"`
}

type ExportPolicy struct {
	Repository string             `json:"repository"`
	Name       string             `json:"name"`
	Enabled    bool               `json:"enabled"`
	Rules      model.CleanupRules `json:"rules"`
}

type ExportPackage struct {
	Repository string          `json:"repository"`
	Name       string          `json:"name"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	Versions   []ExportVersion `json:"versions"`
}

type ExportVersion struct {
	Version     string              `json:"version"`
	Status      model.VersionStatus `json:"status"`
	Metadata    json.RawMessage     `json:"metadata,omitempty"`
	PublishedBy string              `json:"published_by"`
	PublishedAt time.Time           `json:"published_at"`
}

var redactions = []string{
	"user_account.password_hash",
	"repository.config.proxy.auth.password",
	"repository.config.proxy.auth.token",
	"repository.config.proxy.auth.value",
	"repository.config.nexus.password",
	"webhook.secret",
}

func redactConfig(c model.RepoConfig) model.RepoConfig {
	if c.Proxy != nil {
		p := *c.Proxy
		p.Auth.Password, p.Auth.Token, p.Auth.Value = redactedValue, redactedValue, redactedValue
		c.Proxy = &p
	}
	if c.Nexus != nil {
		n := *c.Nexus
		n.Password = redactedValue
		c.Nexus = &n
	}
	return c
}

func exportKey(t time.Time) string {
	return exportFilePrefix + t.UTC().Format(exportTimeLayout) + exportSuffix
}

func exportTime(key string) (time.Time, bool) {
	if !strings.HasPrefix(key, exportFilePrefix) || !strings.HasSuffix(key, exportSuffix) {
		return time.Time{}, false
	}
	t, err := time.Parse(exportTimeLayout, strings.TrimSuffix(strings.TrimPrefix(key, exportFilePrefix), exportSuffix))
	return t, err == nil
}

func (s *Service) ExportMetadata(ctx context.Context, run *Run) error {
	now := s.clock.Now()
	key := exportKey(now)
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- s.blobs.Put(ctx, s.cfg.MetadataBucket, key, pr, "application/gzip")
		_ = pr.Close()
	}()
	werr := s.writeExport(ctx, run, pw, now)
	_ = pw.CloseWithError(werr)
	perr := <-done
	if werr != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), s.cfg.MetadataBucket, key)
		return werr
	}
	if perr != nil {
		return perr
	}
	run.Report(s.cfg.MetadataBucket + "/" + key)
	s.log.InfoContext(ctx, "metadata exported", obs.FieldJob, JobMetadataExport, obs.FieldBucket, s.cfg.MetadataBucket, obs.FieldKey, key)
	return s.pruneExports(ctx, run, now)
}

func (s *Service) writeExport(ctx context.Context, run *Run, w io.Writer, now time.Time) error {
	gz := gzip.NewWriter(w)
	buf := bufio.NewWriterSize(gz, 64<<10)
	header, repos, err := s.exportHeader(ctx, now)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err := buf.Write(raw[:len(raw)-1]); err != nil {
		return err
	}
	if _, err := buf.WriteString(`,"packages":[`); err != nil {
		return err
	}
	first := true
	enc := json.NewEncoder(buf)
	for _, repo := range repos {
		if repo.Type != model.TypeHosted {
			continue
		}
		var after int64
		for {
			if err := run.Checkpoint(ctx); err != nil {
				return err
			}
			pkgs, err := s.store.ExportPackages(ctx, repo.ID, after, run.BatchSize())
			if err != nil {
				return err
			}
			if len(pkgs) == 0 {
				break
			}
			after = pkgs[len(pkgs)-1].ID
			for _, p := range pkgs {
				if !first {
					if err := buf.WriteByte(','); err != nil {
						return err
					}
				}
				first = false
				if err := enc.Encode(toExportPackage(repo.Name, p)); err != nil {
					return err
				}
				run.Count("packages", 1)
			}
		}
	}
	if _, err := buf.WriteString("]}\n"); err != nil {
		return err
	}
	if err := buf.Flush(); err != nil {
		return err
	}
	return gz.Close()
}

func toExportPackage(repo string, p model.ExportPackage) ExportPackage {
	out := ExportPackage{Repository: repo, Name: p.Name, Versions: make([]ExportVersion, 0, len(p.Versions))}
	if len(p.Metadata) > 0 && string(p.Metadata) != "{}" {
		out.Metadata = p.Metadata
	}
	for _, v := range p.Versions {
		ev := ExportVersion{Version: v.Version, Status: v.Status, PublishedBy: v.PublishedBy, PublishedAt: v.PublishedAt.UTC()}
		if len(v.Metadata) > 0 && string(v.Metadata) != "{}" {
			ev.Metadata = v.Metadata
		}
		out.Versions = append(out.Versions, ev)
	}
	return out
}

func (s *Service) exportHeader(ctx context.Context, now time.Time) (ExportHeader, []model.Repository, error) {
	h := ExportHeader{SchemaVersion: ExportSchemaVersion, ExportedAt: now.UTC(), Version: s.cfg.Version, Redacted: redactions}
	var err error
	if h.Settings, err = s.store.ListSettings(ctx); err != nil {
		return h, nil, err
	}
	repos, err := s.store.ListRepositories(ctx)
	if err != nil {
		return h, nil, err
	}
	for _, r := range repos {
		er := ExportRepository{Name: r.Name, Format: r.Format, Type: r.Type, Bucket: r.Bucket, Migration: string(r.MigrationState()), Config: redactConfig(r.Config)}
		for _, m := range r.Members {
			er.Members = append(er.Members, m.Name)
		}
		h.Repositories = append(h.Repositories, er)
	}
	namespaces, err := s.store.ListNamespaces(ctx, model.NamespaceFilter{})
	if err != nil {
		return h, nil, err
	}
	for _, n := range namespaces {
		h.Namespaces = append(h.Namespaces, ExportNamespace{
			Format: n.Format, Prefix: n.Prefix, OwnerGroup: n.OwnerGroup, Status: string(n.Status), RequestedBy: n.RequestedBy, ReviewedBy: n.ReviewedBy,
		})
	}
	if h.Groups, err = s.store.ListGroupNames(ctx); err != nil {
		return h, nil, err
	}
	names, err := s.exportUsers(ctx, &h)
	if err != nil {
		return h, nil, err
	}
	if err := s.exportTokens(ctx, &h, names); err != nil {
		return h, nil, err
	}
	grants, err := s.store.ListGrants(ctx)
	if err != nil {
		return h, nil, err
	}
	for _, g := range grants {
		h.Grants = append(h.Grants, ExportGrant{
			SubjectType: g.SubjectType, Subject: g.Subject, Repository: g.Repository, RepositoryFormat: g.RepositoryFormat, PathPrefix: g.PathPrefix, Action: string(g.Action),
		})
	}
	hooks, err := s.store.ListWebhooks(ctx)
	if err != nil {
		return h, nil, err
	}
	for _, w := range hooks {
		ew := ExportWebhook{Name: w.Name, URL: w.URL, Repository: w.Repository, PackagePattern: w.PackagePattern, Enabled: w.Enabled}
		for _, e := range w.Events {
			ew.Events = append(ew.Events, string(e))
		}
		h.Webhooks = append(h.Webhooks, ew)
	}
	policies, err := s.store.ListCleanupPolicies(ctx, 0)
	if err != nil {
		return h, nil, err
	}
	for _, p := range policies {
		h.CleanupPolicies = append(h.CleanupPolicies, ExportPolicy{Repository: p.Repository, Name: p.Name, Enabled: p.Enabled, Rules: p.Rules})
	}
	return h, repos, nil
}

func (s *Service) exportUsers(ctx context.Context, h *ExportHeader) (map[int64]string, error) {
	names := map[int64]string{}
	cursor := ""
	for {
		page, err := s.store.ListUsers(ctx, "", cursor, 200)
		if err != nil {
			return nil, err
		}
		for _, u := range page.Items {
			names[u.ID] = u.Username
			h.Users = append(h.Users, ExportUser{Username: u.Username, Source: u.Source, DisplayName: u.DisplayName, Email: u.Email, Status: u.Status, Groups: u.Groups})
		}
		if page.NextCursor == "" {
			return names, nil
		}
		cursor = page.NextCursor
	}
}

func (s *Service) exportTokens(ctx context.Context, h *ExportHeader, users map[int64]string) error {
	var after int64
	for {
		tokens, err := s.store.ListTokensAfter(ctx, after, 500)
		if err != nil {
			return err
		}
		if len(tokens) == 0 {
			return nil
		}
		for _, t := range tokens {
			after = t.ID
			et := ExportToken{
				Name: t.Name, HashHex: hex.EncodeToString(t.Hash), DisplayPrefix: t.DisplayPrefix, OwnerGroup: t.OwnerGroup, Repositories: t.Repositories,
				ExpiresAt: t.ExpiresAt.UTC(), RevokedAt: t.RevokedAt, CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt.UTC(),
			}
			if t.OwnerUserID != nil {
				et.OwnerUser = users[*t.OwnerUserID]
			}
			for _, sc := range t.Scopes {
				et.Scopes = append(et.Scopes, string(sc))
			}
			h.Tokens = append(h.Tokens, et)
		}
	}
}

func (s *Service) listExports(ctx context.Context) ([]string, error) {
	var keys []string
	after := ""
	for {
		page, err := s.blobs.List(ctx, s.cfg.MetadataBucket, ExportPrefix, after, 1000)
		if err != nil {
			return nil, err
		}
		for _, o := range page.Objects {
			if _, ok := exportTime(o.Key); ok {
				keys = append(keys, o.Key)
			}
			after = o.Key
		}
		if !page.Truncated || len(page.Objects) == 0 {
			slices.Sort(keys)
			return keys, nil
		}
	}
}

func (s *Service) pruneExports(ctx context.Context, run *Run, now time.Time) error {
	keys, err := s.listExports(ctx)
	if err != nil {
		return err
	}
	cutoff := now.Add(-s.cfg.ExportRetention)
	for i, k := range keys {
		t, _ := exportTime(k)
		if i == len(keys)-1 || !t.Before(cutoff) {
			continue
		}
		if err := s.blobs.Delete(ctx, s.cfg.MetadataBucket, k); err != nil {
			return err
		}
		run.Count("exports_deleted", 1)
	}
	return nil
}

func (s *Service) LatestExport(ctx context.Context) (string, error) {
	keys, err := s.listExports(ctx)
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		return "", apperr.New(apperr.NotFound, "no metadata export found in bucket "+s.cfg.MetadataBucket)
	}
	return keys[len(keys)-1], nil
}

type ExportReader struct {
	Header ExportHeader
	body   io.ReadCloser
	gz     *gzip.Reader
	dec    *json.Decoder
}

func (s *Service) OpenExport(ctx context.Context, key string) (*ExportReader, error) {
	body, _, err := s.blobs.Get(ctx, s.cfg.MetadataBucket, key, nil)
	if err != nil {
		return nil, err
	}
	return ReadExport(body, key)
}

func ReadExport(body io.ReadCloser, key string) (*ExportReader, error) {
	gz, err := gzip.NewReader(body)
	if err != nil {
		_ = body.Close()
		return nil, apperr.Wrap(apperr.Invalid, "metadata export "+key+" is not gzip", err)
	}
	r := &ExportReader{body: body, gz: gz, dec: json.NewDecoder(gz)}
	if err := r.readHeader(); err != nil {
		_ = r.Close()
		return nil, apperr.Wrap(apperr.Invalid, "read metadata export "+key, err)
	}
	if r.Header.SchemaVersion != ExportSchemaVersion {
		_ = r.Close()
		return nil, apperr.New(apperr.Invalid, "metadata export "+key+" has an unsupported schema version")
	}
	return r, nil
}

func (r *ExportReader) readHeader() error {
	if tok, err := r.dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("export is not a JSON object")
	}
	fields := map[string]json.RawMessage{}
	for r.dec.More() {
		tok, err := r.dec.Token()
		if err != nil {
			return err
		}
		name, _ := tok.(string)
		if name == "packages" {
			if tok, err := r.dec.Token(); err != nil || tok != json.Delim('[') {
				return errors.New("packages is not an array")
			}
			break
		}
		var raw json.RawMessage
		if err := r.dec.Decode(&raw); err != nil {
			return err
		}
		fields[name] = raw
	}
	joined, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(joined, &r.Header)
}

func (r *ExportReader) Next() (ExportPackage, bool, error) {
	if !r.dec.More() {
		return ExportPackage{}, false, nil
	}
	var p ExportPackage
	if err := r.dec.Decode(&p); err != nil {
		return ExportPackage{}, false, err
	}
	return p, true, nil
}

func (r *ExportReader) Close() error {
	_ = r.gz.Close()
	return r.body.Close()
}
