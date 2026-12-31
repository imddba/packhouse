//go:build integration

package sqlstore_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func migrationJob(name string, at time.Time) model.MigrationJob {
	return model.MigrationJob{
		Name: name, Mode: model.MigrationImport, NexusURL: "https://nexus.example", Username: "reader", Password: "secret",
		Options:   model.MigrationOptions{Conflict: model.ConflictSkip, FilesPerSecond: 5},
		Repos:     []model.MigrationRepo{{Source: "releases", SourceType: "hosted", SourceFormat: "maven2", Format: "maven", Target: "releases", Action: model.ActionImportFiles}},
		CreatedBy: "admin", CreatedAt: at,
	}
}

func TestMigrationJobCreateListAndTransitions(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	var ids []int64
	for i := range 3 {
		j, err := st.CreateMigrationJob(ctx, migrationJob(fmt.Sprintf("job-%d", i), clk.Now()))
		testkit.NoErr(t, err, "create")
		ids = append(ids, j.ID)
	}
	j, err := st.GetMigrationJob(ctx, ids[0])
	testkit.NoErr(t, err, "get")
	if j.Status != model.JobQueued || j.Password != "secret" || len(j.Repos) != 1 || j.Repos[0].Action != model.ActionImportFiles ||
		j.Options.FilesPerSecond != 5 || j.LeaseUntil != nil || j.StartedAt != nil || !j.CreatedAt.Equal(testkit.Epoch) {
		t.Fatalf("job = %+v", j)
	}
	_, err = st.GetMigrationJob(ctx, 999999)
	wantCode(t, err, apperr.NotFound)
	empty, err := st.CreateMigrationJob(ctx, model.MigrationJob{Name: "empty", Mode: model.MigrationAssess, CreatedBy: "admin", CreatedAt: clk.Now()})
	testkit.NoErr(t, err, "create without repositories")
	if empty.Repos == nil || len(empty.Repos) != 0 {
		t.Fatalf("empty = %+v", empty)
	}

	first, err := st.ListMigrationJobs(ctx, "", 2)
	testkit.NoErr(t, err, "list")
	if len(first.Items) != 2 || first.Items[0].ID != empty.ID || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	second, err := st.ListMigrationJobs(ctx, first.NextCursor, 2)
	testkit.NoErr(t, err, "list next")
	if len(second.Items) != 2 || second.Items[1].ID != ids[0] || second.NextCursor != "" {
		t.Fatalf("second page = %+v", second)
	}
	_, err = st.ListMigrationJobs(ctx, "not-a-cursor", 2)
	wantCode(t, err, apperr.Invalid)

	clk.Advance(time.Minute)
	cancelled, err := st.TransitionMigrationJob(ctx, ids[1], []model.MigrationJobStatus{model.JobQueued, model.JobRunning}, model.JobCancelled, clk.Now())
	testkit.NoErr(t, err, "cancel")
	if cancelled.Status != model.JobCancelled || cancelled.FinishedAt == nil || !cancelled.FinishedAt.Equal(clk.Now()) {
		t.Fatalf("cancelled = %+v", cancelled)
	}
	again, err := st.TransitionMigrationJob(ctx, ids[1], []model.MigrationJobStatus{model.JobQueued, model.JobRunning}, model.JobCancelled, clk.Now())
	wantCode(t, err, apperr.Conflict)
	if again.Status != model.JobCancelled || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("again = %+v %v", again, err)
	}
	resumed, err := st.TransitionMigrationJob(ctx, ids[1], []model.MigrationJobStatus{model.JobCancelled, model.JobFailed}, model.JobQueued, clk.Now())
	testkit.NoErr(t, err, "resume")
	if resumed.Status != model.JobQueued || resumed.FinishedAt != nil {
		t.Fatalf("resumed = %+v", resumed)
	}
	_, err = st.TransitionMigrationJob(ctx, 999999, []model.MigrationJobStatus{model.JobQueued}, model.JobCancelled, clk.Now())
	wantCode(t, err, apperr.NotFound)
}

