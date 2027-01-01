package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	ScrubMismatch = "mismatch"
	ScrubMissing  = "missing"
)

type ScrubFinding struct {
	Repository string `json:"repository"`
	Path       string `json:"path"`
	Problem    string `json:"problem"`
	Expected   string `json:"expected_sha256"`
	Actual     string `json:"actual_sha256,omitempty"`
}

type ScrubReport struct {
	GeneratedAt time.Time         `json:"generated_at"`
	From        model.AssetCursor `json:"from"`
	To          model.AssetCursor `json:"to"`
	Checked     int64             `json:"checked"`
	Findings    []ScrubFinding    `json:"findings"`
}

func (s *Service) Scrub(ctx context.Context, run *Run) error {
	var cursor model.AssetCursor
	if run.State() != "" {
		_ = json.Unmarshal([]byte(run.State()), &cursor)
	}
	now := s.clock.Now()
	report := ScrubReport{GeneratedAt: now.UTC(), From: cursor, Findings: []ScrubFinding{}}
	repos := newRepoCache(s.store)
	start, wrapped, done := cursor, false, false
	for !done && report.Checked < int64(s.cfg.ScrubSampleSize) {
		if err := run.Checkpoint(ctx); err != nil {
			return err
		}
		batch, err := s.store.ListAssetsForScrub(ctx, cursor, min(run.BatchSize(), s.cfg.ScrubSampleSize-int(report.Checked)))
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			if wrapped || start == (model.AssetCursor{}) {
				break
			}
			wrapped, cursor = true, model.AssetCursor{}
			continue
		}
		for _, a := range batch {
			at := model.AssetCursor{RepositoryID: a.RepositoryID, ID: a.ID}
			if wrapped && !cursorBefore(at, start) {
				done = true
				break
			}
			if err := s.scrubAsset(ctx, run, repos, a, &report); err != nil {
				return err
			}
			cursor = at
		}
		raw, _ := json.Marshal(cursor)
		run.SetState(string(raw))
	}
	report.To = cursor
	key, err := s.writeReport(ctx, ScrubReportPrefix+"scrub-", now, report)
	if err != nil {
		return err
	}
	run.Report(s.cfg.MetadataBucket + "/" + key)
	return nil
}

func cursorBefore(a, b model.AssetCursor) bool {
	return a.RepositoryID < b.RepositoryID || (a.RepositoryID == b.RepositoryID && a.ID < b.ID)
}

func (s *Service) scrubAsset(ctx context.Context, run *Run, repos *repoCache, a model.Asset, report *ScrubReport) error {
	repo, err := repos.get(ctx, a.RepositoryID)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	report.Checked++
	run.Count("checked", 1)
	finding := ScrubFinding{Repository: repo.Name, Path: a.Path, Expected: a.Checksums.SHA256}
	body, _, err := s.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(a.Path), nil)
	switch {
	case apperr.Is(err, apperr.NotFound):
		finding.Problem = ScrubMissing
	case err != nil:
		return err
	default:
		h := sha256.New()
		_, cerr := io.Copy(h, body)
		_ = body.Close()
		if cerr != nil {
			if ctx.Err() != nil {
				return ErrStopped
			}
			return apperr.Wrap(apperr.Unavailable, "read "+a.Path, cerr)
		}
		finding.Actual = hex.EncodeToString(h.Sum(nil))
		if strings.EqualFold(finding.Actual, a.Checksums.SHA256) {
			return nil
		}
		finding.Problem = ScrubMismatch
	}
	run.Count(finding.Problem, 1)
	report.Findings = append(report.Findings, finding)
	s.log.ErrorContext(ctx, "stored file does not match its index", obs.FieldJob, JobScrub, obs.FieldRepo, repo.Name, obs.FieldPath, a.Path,
		obs.FieldReason, finding.Problem, obs.FieldExpected, finding.Expected, obs.FieldActual, finding.Actual)
	return nil
}
