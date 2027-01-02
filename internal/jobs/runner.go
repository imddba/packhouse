package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

var (
	ErrStopped = errors.New("job stopped")
	onDemand   = time.Unix(0, 0).UTC()
)

type LeaseStore interface {
	EnsureJobLeases(ctx context.Context, names []string, now time.Time) error
	ListJobLeases(ctx context.Context) ([]model.JobLease, error)
	GetJobLease(ctx context.Context, name string) (model.JobLease, error)
	AcquireJobLease(ctx context.Context, a model.JobAcquire) (model.JobLease, bool, error)
	RenewJobLease(ctx context.Context, name, owner string, now, until time.Time) error
	SaveJobState(ctx context.Context, name, owner, state string, now time.Time) error
	FinishJobLease(ctx context.Context, f model.JobFinish) error
	RequestJobRun(ctx context.Context, name string, state *string, at time.Time) (model.JobLease, error)
}

type Schedule struct {
	Every   time.Duration
	At      time.Duration
	Daily   bool
	Weekly  bool
	Weekday time.Weekday
	Loc     *time.Location
	Eager   bool
}

func (s Schedule) OnDemand() bool {
	return s.Every <= 0 && !s.Daily && !s.Weekly
}

func (s Schedule) loc() *time.Location {
	if s.Loc == nil {
		return time.UTC
	}
	return s.Loc
}

func (s Schedule) slot(now time.Time) time.Time {
	local := now.In(s.loc())
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, s.loc())
	at := day.Add(s.At)
	for at.After(now) || (s.Weekly && at.Weekday() != s.Weekday) {
		day = day.AddDate(0, 0, -1)
		at = day.Add(s.At)
	}
	return at.UTC()
}

func (s Schedule) DueBefore(now time.Time) time.Time {
	switch {
	case s.Daily || s.Weekly:
		return s.slot(now)
	case s.Every > 0:
		return now.Add(-s.Every)
	}
	return onDemand
}

func (s Schedule) Next(last time.Time) *time.Time {
	var next time.Time
	switch {
	case s.Daily || s.Weekly:
		next = s.slot(last)
		step := 1
		if s.Weekly {
			step = 7
		}
		for !next.After(last) {
			local := next.In(s.loc())
			next = time.Date(local.Year(), local.Month(), local.Day()+step, 0, 0, 0, 0, s.loc()).Add(s.At).UTC()
		}
	case s.Every > 0:
		next = last.Add(s.Every)
	default:
		return nil
	}
	return &next
}

type ScheduleKind string

const (
	KindEvery    ScheduleKind = "every"
	KindDaily    ScheduleKind = "daily"
	KindWeekly   ScheduleKind = "weekly"
	KindOnDemand ScheduleKind = "on_demand"
)

func (s Schedule) Kind() ScheduleKind {
	switch {
	case s.Weekly:
		return KindWeekly
	case s.Daily:
		return KindDaily
	case s.Every > 0:
		return KindEvery
	}
	return KindOnDemand
}

func (s Schedule) Clock() string {
	return fmt.Sprintf("%02d:%02d", int(s.At.Hours()), int(s.At.Minutes())%60)
}

func (s Schedule) Zone() string {
	return s.loc().String()
}

func (s Schedule) String() string {
	at := s.Clock() + " " + s.Zone()
	switch s.Kind() {
	case KindWeekly:
		return "weekly on " + s.Weekday.String() + " at " + at
	case KindDaily:
		return "daily at " + at
	case KindEvery:
		return "every " + s.Every.String()
	}
	return "on demand"
}

type Job struct {
	Name     string
	Schedule Schedule
	Run      func(ctx context.Context, r *Run) error
}

type Config struct {
	Interval   time.Duration
	Lease      time.Duration
	BatchSize  int
	BatchPause time.Duration
}

func (c Config) withDefaults() Config {
	if c.Interval <= 0 {
		c.Interval = 30 * time.Second
	}
	if c.Lease <= 0 {
		c.Lease = 2 * time.Minute
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 1000
	}
	return c
}

type RunnerOptions struct {
	Store   LeaseStore
	Clock   clock.Clock
	Logger  *slog.Logger
	Metrics *obs.Metrics
	NodeID  string
	Config  Config
}

type Runner struct {
	store   LeaseStore
	clock   clock.Clock
	log     *slog.Logger
	metrics *obs.Metrics
	node    string
	cfg     Config
	jobs    map[string]Job
	wake    map[string]chan struct{}
}

func NewRunner(o RunnerOptions) *Runner {
	return &Runner{
		store: o.Store, clock: o.Clock, log: o.Logger, metrics: o.Metrics, node: o.NodeID, cfg: o.Config.withDefaults(), jobs: map[string]Job{},
		wake: map[string]chan struct{}{},
	}
}