func TestMigrationLeaseClaimRenewSaveAndFinish(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()
	created, err := st.CreateMigrationJob(ctx, migrationJob("leased", clk.Now()))
	testkit.NoErr(t, err, "create")
	now := clk.Now()
	until := now.Add(2 * time.Minute)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var winners []string
	for i := range 4 {
		wg.Add(1)
		go func(owner string) {
			defer wg.Done()
			_, ok, err := st.ClaimMigrationJob(ctx, owner, now, until)
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				mu.Lock()
				winners = append(winners, owner)
				mu.Unlock()
			}
		}(fmt.Sprintf("node-%d", i))
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("winners = %v", winners)
	}
	owner := winners[0]
	j, err := st.GetMigrationJob(ctx, created.ID)
	testkit.NoErr(t, err, "get")
	if j.Status != model.JobRunning || j.LeaseOwner != owner || j.LeaseUntil == nil || !j.LeaseUntil.Equal(until) || j.StartedAt == nil {
		t.Fatalf("claimed = %+v", j)
	}
	if _, ok, err := st.ClaimMigrationJob(ctx, "late", now.Add(time.Minute), now.Add(3*time.Minute)); ok || err != nil {
		t.Fatalf("claimed a leased job: %v %v", ok, err)
	}

	testkit.NoErr(t, st.RenewMigrationLease(ctx, j.ID, owner, now.Add(time.Minute), now.Add(3*time.Minute)), "renew")
	wantCode(t, st.RenewMigrationLease(ctx, j.ID, "intruder", now, until), apperr.Conflict)

	items := make([]model.MigrationItem, 0, 450)
	for i := range 450 {
		items = append(items, model.MigrationItem{
			Repository: "releases", Target: "releases", Path: fmt.Sprintf("com/acme/lib/%d/lib.jar", i), Status: model.ItemImported,
			Size: int64(i), SHA1: "s1", SHA256: "s256", Checksum: model.ChecksumMatch, CreatedAt: now,
		})
	}
	items = append(items, items[0])
	items[0].Reason = strings.Repeat("x", 2000)
	repos := j.Repos
	repos[0].Counters.Imported = 450
	progress := model.MigrationProgress{JobID: j.ID, Owner: owner, Repos: repos, Index: 0, Token: "token-2", Items: items, At: now, LeaseUntil: until}
	testkit.NoErr(t, st.SaveMigrationProgress(ctx, progress), "save")
	progress.Items = []model.MigrationItem{items[1], {Repository: "releases", Target: "releases", Path: "new.jar", Status: model.ItemFailed, Reason: "checksum mismatch", Checksum: model.ChecksumMismatch, CreatedAt: now}}
	progress.Token = "token-3"
	testkit.NoErr(t, st.SaveMigrationProgress(ctx, progress), "save duplicates")
	progress.Owner = "intruder"
	wantCode(t, st.SaveMigrationProgress(ctx, progress), apperr.Conflict)

	saved, err := st.GetMigrationJob(ctx, j.ID)
	testkit.NoErr(t, err, "get saved")
	if saved.Token != "token-3" || saved.Repos[0].Counters.Imported != 450 {
		t.Fatalf("saved = %+v", saved)
	}
	var all []model.MigrationItem
	cursor := ""
	for {
		page, err := st.ListMigrationItems(ctx, j.ID, "", cursor, 200)
		testkit.NoErr(t, err, "items")
		all = append(all, page.Items...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(all) != 451 || all[0].Path != items[0].Path || len(all[0].Reason) != 1024 {
		t.Fatalf("items = %d %q", len(all), all[0].Path)
	}
	failed, err := st.ListMigrationItems(ctx, j.ID, model.ItemFailed, "", 10)
	testkit.NoErr(t, err, "failed items")
	if len(failed.Items) != 1 || failed.Items[0].Checksum != model.ChecksumMismatch || failed.NextCursor != "" {
		t.Fatalf("failed = %+v", failed)
	}
	_, err = st.ListMigrationItems(ctx, j.ID, "", "bad", 10)
	wantCode(t, err, apperr.Invalid)

	clk.Advance(5 * time.Minute)
	stolen, ok, err := st.ClaimMigrationJob(ctx, "node-b", clk.Now(), clk.Now().Add(2*time.Minute))
	if err != nil || !ok || stolen.LeaseOwner != "node-b" || stolen.Token != "token-3" || !stolen.StartedAt.Equal(*j.StartedAt) {
		t.Fatalf("reclaim after expiry = %+v %v %v", stolen, ok, err)
	}
	wantCode(t, st.FinishMigrationJob(ctx, j.ID, owner, model.JobSucceeded, "", clk.Now()), apperr.Conflict)
	testkit.NoErr(t, st.ReleaseMigrationLease(ctx, j.ID, owner, clk.Now()), "release by a stale owner is a no-op")
	still, err := st.GetMigrationJob(ctx, j.ID)
	testkit.NoErr(t, err, "get")
	if still.LeaseOwner != "node-b" {
		t.Fatalf("stale release dropped the lease: %+v", still)
	}
	testkit.NoErr(t, st.FinishMigrationJob(ctx, j.ID, "node-b", model.JobFailed, strings.Repeat("e", 3000), clk.Now()), "finish")
	done, err := st.GetMigrationJob(ctx, j.ID)
	testkit.NoErr(t, err, "get finished")
	if done.Status != model.JobFailed || done.LeaseOwner != "" || done.LeaseUntil != nil || done.FinishedAt == nil || len(done.Error) != 1024 {
		t.Fatalf("finished = %+v", done)
	}
	if _, ok, err := st.ClaimMigrationJob(ctx, "node-c", clk.Now(), clk.Now().Add(time.Minute)); ok || err != nil {
		t.Fatalf("claimed a finished job: %v %v", ok, err)
	}

	other, err := st.CreateMigrationJob(ctx, migrationJob("released", clk.Now()))
	testkit.NoErr(t, err, "create")
	_, ok, err = st.ClaimMigrationJob(ctx, "node-c", clk.Now(), clk.Now().Add(time.Hour))
	if !ok || err != nil {
		t.Fatalf("claim: %v %v", ok, err)
	}
	testkit.NoErr(t, st.ReleaseMigrationLease(ctx, other.ID, "node-c", clk.Now()), "release")
	again, ok, err := st.ClaimMigrationJob(ctx, "node-d", clk.Now(), clk.Now().Add(time.Hour))
	if !ok || err != nil || again.ID != other.ID || again.Status != model.JobRunning {
		t.Fatalf("claim after release = %+v %v %v", again, ok, err)
	}
}
