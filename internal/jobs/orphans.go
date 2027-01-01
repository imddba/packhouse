package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	OrphanReportPrefix = "reports/orphans/"
	ScrubReportPrefix  = "reports/scrub/"
	reportTimeLayout   = "20060102T150405Z"
	maxReportBytes     = 64 << 20

	ReasonUnknownRepository = "unknown_repository"
	ReasonNotIndexed        = "not_indexed"
)

type OrphanObject struct {
	Bucket       string    `json:"bucket"`
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified"`
	Reason       string    `json:"reason"`
}

type OrphanReport struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Buckets     []string       `json:"buckets"`
	Scanned     int64          `json:"scanned"`
	Orphans     int64          `json:"orphans"`
	OrphanBytes int64          `json:"orphan_bytes"`
	Truncated   bool           `json:"truncated"`
	Items       []OrphanObject `json:"items"`
	Key         string         `json:"-"`
}

type bucketRepos map[string]model.Repository

func (s *Service) bucketsToScan(ctx context.Context) (map[string]bucketRepos, error) {
	repos, err := s.store.ListRepositories(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bucketRepos{}
	for _, r := range repos {
		if r.Type == model.TypeGroup || r.Bucket == "" || r.Bucket == s.cfg.MetadataBucket {
			continue
		}
		if out[r.Bucket] == nil {
			out[r.Bucket] = bucketRepos{}
		}
		out[r.Bucket][r.Name] = r
	}
	return out, nil
}

type orphanScanState struct {
	Bucket string       `json:"bucket"`
	After  string       `json:"after"`
	Report OrphanReport `json:"report"`
}

const orphanResumeWindow = 48 * time.Hour

func (s *Service) orphanScanState(ctx context.Context, run *Run, now time.Time) orphanScanState {
	fresh := orphanScanState{Report: OrphanReport{GeneratedAt: now.UTC(), Items: []OrphanObject{}}}
	if run.State() == "" {
		return fresh
	}
	var st orphanScanState
	if err := json.Unmarshal([]byte(run.State()), &st); err != nil || st.Report.GeneratedAt.IsZero() || now.Sub(st.Report.GeneratedAt) > orphanResumeWindow {
		s.log.InfoContext(ctx, "orphan scan starts over", obs.FieldJob, JobOrphanScan)
		return fresh
	}
	if st.Report.Items == nil {
		st.Report.Items = []OrphanObject{}
	}
	run.Note("scanned", st.Report.Scanned)
	run.Note("orphans", st.Report.Orphans)
	s.log.InfoContext(ctx, "orphan scan resumes", obs.FieldJob, JobOrphanScan, obs.FieldBucket, st.Bucket, obs.FieldKey, st.After)
	return st
}

func (s *Service) OrphanScan(ctx context.Context, run *Run) error {
	buckets, err := s.bucketsToScan(ctx)
	if err != nil {
		return err
	}
	st := s.orphanScanState(ctx, run, s.clock.Now())
	settled := st.Report.GeneratedAt.Add(-s.cfg.OrphanMinAge)
	for _, b := range slices.Sorted(maps.Keys(buckets)) {
		if b < st.Bucket {
			continue
		}
		if b != st.Bucket {
			st.Bucket, st.After = b, ""
			st.Report.Buckets = append(st.Report.Buckets, b)
		}
		if err := s.scanBucket(ctx, run, buckets[b], settled, &st); err != nil {
			return err
		}
	}
	report := st.Report
	key, err := s.writeReport(ctx, OrphanReportPrefix+"orphans-", report.GeneratedAt, report)
	if err != nil {
		return err
	}
	run.SetState("")
	run.Report(s.cfg.MetadataBucket + "/" + key)
	run.Note("orphan_bytes", report.OrphanBytes)
	s.log.InfoContext(ctx, "orphan scan finished", obs.FieldJob, JobOrphanScan, obs.FieldCount, report.Orphans, obs.FieldBytes, report.OrphanBytes, obs.FieldKey, key)
	return nil
}

func (s *Service) scanBucket(ctx context.Context, run *Run, repos bucketRepos, settled time.Time, st *orphanScanState) error {
	bucket, report := st.Bucket, &st.Report
	for {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		page, err := s.blobs.List(ctx, bucket, "", st.After, run.BatchSize())
		if apperr.Is(err, apperr.NotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		groups := map[string][]model.ListedObject{}
		after := st.After
		for _, o := range page.Objects {
			after = o.Key
			report.Scanned++
			run.Count("scanned", 1)
			if o.LastModified.After(settled) {
				continue
			}
			name, _, _ := strings.Cut(o.Key, "/")
			if _, ok := repos[name]; !ok {
				s.addOrphan(run, report, bucket, o, ReasonUnknownRepository)
				continue
			}
			groups[name] = append(groups[name], o)
		}
		for _, name := range slices.Sorted(maps.Keys(groups)) {
			missing, err := s.unindexed(ctx, repos[name], groups[name])
			if err != nil {
				return err
			}
			for _, o := range missing {
				s.addOrphan(run, report, bucket, o, ReasonNotIndexed)
			}
		}
		st.After = after
		raw, _ := json.Marshal(st)
		run.SetState(string(raw))
		if !page.Truncated || len(page.Objects) == 0 {
			return nil
		}
	}
}

func (s *Service) unindexed(ctx context.Context, repo model.Repository, objs []model.ListedObject) ([]model.ListedObject, error) {
	prefix := repo.Name + "/"
	paths := make([]string, 0, len(objs))
	for _, o := range objs {
		paths = append(paths, strings.TrimPrefix(o.Key, prefix))
	}
	var found map[string]bool
	var err error
	if repo.Type == model.TypeProxy {
		found, err = s.store.ExistingProxyPaths(ctx, repo.ID, paths)
	} else {
		found, err = s.store.ExistingAssetPaths(ctx, repo.ID, paths)
	}
	if err != nil {
		return nil, err
	}
	var out []model.ListedObject
	for i, o := range objs {
		if !found[paths[i]] {
			out = append(out, o)
		}
	}
	return out, nil
}

func (s *Service) addOrphan(run *Run, report *OrphanReport, bucket string, o model.ListedObject, reason string) {
	report.Orphans++
	report.OrphanBytes += o.Size
	run.Count("orphans", 1)
	if len(report.Items) >= s.cfg.OrphanReportLimit {
		report.Truncated = true
		return
	}
	report.Items = append(report.Items, OrphanObject{Bucket: bucket, Key: o.Key, Size: o.Size, LastModified: o.LastModified, Reason: reason})
}

func (s *Service) writeReport(ctx context.Context, prefix string, at time.Time, v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	key := prefix + at.UTC().Format(reportTimeLayout) + ".json"
	if err := s.blobs.Put(ctx, s.cfg.MetadataBucket, key, bytes.NewReader(raw), "application/json"); err != nil {
		return "", err
	}
	return key, nil
}

func (s *Service) latestReport(ctx context.Context, prefix string) (string, error) {
	latest, after := "", ""
	for {
		page, err := s.blobs.List(ctx, s.cfg.MetadataBucket, prefix, after, 1000)
		if err != nil {
			return "", err
		}
		for _, o := range page.Objects {
			if strings.HasSuffix(o.Key, ".json") && o.Key > latest {
				latest = o.Key
			}
			after = o.Key
		}
		if !page.Truncated || len(page.Objects) == 0 {
			break
		}
	}
	if latest == "" {
		return "", apperr.New(apperr.NotFound, "no report found")
	}
	return latest, nil
}

func (s *Service) readReport(ctx context.Context, key string, v any) error {
	body, _, err := s.blobs.Get(ctx, s.cfg.MetadataBucket, key, nil)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, maxReportBytes))
	if err != nil {
		return apperr.Wrap(apperr.Unavailable, "read report "+key, err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return apperr.Wrap(apperr.Invalid, "report "+key+" is not valid JSON", err)
	}
	return nil
}

func (s *Service) LatestOrphanReport(ctx context.Context) (OrphanReport, error) {
	key, err := s.latestReport(ctx, OrphanReportPrefix)
	if err != nil {
		return OrphanReport{}, err
	}
	var r OrphanReport
	if err := s.readReport(ctx, key, &r); err != nil {
		return OrphanReport{}, err
	}
	r.Key = key
	return r, nil
}

type OrphanDeletion struct {
	Report  string
	Deleted int64
	Bytes   int64
	Kept    int64
}

func (s *Service) DeleteOrphans(ctx context.Context, actor string) (OrphanDeletion, error) {
	report, err := s.LatestOrphanReport(ctx)
	if err != nil {
		return OrphanDeletion{}, err
	}
	buckets, err := s.bucketsToScan(ctx)
	if err != nil {
		return OrphanDeletion{}, err
	}
	out := OrphanDeletion{Report: report.Key}
	for _, o := range report.Items {
		still, err := s.stillOrphan(ctx, buckets, o)
		if err != nil {
			return out, err
		}
		if !still {
			out.Kept++
			continue
		}
		if err := s.blobs.Delete(ctx, o.Bucket, o.Key); err != nil {
			return out, err
		}
		out.Deleted++
		out.Bytes += o.Size
	}
	s.log.InfoContext(ctx, "orphaned objects deleted", obs.FieldJob, JobOrphanScan, obs.FieldUser, actor, obs.FieldCount, out.Deleted, obs.FieldBytes, out.Bytes, obs.FieldKey, report.Key)
	if s.audit != nil {
		s.audit.Audit(ctx, model.AuditEntry{Actor: actor, Action: "orphans_delete", Result: "success", Details: map[string]any{
			"report": report.Key, "deleted": out.Deleted, "bytes": out.Bytes, "kept": out.Kept,
		}})
	}
	return out, nil
}

func (s *Service) stillOrphan(ctx context.Context, buckets map[string]bucketRepos, o OrphanObject) (bool, error) {
	name, rest, _ := strings.Cut(o.Key, "/")
	repo, ok := buckets[o.Bucket][name]
	if !ok {
		return true, nil
	}
	missing, err := s.unindexed(ctx, repo, []model.ListedObject{{Key: name + "/" + rest}})
	return len(missing) == 1, err
}