func (r *Runner) Config() Config {
	return r.cfg
}

func (r *Runner) Register(jobs ...Job) {
	for _, j := range jobs {
		r.jobs[j.Name] = j
		r.wake[j.Name] = make(chan struct{}, 1)
	}
}

func (r *Runner) Names() []string {
	return slices.Sorted(maps.Keys(r.jobs))
}

func (r *Runner) job(name string) (Job, error) {
	j, ok := r.jobs[name]
	if !ok {
		return Job{}, apperr.New(apperr.NotFound, "job "+name+" not found")
	}
	return j, nil
}

func (r *Runner) Prepare(ctx context.Context) error {
	return r.store.EnsureJobLeases(ctx, r.Names(), r.clock.Now())
}

func (r *Runner) Run(ctx context.Context) {
	for {
		if err := r.Prepare(ctx); err == nil {
			break
		} else if ctx.Err() == nil {
			r.log.WarnContext(ctx, "prepare background jobs failed", obs.FieldError, err)
		}
		if r.clock.Sleep(ctx, r.cfg.Interval) != nil {
			return
		}
	}
	for _, name := range r.Names() {
		go r.loop(ctx, name)
	}
	<-ctx.Done()
}

func (r *Runner) Wake(name string) {
	select {
	case r.wake[name] <- struct{}{}:
	default:
	}
}

func (r *Runner) wait(ctx context.Context, name string) error {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-r.wake[name]:
			cancel()
		case <-wctx.Done():
		}
	}()
	_ = r.clock.Sleep(wctx, r.cfg.Interval)
	return ctx.Err()
}

func (r *Runner) loop(ctx context.Context, name string) {
	for r.wait(ctx, name) == nil {
		if _, err := r.TryRun(ctx, name); err != nil && ctx.Err() == nil {
			r.log.WarnContext(ctx, "background job scheduling failed", obs.FieldJob, name, obs.FieldError, err)
		}
	}
}

func (r *Runner) TryRun(ctx context.Context, name string) (bool, error) {
	j, err := r.job(name)
	if err != nil {
		return false, err
	}
	now := r.clock.Now()
	lease, ok, err := r.store.AcquireJobLease(ctx, model.JobAcquire{
		Name: name, Owner: r.node, Now: now, Until: now.Add(r.cfg.Lease), DueBefore: j.Schedule.DueBefore(now), Eager: j.Schedule.Eager,
	})
	if err != nil || !ok {
		return false, err
	}
	r.execute(ctx, j, lease, nil)
	return true, nil
}

func (r *Runner) RunNow(ctx context.Context, name string, state *string) (model.JobLease, error) {
	j, err := r.job(name)
	if err != nil {
		return model.JobLease{}, err
	}
	if err := r.Prepare(ctx); err != nil {
		return model.JobLease{}, err
	}
	now := r.clock.Now()
	lease, ok, err := r.store.AcquireJobLease(ctx, model.JobAcquire{Name: name, Owner: r.node, Now: now, Until: now.Add(r.cfg.Lease), Force: true})
	if err != nil {
		return model.JobLease{}, err
	}
	if !ok {
		return model.JobLease{}, apperr.New(apperr.Conflict, "job "+name+" is running on another replica")
	}
	r.execute(ctx, j, lease, state)
	return r.store.GetJobLease(context.WithoutCancel(ctx), name)
}

func (r *Runner) Request(ctx context.Context, name string, state *string) (model.JobLease, error) {
	if _, err := r.job(name); err != nil {
		return model.JobLease{}, err
	}
	return r.store.RequestJobRun(ctx, name, state, r.clock.Now())
}

type Status struct {
	model.JobLease
	Schedule string
	Timing   Schedule
	Running  bool
	NextRun  *time.Time
}

func (r *Runner) Status(ctx context.Context) ([]Status, error) {
	leases, err := r.store.ListJobLeases(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]model.JobLease{}
	for _, l := range leases {
		byName[l.Name] = l
	}
	now := r.clock.Now()
	out := make([]Status, 0, len(r.jobs))
	for _, name := range r.Names() {
		j := r.jobs[name]
		l, ok := byName[name]
		if !ok {
			l = model.JobLease{Name: name, CreatedAt: now}
		}
		st := Status{JobLease: l, Schedule: j.Schedule.String(), Timing: j.Schedule, Running: l.Running(now)}
		switch {
		case l.RequestedAt != nil:
			st.NextRun = l.RequestedAt
		case j.Schedule.Eager && l.LastStartedAt == nil:
			st.NextRun = &now
		default:
			st.NextRun = j.Schedule.Next(l.Started())
		}
		out = append(out, st)
	}
	return out, nil
}

