//go:build integration

package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

type runnerEnv struct {
	st  *sqlstore.Store
	clk *clock.Fake
}

func newRunnerEnv(t *testing.T) runnerEnv {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	st, _ := testkit.Store(t, clk)
	return runnerEnv{st: st, clk: clk}
}

func (e runnerEnv) runner(t *testing.T, node string, cfg jobs.Config, js ...jobs.Job) *jobs.Runner {
	t.Helper()
	r := jobs.NewRunner(jobs.RunnerOptions{Store: e.st, Clock: e.clk, Logger: testkit.Logger(t), Metrics: obs.NewMetrics(), NodeID: node, Config: cfg})
	r.Register(js...)
	testkit.NoErr(t, r.Prepare(t.Context()), "prepare")
	return r
}

func counting(name string, s jobs.Schedule, calls *int, fn func(ctx context.Context, r *jobs.Run) error) jobs.Job {
	return jobs.Job{Name: name, Schedule: s, Run: func(ctx context.Context, r *jobs.Run) error {
		*calls++
		if fn == nil {
			return nil
		}
		return fn(ctx, r)
	}}
}

func lease(t *testing.T, st *sqlstore.Store, name string) model.JobLease {
	t.Helper()
	l, err := st.GetJobLease(t.Context(), name)
	testkit.NoErr(t, err, "get lease %s", name)
	return l
}

func TestRunnerRunsIntervalJobOncePerPeriod(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	calls := 0
	job := counting("tick", jobs.Schedule{Every: time.Hour}, &calls, func(_ context.Context, r *jobs.Run) error {
		r.Count("items", 3)
		r.Note("bytes", 10)
		r.Note("none", 0)
		r.Count("none", 0)
		r.Backlog(7)
		r.Report("reports/x.json")
		if r.BatchSize() != 1000 {
			return errors.New("default batch size expected")
		}
		if r.Summary()["items"] != 3 {
			return errors.New("summary must include counted items")
		}
		return nil
	})
	a := e.runner(t, "node-a", jobs.Config{}, job)
	b := e.runner(t, "node-b", jobs.Config{}, job)
	if a.Config().Lease != 2*time.Minute {
		t.Fatalf("config = %+v", a.Config())
	}

	if ran, err := a.TryRun(t.Context(), "tick"); err != nil || ran {
		t.Fatalf("a new job is not due until one period after creation: ran=%v err=%v", ran, err)
	}
	e.clk.Advance(time.Hour + time.Second)
	if ran, err := a.TryRun(t.Context(), "tick"); err != nil || !ran {
		t.Fatalf("due job must run: ran=%v err=%v", ran, err)
	}
	if ran, _ := b.TryRun(t.Context(), "tick"); ran {
		t.Fatal("another replica must not run the job again in the same period")
	}
	l := lease(t, e.st, "tick")
	if l.LastResult != model.JobResultSucceeded || l.LastItems != 3 || l.LastSummary["bytes"] != 10 || l.LastReport != "reports/x.json" || l.Owner != "" {
		t.Fatalf("lease after run = %+v", l)
	}
	e.clk.Advance(time.Hour + time.Second)
	if ran, _ := b.TryRun(t.Context(), "tick"); !ran {
		t.Fatal("the next period may run on any replica")
	}
	if calls != 2 {
		t.Fatalf("calls = %d", calls)
	}
	if _, err := a.TryRun(t.Context(), "missing"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("unknown job: %v", err)
	}
	if names := a.Names(); len(names) != 1 || names[0] != "tick" {
		t.Fatalf("names = %v", names)
	}
}

func TestRunnerRunsEagerJobRightAwayWhenItNeverRan(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	calls := 0
	job := counting("eager", jobs.Schedule{Every: time.Hour, Eager: true}, &calls, nil)
	a := e.runner(t, "node-a", jobs.Config{}, job)
	st, err := a.Status(t.Context())
	testkit.NoErr(t, err, "status")
	if len(st) != 1 || st[0].NextRun == nil || !st[0].NextRun.Equal(e.clk.Now()) {
		t.Fatalf("status before the first run = %+v", st)
	}
	if ran, err := a.TryRun(t.Context(), "eager"); err != nil || !ran {
		t.Fatalf("an eager job that never ran is due at once: ran=%v err=%v", ran, err)
	}
	e.clk.Advance(time.Minute)
	if ran, _ := a.TryRun(t.Context(), "eager"); ran {
		t.Fatal("after its first run an eager job follows its interval")
	}
	e.clk.Advance(time.Hour)
	if ran, _ := a.TryRun(t.Context(), "eager"); !ran || calls != 2 {
		t.Fatalf("eager job after one interval: ran=%v calls=%d", ran, calls)
	}
}

