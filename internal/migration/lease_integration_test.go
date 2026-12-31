//go:build integration

package migration_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/packhouse/internal/adapter/maven"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/migration"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

const lease = 2 * time.Minute

type crashingStore struct {
	migration.Store
	saves   atomic.Int32
	allowed int32
}

func (s *crashingStore) down() error {
	return apperr.New(apperr.Unavailable, "database connection lost")
}

func (s *crashingStore) SaveMigrationProgress(ctx context.Context, p model.MigrationProgress) error {
	if s.saves.Add(1) > s.allowed {
		return s.down()
	}
	return s.Store.SaveMigrationProgress(ctx, p)
}

func (s *crashingStore) FinishMigrationJob(context.Context, int64, string, model.MigrationJobStatus, string, time.Time) error {
	return s.down()
}

func (s *crashingStore) ReleaseMigrationLease(context.Context, int64, string, time.Time) error {
	return s.down()
}

func (s *crashingStore) RenewMigrationLease(context.Context, int64, string, time.Time, time.Time) error {
	return s.down()
}

func (e *env) worker(node string, store migration.Store, transport http.RoundTripper) *migration.Service {
	a := e.App
	if store == nil {
		store = a.Store
	}
	return migration.New(migration.Options{
		Store: store, Engine: a.Engine, Repositories: nil,
		Importers: []engine.Importer{maven.New(a.Engine, a.Repos, a.Authz, testkit.Logger(e.t))},
		Clock:     e.clock, Logger: testkit.Logger(e.t), Transport: transport, NodeID: node,
		Config: migration.Config{Lease: lease},
	})
}

func (e *env) seedPages() []mavenArtifact {
	e.nexus.AddRepository(testkit.NexusRepo{Name: "nx-releases", Format: "maven2", Type: "hosted"})
	e.nexus.SetPageSize(4)
	arts := []mavenArtifact{libA, libB, tool, {"com.acme", "more", "1.0"}}
	for _, a := range arts {
		e.putMaven("nx-releases", a, testkit.Epoch)
	}
	return arts
}

func TestCrashedWorkerIsResumedAfterLeaseExpiry(t *testing.T) {
	e := newEnv(t)
	arts := e.seedPages()
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases"}}})
	crashing := &crashingStore{Store: e.App.Store, allowed: 2}
	dead := e.worker("dead-node", crashing, nil)
	if worked, err := dead.RunOnce(context.Background()); !worked || err != nil {
		t.Fatalf("dead worker: %v %v", worked, err)
	}
	stuck := e.job(j.ID)
	if stuck.Status != "running" || stuck.Totals.Listed != 8 {
		t.Fatalf("after crash = %+v", stuck)
	}
	if worked, err := e.App.Migrations.RunOnce(context.Background()); worked || err != nil {
		t.Fatalf("job taken while the lease is valid: %v %v", worked, err)
	}
	e.clock.Advance(lease + time.Second)
	e.runJobs()
	done := e.job(j.ID)
	if done.Status != "succeeded" || done.Totals.Imported != int64(2*len(arts)) || done.Totals.Failed != 0 {
		t.Fatalf("resumed job = %+v", done)
	}
	items := e.items(j.ID, "imported")
	if len(items) != 2*len(arts) {
		t.Fatalf("items = %d", len(items))
	}
	resumed := 0
	for _, it := range items {
		if strings.Contains(it.Reason, "already imported") {
			resumed++
		}
	}
	if resumed == 0 {
		t.Fatal("files imported by the crashed worker should be reported as already imported")
	}
	for _, a := range arts {
		if status, _ := e.get("/repository/nx-releases/" + a.path("jar")); status != http.StatusOK {
			t.Fatalf("%s missing", a.path("jar"))
		}
	}
}

func TestTwoWorkersNeverRunTheSameJob(t *testing.T) {
	e := newEnv(t)
	arts := e.seedPages()
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases"}}})
	workers := []*migration.Service{e.App.Migrations, e.worker("node-b", nil, nil), e.worker("node-c", nil, nil)}
	var wg sync.WaitGroup
	var worked atomic.Int32
	for _, w := range workers {
		wg.Add(1)
		go func(w *migration.Service) {
			defer wg.Done()
			ok, err := w.RunOnce(context.Background())
			if err != nil {
				t.Error(err)
			}
			if ok {
				worked.Add(1)
			}
		}(w)
	}
	wg.Wait()
	if worked.Load() != 1 {
		t.Fatalf("%d workers ran the job", worked.Load())
	}
	if done := e.job(j.ID); done.Status != "succeeded" || done.Totals.Imported != int64(2*len(arts)) {
		t.Fatalf("job = %+v", done)
	}
	downloads := map[string]int{}
	for _, r := range e.nexus.Requests() {
		if strings.HasPrefix(r.Path, "/repository/") {
			downloads[r.Path]++
		}
	}
	for p, n := range downloads {
		if n != 1 {
			t.Fatalf("%s downloaded %d times", p, n)
		}
	}
}

type cancellingTransport struct {
	once   sync.Once
	cancel func()
}

func (c *cancellingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasPrefix(r.URL.Path, "/repository/") {
		c.once.Do(c.cancel)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestCancelWhileRunningStopsAtThePageAndResumeFinishes(t *testing.T) {
	e := newEnv(t)
	arts := e.seedPages()
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases"}}})
	tr := &cancellingTransport{cancel: func() {
		if _, err := e.App.Migrations.Cancel(context.Background(), j.ID); err != nil {
			t.Error(err)
		}
	}}
	w := e.worker("node-b", nil, tr)
	if worked, err := w.RunOnce(context.Background()); !worked || err != nil {
		t.Fatalf("run: %v %v", worked, err)
	}
	stopped := e.job(j.ID)
	if stopped.Status != "cancelled" || stopped.Totals.Listed != 0 {
		t.Fatalf("cancelled job = %+v", stopped)
	}
	if got, err := e.App.Store.GetMigrationJob(context.Background(), j.ID); err != nil || got.LeaseOwner != "" {
		t.Fatalf("lease kept after cancel: %+v %v", got, err)
	}
	if _, err := e.App.Migrations.Resume(context.Background(), j.ID); err != nil {
		t.Fatal(err)
	}
	e.runJobs()
	if done := e.job(j.ID); done.Status != "succeeded" || done.Totals.Imported != int64(2*len(arts)) {
		t.Fatalf("resumed = %+v", done)
	}
}

func TestShutdownReleasesTheLease(t *testing.T) {
	e := newEnv(t)
	e.seedPages()
	j := e.createJob(map[string]any{"repositories": []map[string]any{{"source": "nx-releases"}}})
	ctx, cancel := context.WithCancel(context.Background())
	tr := &cancellingTransport{cancel: cancel}
	w := e.worker("node-b", nil, tr)
	if worked, err := w.RunOnce(ctx); !worked || err != nil {
		t.Fatalf("run: %v %v", worked, err)
	}
	got, err := e.App.Store.GetMigrationJob(context.Background(), j.ID)
	if err != nil || got.Status != model.JobRunning || got.LeaseOwner != "" {
		t.Fatalf("after shutdown = %+v %v", got, err)
	}
	e.runJobs()
	if done := e.job(j.ID); done.Status != "succeeded" {
		t.Fatalf("job = %+v", done)
	}
}