func (r *Runner) execute(ctx context.Context, j Job, lease model.JobLease, state *string) {
	start := r.clock.Now()
	run := &Run{runner: r, job: j, state: lease.State, saved: lease.State, summary: map[string]int64{}, renewed: start}
	if state != nil {
		run.state = *state
	}
	r.log.InfoContext(ctx, "background job started", obs.FieldJob, j.Name, obs.FieldNode, r.node)
	err := run.call(ctx)
	end := r.clock.Now()
	result := model.JobResultSucceeded
	switch {
	case errors.Is(err, ErrStopped) || (err != nil && ctx.Err() != nil):
		result = model.JobResultStopped
	case err != nil:
		result = model.JobResultFailed
	}
	message := ""
	if err != nil && result == model.JobResultFailed {
		message = apperr.MessageOf(err)
	}
	ferr := r.store.FinishJobLease(context.WithoutCancel(ctx), model.JobFinish{
		Name: j.Name, Owner: r.node, At: end, Result: result, Error: message, Items: run.items, Duration: end.Sub(start),
		Summary: run.summary, Report: run.report, State: run.state,
	})
	if ferr != nil {
		r.log.WarnContext(ctx, "record background job result failed", obs.FieldJob, j.Name, obs.FieldError, ferr)
	}
	if r.metrics != nil {
		r.metrics.JobRuns.WithLabelValues(j.Name, string(result)).Inc()
		r.metrics.JobDuration.WithLabelValues(j.Name).Observe(end.Sub(start).Seconds())
		if result == model.JobResultSucceeded {
			r.metrics.JobLastSuccess.WithLabelValues(j.Name).Set(float64(end.Unix()))
		}
	}
	level := slog.LevelInfo
	if result == model.JobResultFailed {
		level = slog.LevelWarn
	}
	r.log.Log(ctx, level, "background job finished", obs.FieldJob, j.Name, obs.FieldStatus, string(result), obs.FieldDurationMS, end.Sub(start).Milliseconds(),
		obs.FieldCount, run.items, obs.FieldError, message)
}

type Run struct {
	runner  *Runner
	job     Job
	state   string
	saved   string
	summary map[string]int64
	items   int64
	report  string
	renewed time.Time
}

func (run *Run) call(ctx context.Context) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("job panicked: %v", p)
		}
	}()
	return run.job.Run(ctx, run)
}

func (run *Run) Count(kind string, n int64) {
	if n == 0 {
		return
	}
	run.summary[kind] += n
	run.items += n
	if m := run.runner.metrics; m != nil {
		m.JobItems.WithLabelValues(run.job.Name, kind).Add(float64(n))
	}
}

func (run *Run) Note(key string, n int64) {
	if n != 0 {
		run.summary[key] += n
	}
}

func (run *Run) Summary() map[string]int64 {
	return maps.Clone(run.summary)
}

func (run *Run) Backlog(n int64) {
	if m := run.runner.metrics; m != nil {
		m.JobBacklog.WithLabelValues(run.job.Name).Set(float64(n))
	}
}

func (run *Run) State() string {
	return run.state
}

func (run *Run) SetState(s string) {
	run.state = s
}

func (run *Run) Report(key string) {
	run.report = key
}

func (run *Run) BatchSize() int {
	return run.runner.cfg.BatchSize
}

func (run *Run) Checkpoint(ctx context.Context) error {
	if ctx.Err() != nil {
		return ErrStopped
	}
	r := run.runner
	now := r.clock.Now()
	if run.state != run.saved {
		if err := r.store.SaveJobState(ctx, run.job.Name, r.node, run.state, now); err != nil {
			return run.lost(ctx, err)
		}
		run.saved = run.state
	}
	if now.Sub(run.renewed) < r.cfg.Lease/3 {
		return nil
	}
	if err := r.store.RenewJobLease(ctx, run.job.Name, r.node, now, now.Add(r.cfg.Lease)); err != nil {
		return run.lost(ctx, err)
	}
	run.renewed = now
	return nil
}

func (run *Run) lost(ctx context.Context, err error) error {
	if apperr.Is(err, apperr.Conflict) {
		run.runner.log.WarnContext(ctx, "background job lost its lease; another replica takes over", obs.FieldJob, run.job.Name)
		return ErrStopped
	}
	if ctx.Err() != nil {
		return ErrStopped
	}
	return err
}

func (run *Run) Pause(ctx context.Context) error {
	if run.runner.cfg.BatchPause <= 0 {
		return run.Checkpoint(ctx)
	}
	if err := run.runner.clock.Sleep(ctx, run.runner.cfg.BatchPause); err != nil {
		return ErrStopped
	}
	return run.Checkpoint(ctx)
}