func TestRunnerRequestRunNowAndStatus(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	calls := 0
	var seen []string
	job := counting("daily", jobs.Schedule{Daily: true, At: 3 * time.Hour}, &calls, func(_ context.Context, r *jobs.Run) error {
		seen = append(seen, r.State())
		r.SetState("")
		return nil
	})
	demand := counting("demand", jobs.Schedule{}, &calls, nil)
	r := e.runner(t, "node-a", jobs.Config{}, job, demand)

	state := "resume-here"
	l, err := r.Request(t.Context(), "daily", &state)
	testkit.NoErr(t, err, "request")
	if l.RequestedAt == nil {
		t.Fatal("request must be recorded")
	}
	status, err := r.Status(t.Context())
	testkit.NoErr(t, err, "status")
	if len(status) != 2 || status[0].Name != "daily" || status[0].NextRun == nil || !status[0].NextRun.Equal(*l.RequestedAt) || status[0].Schedule != "daily at 03:00 UTC" {
		t.Fatalf("status = %+v", status)
	}
	if status[1].NextRun != nil {
		t.Fatalf("on-demand job has no next run: %+v", status[1])
	}
	if ran, err := r.TryRun(t.Context(), "daily"); err != nil || !ran {
		t.Fatalf("requested job must run: ran=%v err=%v", ran, err)
	}
	if len(seen) != 1 || seen[0] != state {
		t.Fatalf("state passed to the job = %v", seen)
	}
	if ran, _ := r.TryRun(t.Context(), "demand"); ran {
		t.Fatal("on-demand job never runs without a request")
	}
	if _, err := r.Request(t.Context(), "nope", nil); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("request unknown: %v", err)
	}

	forced := "forced"
	got, err := r.RunNow(t.Context(), "demand", &forced)
	testkit.NoErr(t, err, "run now")
	if got.LastResult != model.JobResultSucceeded || calls != 2 {
		t.Fatalf("run now = %+v calls=%d", got, calls)
	}
	if _, err := r.RunNow(t.Context(), "nope", nil); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("run now unknown: %v", err)
	}
	status, _ = r.Status(t.Context())
	next := status[0].NextRun
	if next == nil || !next.Equal(time.Date(2026, 6, 2, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("next daily run = %v", next)
	}
}

func TestRunnerRecordsFailuresPanicsAndLostLeases(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	fail := jobs.Job{Name: "fail", Run: func(context.Context, *jobs.Run) error { return apperr.New(apperr.Invalid, "bad input") }}
	boom := jobs.Job{Name: "boom", Run: func(context.Context, *jobs.Run) error { panic("kaboom") }}
	renew := jobs.Job{Name: "renew", Run: func(ctx context.Context, r *jobs.Run) error {
		e.clk.Advance(time.Minute)
		r.SetState("next")
		return r.Checkpoint(ctx)
	}}
	r := e.runner(t, "node-a", jobs.Config{}, fail, boom, renew)

	l, err := r.RunNow(t.Context(), "fail", nil)
	testkit.NoErr(t, err, "run fail")
	if l.LastResult != model.JobResultFailed || l.LastError != "bad input" {
		t.Fatalf("failed job = %+v", l)
	}
	l, _ = r.RunNow(t.Context(), "boom", nil)
	if l.LastResult != model.JobResultFailed || l.LastError == "" {
		t.Fatalf("panicking job = %+v", l)
	}
	l, _ = r.RunNow(t.Context(), "renew", nil)
	if l.LastResult != model.JobResultSucceeded || l.State != "next" {
		t.Fatalf("checkpoint without contention = %+v", l)
	}
}

