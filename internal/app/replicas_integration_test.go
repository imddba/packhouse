//go:build integration

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/jobs"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
	"example.com/packhouse/internal/webhook"
)

type replicas struct {
	a, b     *apptest.Env
	upstream *testkit.Upstream
}

func newReplicas(t *testing.T, clk clock.Clock) replicas {
	t.Helper()
	up := testkit.NewUpstream(t)
	a := apptest.New(t, apptest.Options{Clock: clk, Upstream: up.URL, NodeID: "replica-a"})
	b := apptest.New(t, apptest.Options{Share: a, NodeID: "replica-b"})
	return replicas{a: a, b: b, upstream: up}
}

func (r replicas) both() []*apptest.Env {
	return []*apptest.Env{r.a, r.b}
}

func concurrently(n int, fn func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	var wall clock.Real
	deadline := wall.Now().Add(20 * time.Second)
	for !cond() {
		if wall.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		_ = wall.Sleep(context.Background(), 20*time.Millisecond)
	}
}

func TestReplicasShareSessionsAndTokens(t *testing.T) {
	fc := clock.NewFake(testkit.Epoch)
	r := newReplicas(t, fc)
	adminA := r.a.Admin(t)
	onB := r.b.Client(t)
	onB.HTTP.Jar = adminA.HTTP.Jar
	var me struct {
		Username string `json:"username"`
	}
	if status := onB.JSON(http.MethodGet, "/api/v1/session", nil, &me); status != http.StatusOK || me.Username != apptest.AdminUser {
		t.Fatalf("session created on replica a, read on replica b: status %d %+v", status, me)
	}
	secret := adminA.CreateToken("replicas", []string{"read", "write"}, nil)
	jar := []byte("published through replica b")
	path := "/repository/maven-releases/com/acme/replicas/1.0/replicas-1.0.jar"
	if status := r.b.TokenClient(t, secret).Put(path, jar); status != http.StatusCreated {
		t.Fatalf("publish with a token from replica a on replica b: status %d", status)
	}
	if status, body := r.a.TokenClient(t, secret).Get(path); status != http.StatusOK || !bytes.Equal(body, jar) {
		t.Fatalf("download from replica a: status %d", status)
	}
	var tokens struct {
		Items []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if status := onB.JSON(http.MethodGet, "/api/v1/tokens", nil, &tokens); status != http.StatusOK || len(tokens.Items) != 1 {
		t.Fatalf("tokens listed on replica b: status %d %+v", status, tokens)
	}
	if status, _, _ := onB.Do(http.MethodDelete, fmt.Sprintf("/api/v1/tokens/%d", tokens.Items[0].ID), nil, nil); status != http.StatusNoContent {
		t.Fatalf("revoke on replica b: status %d", status)
	}
	if status, _ := r.b.TokenClient(t, secret).Get(path); status != http.StatusUnauthorized {
		t.Fatalf("revoked token on the replica that revoked it: status %d", status)
	}
	fc.Advance(31 * time.Second)
	if status, _ := r.a.TokenClient(t, secret).Get(path); status != http.StatusUnauthorized {
		t.Fatalf("revoked token on the other replica after the token cache expired: status %d", status)
	}
	if status, _, _ := onB.Do(http.MethodDelete, "/api/v1/session", nil, nil); status != http.StatusNoContent {
		t.Fatalf("logout on replica b: status %d", status)
	}
	if status := adminA.JSON(http.MethodGet, "/api/v1/session", nil, &me); status != http.StatusUnauthorized {
		t.Fatalf("session after logout on the other replica: status %d", status)
	}
}

func TestReplicasConcurrentPublishHasOneWinner(t *testing.T) {
	r := newReplicas(t, nil)
	secret := r.a.Admin(t).CreateToken("publish", []string{"read", "write"}, nil)
	clients := []*apptest.Client{r.a.TokenClient(t, secret), r.b.TokenClient(t, secret)}
	for round := 0; round < 8; round++ {
		path := fmt.Sprintf("/repository/maven-releases/com/acme/race/1.%d/race-1.%d.jar", round, round)
		statuses := make([]int, 4)
		bodies := make([][]byte, 4)
		concurrently(4, func(i int) {
			bodies[i] = []byte(fmt.Sprintf("round %d writer %d", round, i))
			statuses[i] = clients[i%2].Put(path, bodies[i])
		})
		winner := -1
		for i, s := range statuses {
			switch s {
			case http.StatusCreated:
				if winner >= 0 {
					t.Fatalf("round %d: writers %d and %d both published %s: %v", round, winner, i, path, statuses)
				}
				winner = i
			case http.StatusConflict:
			default:
				t.Fatalf("round %d: unexpected statuses %v", round, statuses)
			}
		}
		if winner < 0 {
			t.Fatalf("round %d: nobody published: %v", round, statuses)
		}
		for _, c := range clients {
			if status, body := c.Get(path); status != http.StatusOK || !bytes.Equal(body, bodies[winner]) {
				t.Fatalf("round %d: replica serves %q (status %d), want the winner's %q", round, body, status, bodies[winner])
			}
		}
	}
}

func TestReplicasFillTheProxyCacheOnce(t *testing.T) {
	r := newReplicas(t, nil)
	const path = "org/example/shared/1.0/shared-1.0.jar"
	content := bytes.Repeat([]byte("upstream bytes "), 4096)
	r.upstream.PutWithSHA1(path, content)
	release := r.upstream.Block()
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	results := make([][]byte, 2)
	statuses := make([]int, 2)
	var wg sync.WaitGroup
	fetch := func(i int, env *apptest.Env) {
		defer wg.Done()
		statuses[i], results[i] = env.Client(t).Get("/repository/maven-central/" + path)
	}
	wg.Add(1)
	go fetch(0, r.a)
	waitFor(t, "replica a to reach the upstream", func() bool { return r.upstream.Hits(path) == 1 })
	wg.Add(1)
	go fetch(1, r.b)
	_ = clock.Real{}.Sleep(context.Background(), 600*time.Millisecond)
	release()
	released = true
	wg.Wait()
	for i := range results {
		if statuses[i] != http.StatusOK || !bytes.Equal(results[i], content) {
			t.Fatalf("replica %d: status %d, %d bytes", i, statuses[i], len(results[i]))
		}
	}
	if hits := r.upstream.Hits(path); hits != 1 {
		t.Fatalf("upstream requested %d times for one file fetched by two replicas", hits)
	}
	entries, err := r.a.App.Store.ListProxyEntriesAfter(t.Context(), mustRepoID(t, r.a, "maven-central"), 0, 100)
	testkit.NoErr(t, err, "list proxy entries")
	n := 0
	for _, e := range entries {
		if e.Path == path {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d cache entries for %s: %+v", n, path, entries)
	}
}

func mustRepoID(t *testing.T, env *apptest.Env, name string) int64 {
	t.Helper()
	repo, err := env.App.Store.GetRepository(t.Context(), name)
	if err != nil {
		t.Fatalf("repository %s: %v", name, err)
	}
	return repo.ID
}

func TestReplicasSeeRepositoryChanges(t *testing.T) {
	fc := clock.NewFake(testkit.Epoch)
	r := newReplicas(t, fc)
	admin := r.a.Admin(t)
	secret := admin.CreateToken("writer", []string{"read", "write"}, nil)
	path := "/repository/maven-releases/com/acme/visible/1.0/visible-1.0.jar"
	if status := r.a.TokenClient(t, secret).Put(path, []byte("jar")); status != http.StatusCreated {
		t.Fatalf("publish: status %d", status)
	}
	if status, _ := r.b.Client(t).Get(path); status != http.StatusOK {
		t.Fatalf("anonymous read of a public repository on replica b: status %d", status)
	}
	var repo struct {
		WritePolicy string          `json:"write_policy"`
		Settings    json.RawMessage `json:"settings"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/repositories/maven-releases", nil, &repo); status != http.StatusOK {
		t.Fatalf("get repository: status %d", status)
	}
	update := map[string]any{"visibility": "private", "write_policy": repo.WritePolicy, "settings": repo.Settings}
	var errBody apptest.ErrorBody
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/maven-releases", update, &errBody); status != http.StatusOK {
		t.Fatalf("make repository private on replica a: status %d %+v", status, errBody)
	}
	fc.Advance(6 * time.Second)
	if status, _ := r.b.Client(t).Get(path); status != http.StatusUnauthorized {
		t.Fatalf("anonymous read on replica b after the repository cache expired: status %d", status)
	}
}

func TestReplicasRunEachBackgroundJobOnce(t *testing.T) {
	fc := clock.NewFake(testkit.Epoch)
	r := newReplicas(t, fc)
	runners := []*jobs.Runner{r.a.App.Jobs.Runner(), r.b.App.Jobs.Runner()}
	var runs atomic.Int32
	hold := make(chan struct{})
	entered := make(chan string, 4)
	var holdOnce sync.Once
	defer holdOnce.Do(func() { close(hold) })
	for i, runner := range runners {
		node := []string{"replica-a", "replica-b"}[i]
		runner.Register(
			jobs.Job{Name: "replica-probe", Schedule: jobs.Schedule{Every: time.Hour}, Run: func(context.Context, *jobs.Run) error {
				runs.Add(1)
				return nil
			}},
			jobs.Job{Name: "replica-crash", Schedule: jobs.Schedule{Every: time.Minute}, Run: func(ctx context.Context, _ *jobs.Run) error {
				entered <- node
				if node == "replica-a" {
					<-hold
				}
				return nil
			}},
		)
	}
	errs := make([]error, 2)
	concurrently(2, func(i int) { errs[i] = runners[i].Prepare(t.Context()) })
	for i, err := range errs {
		testkit.NoErr(t, err, "prepare leases on replica %d", i)
	}
	fc.Advance(time.Hour + time.Second)
	ran := make([]bool, 2)
	concurrently(2, func(i int) {
		ran[i], errs[i] = runners[i].TryRun(t.Context(), "replica-probe")
	})
	for i, err := range errs {
		testkit.NoErr(t, err, "try run on replica %d", i)
	}
	if ran[0] == ran[1] || runs.Load() != 1 {
		t.Fatalf("replica-probe ran %d times, replicas reported %v", runs.Load(), ran)
	}
	for _, name := range []string{jobs.JobRepoStats, jobs.JobRecycle} {
		concurrently(2, func(i int) { ran[i], errs[i] = runners[i].TryRun(t.Context(), name) })
		if errs[0] != nil || errs[1] != nil || ran[0] == ran[1] {
			t.Fatalf("%s: ran %v, errors %v", name, ran, errs)
		}
	}

	crashed := make(chan struct{})
	go func() {
		defer close(crashed)
		_, _ = runners[0].TryRun(context.WithoutCancel(t.Context()), "replica-crash")
	}()
	if node := <-entered; node != "replica-a" {
		t.Fatalf("replica-crash started on %s", node)
	}
	if ok, err := runners[1].TryRun(t.Context(), "replica-crash"); err != nil || ok {
		t.Fatalf("replica b took a job whose lease replica a still holds: ran %v, %v", ok, err)
	}
	fc.Advance(runners[0].Config().Lease + time.Second)
	if ok, err := runners[1].TryRun(t.Context(), "replica-crash"); err != nil || !ok {
		t.Fatalf("replica b did not take over after the lease expired: ran %v, %v", ok, err)
	}
	if node := <-entered; node != "replica-b" {
		t.Fatalf("takeover ran on %s", node)
	}
	after, err := r.b.App.Store.GetJobLease(t.Context(), "replica-crash")
	testkit.NoErr(t, err, "lease after takeover")
	holdOnce.Do(func() { close(hold) })
	<-crashed
	final, err := r.b.App.Store.GetJobLease(t.Context(), "replica-crash")
	testkit.NoErr(t, err, "lease after the stale run finished")
	if final.LastFinishedAt == nil || after.LastFinishedAt == nil || !final.LastFinishedAt.Equal(*after.LastFinishedAt) || final.Owner != after.Owner {
		t.Fatalf("the replica that lost its lease overwrote the result of the takeover: %+v -> %+v", after, final)
	}
}

func TestReplicasRunOneMigrationWorker(t *testing.T) {
	r := newReplicas(t, clock.NewFake(testkit.Epoch))
	nexus := testkit.NewNexus(t)
	nexus.AddRepository(testkit.NexusRepo{Name: "nx-releases", Format: "maven2", Type: "hosted"})
	nexus.SetPageSize(2)
	var files []string
	for i := 0; i < 3; i++ {
		p := fmt.Sprintf("com/acme/migrated/1.%d/migrated-1.%d.jar", i, i)
		nexus.Put("nx-releases", p, []byte("migrated "+p), testkit.Epoch)
		files = append(files, p)
	}
	admin := r.a.Admin(t)
	var job struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	body := map[string]any{"connection": map[string]any{"url": nexus.URL}, "repositories": []map[string]any{{"source": "nx-releases"}}}
	if status := admin.JSON(http.MethodPost, "/api/v1/migrations", body, &job); status != http.StatusCreated {
		t.Fatalf("create migration job: status %d", status)
	}
	worked := make([]bool, 2)
	errs := make([]error, 2)
	concurrently(2, func(i int) { worked[i], errs[i] = r.both()[i].App.Migrations.RunOnce(context.Background()) })
	if errs[0] != nil || errs[1] != nil || worked[0] == worked[1] {
		t.Fatalf("migration workers: worked %v, errors %v", worked, errs)
	}
	onB := r.b.Client(t)
	onB.HTTP.Jar = admin.HTTP.Jar
	if status := onB.JSON(http.MethodGet, fmt.Sprintf("/api/v1/migrations/%d", job.ID), nil, &job); status != http.StatusOK || job.Status != "succeeded" {
		t.Fatalf("migration job on replica b: status %d %+v", status, job)
	}
	downloads := map[string]int{}
	for _, req := range nexus.Requests() {
		downloads[req.Path]++
	}
	for _, p := range files {
		if n := downloads["/repository/nx-releases/"+p]; n != 1 {
			t.Fatalf("%s downloaded %d times from nexus", p, n)
		}
		if status, _ := onB.Get("/repository/nx-releases/" + p); status != http.StatusOK {
			t.Fatalf("migrated %s on replica b: status %d", p, status)
		}
	}
}

func TestReplicasDeliverEachWebhookOnce(t *testing.T) {
	r := newReplicas(t, clock.NewFake(testkit.Epoch))
	var mu sync.Mutex
	seen := map[string]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		mu.Lock()
		seen[req.Header.Get(webhook.DeliveryHeader)]++
		mu.Unlock()
	}))
	t.Cleanup(receiver.Close)
	admin := r.a.Admin(t)
	hook := map[string]any{"name": "replicas", "url": receiver.URL, "events": []string{string(model.EventAssetPublished)}, "enabled": true}
	if status := admin.JSON(http.MethodPost, "/api/v1/webhooks", hook, nil); status != http.StatusCreated {
		t.Fatalf("create webhook: status %d", status)
	}
	secret := admin.CreateToken("hooks", []string{"read", "write"}, nil)
	const published = 12
	for i := 0; i < published; i++ {
		env := r.both()[i%2]
		p := fmt.Sprintf("/repository/maven-releases/com/acme/hooked/1.%d/hooked-1.%d.jar", i, i)
		if status := env.TokenClient(t, secret).Put(p, []byte(p)); status != http.StatusCreated {
			t.Fatalf("publish %s: status %d", p, status)
		}
	}
	concurrently(4, func(i int) {
		svc := r.both()[i%2].App.Webhooks
		for {
			n, err := svc.DispatchOnce(context.Background())
			if err != nil || n == 0 {
				return
			}
		}
	})
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != published {
		t.Fatalf("received %d distinct deliveries, want %d", len(seen), published)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("delivery %s received %d times", id, n)
		}
	}
}
