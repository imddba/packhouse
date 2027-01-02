//go:build integration

package sqlstore_test

import (
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestCleanupPreviewRuns(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	repo := hostedRepo(t, st, "releases")
	p, err := st.CreateCleanupPolicy(ctx, model.CleanupPolicy{RepositoryID: repo.ID, Name: "keep", Rules: model.CleanupRules{KeepLatest: 2}, CreatedBy: "admin", CreatedAt: clk.Now()})
	testkit.NoErr(t, err, "create policy")

	if _, err := st.GetCleanupPreview(ctx, p.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("no preview yet: %v", err)
	}
	if _, err := st.NextCleanupPreview(ctx); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("nothing waiting: %v", err)
	}
	first, err := st.RequestCleanupPreview(ctx, p.ID, "alice", clk.Now())
	testkit.NoErr(t, err, "request")
	if first.Generation != 1 || first.Status != model.PreviewQueued || first.RequestedBy != "alice" || !first.Pending() || len(first.Items) != 0 {
		t.Fatalf("first = %+v", first)
	}
	next, err := st.NextCleanupPreview(ctx)
	testkit.NoErr(t, err, "next")
	if next.PolicyID != p.ID || next.Generation != 1 {
		t.Fatalf("next = %+v", next)
	}

	clk.Advance(time.Second)
	second, err := st.RequestCleanupPreview(ctx, p.ID, "bob", clk.Now())
	testkit.NoErr(t, err, "request again")
	if second.Generation != 2 || second.RequestedBy != "bob" {
		t.Fatalf("second = %+v", second)
	}
	if ok, err := st.StartCleanupPreview(ctx, p.ID, 1, "h", clk.Now()); err != nil || ok {
		t.Fatalf("an outdated generation must not start: %v %v", ok, err)
	}
	if ok, err := st.StartCleanupPreview(ctx, p.ID, 2, "hash", clk.Now()); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	testkit.NoErr(t, st.UpdateCleanupPreviewProgress(ctx, p.ID, 2, 3, 30, clk.Now()), "progress")
	running, err := st.GetCleanupPreview(ctx, p.ID)
	testkit.NoErr(t, err, "get running")
	if running.Status != model.PreviewRunning || running.Total != 3 || running.Bytes != 30 || running.StartedAt == nil || running.RulesHash != "hash" {
		t.Fatalf("running = %+v", running)
	}
	if next, err := st.NextCleanupPreview(ctx); err != nil || next.Status != model.PreviewRunning {
		t.Fatalf("an interrupted run is picked up again: %+v %v", next, err)
	}

	last := clk.Now().Add(-time.Hour)
	result := model.CleanupPreviewRun{
		PolicyID: p.ID, Generation: 2, Status: model.PreviewSucceeded, Total: 4, Bytes: 40, Truncated: true,
		Items: []model.CleanupCandidate{{Package: "org:lib", Version: "1.0", Files: 2, Size: 20, Since: clk.Now(), LastDownloaded: &last}},
	}
	if ok, err := st.FinishCleanupPreview(ctx, model.CleanupPreviewRun{PolicyID: p.ID, Generation: 1, Status: model.PreviewSucceeded}, clk.Now()); err != nil || ok {
		t.Fatalf("an outdated generation must not finish: %v %v", ok, err)
	}
	if ok, err := st.FinishCleanupPreview(ctx, result, clk.Now()); err != nil || !ok {
		t.Fatalf("finish: %v %v", ok, err)
	}
	done, err := st.GetCleanupPreview(ctx, p.ID)
	testkit.NoErr(t, err, "get done")
	if done.Status != model.PreviewSucceeded || done.Pending() || done.Total != 4 || !done.Truncated || done.FinishedAt == nil || len(done.Items) != 1 ||
		done.Items[0].Version != "1.0" || done.Items[0].LastDownloaded == nil || !done.Items[0].LastDownloaded.Equal(last) {
		t.Fatalf("done = %+v", done)
	}
	if _, err := st.NextCleanupPreview(ctx); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("finished runs are not picked up: %v", err)
	}

	_, err = st.RequestCleanupPreview(ctx, p.ID, "carol", clk.Now())
	testkit.NoErr(t, err, "request third")
	_, err = st.StartCleanupPreview(ctx, p.ID, 3, "hash", clk.Now())
	testkit.NoErr(t, err, "start third")
	if ok, err := st.FinishCleanupPreview(ctx, model.CleanupPreviewRun{PolicyID: p.ID, Generation: 3, Status: model.PreviewFailed, Error: strings.Repeat("x", 1200)}, clk.Now()); err != nil || !ok {
		t.Fatalf("finish failed: %v %v", ok, err)
	}
	failed, err := st.GetCleanupPreview(ctx, p.ID)
	testkit.NoErr(t, err, "get failed")
	if failed.Status != model.PreviewFailed || len(failed.Error) != 1000 || len(failed.Items) != 0 {
		t.Fatalf("failed = %+v", failed)
	}

	p, err = st.GetCleanupPolicy(ctx, p.ID)
	testkit.NoErr(t, err, "get policy")
	if ok, err := st.MarkCleanupPreviewedIf(ctx, p.ID, p.UpdatedAt.Add(time.Second), clk.Now()); err != nil || ok {
		t.Fatalf("a changed policy is not marked: %v %v", ok, err)
	}
	if ok, err := st.MarkCleanupPreviewedIf(ctx, p.ID, p.UpdatedAt, clk.Now()); err != nil || !ok {
		t.Fatalf("mark: %v %v", ok, err)
	}
	testkit.NoErr(t, st.DeleteCleanupPolicy(ctx, p.ID), "delete policy")
	if _, err := st.GetCleanupPreview(ctx, p.ID); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("the preview goes with its policy: %v", err)
	}
}