func TestRunnerCheckpointRenewsAndDetectsTakeover(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	renew := jobs.Job{Name: "long", Run: func(ctx context.Context, r *jobs.Run) error {
		for range 3 {
			e.clk.Advance(50 * time.Second)
			r.SetState(e.clk.Now().Format(time.RFC3339))
			if err := r.Pause(ctx); err != nil {
				return err
			}
		}
		l, err := e.st.GetJobLease(ctx, "long")
		if err != nil {
			return err
		}
		if l.State != r.State() || l.LeaseUntil == nil || !l.LeaseUntil.After(e.clk.Now()) {
			return errors.New("checkpoint must persist state and extend the lease")
		}
		e.clk.Advance(5 * time.Minute)
		if _, ok, err := e.st.AcquireJobLease(ctx, model.JobAcquire{Name: "long", Owner: "node-b", Now: e.clk.Now(), Until: e.clk.Now().Add(time.Minute), Force: true}); err != nil || !ok {
			return errors.New("expired lease must be taken over")
		}
		r.SetState("lost")
		return r.Checkpoint(ctx)
	}}
	a := e.runner(t, "node-a", jobs.Config{Lease: time.Minute}, renew)
	l, err := a.RunNow(t.Context(), "long", nil)
	testkit.NoErr(t, err, "run")
	if l.Owner != "node-b" {
		t.Fatalf("the new owner keeps the lease: %+v", l)
	}
	if _, err := a.RunNow(t.Context(), "long", nil); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("running elsewhere must conflict: %v", err)
	}
	if _, err := a.Request(t.Context(), "long", nil); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("request while running must conflict: %v", err)
	}
	if err := e.st.RenewJobLease(t.Context(), "long", "node-a", e.clk.Now(), e.clk.Now().Add(time.Minute)); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("renew by non-owner: %v", err)
	}
	if err := e.st.SaveJobState(t.Context(), "long", "node-a", "x", e.clk.Now()); !apperr.Is(err, apperr.Conflict) {
		t.Fatalf("save by non-owner: %v", err)
	}
	if _, err := e.st.GetJobLease(t.Context(), "nope"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("missing lease: %v", err)
	}
}

func TestRunnerResumesStoppedRunsAndStopsOnCancel(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	job := counting("resumable", jobs.Schedule{Daily: true}, &calls, func(ctx context.Context, r *jobs.Run) error {
		if calls == 1 {
			r.SetState("half")
			cancel()
			return r.Checkpoint(ctx)
		}
		if r.State() != "half" {
			return errors.New("resumed run must see the saved state")
		}
		return nil
	})
	r := e.runner(t, "node-a", jobs.Config{}, job)
	e.clk.Advance(24 * time.Hour)
	if ran, _ := r.TryRun(ctx, "resumable"); !ran {
		t.Fatal("due job must run")
	}
	l := lease(t, e.st, "resumable")
	if l.LastResult != model.JobResultStopped || l.State != "half" {
		t.Fatalf("stopped run = %+v", l)
	}
	if ran, err := r.TryRun(t.Context(), "resumable"); err != nil || !ran {
		t.Fatalf("a stopped run resumes on the next tick: ran=%v err=%v", ran, err)
	}
	if l := lease(t, e.st, "resumable"); l.LastResult != model.JobResultSucceeded {
		t.Fatalf("resumed run = %+v", l)
	}
}

func TestRunnerLoop(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	done := make(chan struct{})
	job := jobs.Job{Name: "loop", Schedule: jobs.Schedule{Every: time.Minute}, Run: func(context.Context, *jobs.Run) error {
		cancel()
		return nil
	}}
	r := jobs.NewRunner(jobs.RunnerOptions{Store: e.st, Clock: e.clk, Logger: testkit.Logger(t), NodeID: "node-a", Config: jobs.Config{Interval: time.Minute, BatchPause: time.Second}})
	r.Register(job)
	go func() {
		r.Run(ctx)
		close(done)
	}()
	<-done
	if l := lease(t, e.st, "loop"); l.LastStartedAt == nil {
		t.Fatalf("loop never ran the job: %+v", l)
	}
}

type blockingClock struct {
	*clock.Fake
}

func (blockingClock) Sleep(ctx context.Context, _ time.Duration) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestRunnerWakeStartsRequestedJobs(t *testing.T) {
	t.Parallel()
	e := newRunnerEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	job := jobs.Job{Name: "wake", Run: func(context.Context, *jobs.Run) error {
		cancel()
		return nil
	}}
	r := jobs.NewRunner(jobs.RunnerOptions{Store: e.st, Clock: blockingClock{e.clk}, Logger: testkit.Logger(t), NodeID: "node-a", Config: jobs.Config{Interval: time.Hour}})
	r.Register(job)
	testkit.NoErr(t, r.Prepare(ctx), "prepare")
	_, err := r.Request(ctx, "wake", nil)
	testkit.NoErr(t, err, "request")
	r.Wake("missing")
	r.Wake("wake")
	r.Wake("wake")
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	<-done
	if l := lease(t, e.st, "wake"); l.LastStartedAt == nil {
		t.Fatalf("wake never ran the job: %+v", l)
	}
}
