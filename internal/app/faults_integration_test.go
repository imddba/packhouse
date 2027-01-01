//go:build integration

package app_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/config"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const (
	faultQueryTimeout = 2 * time.Second
	failFastWithin    = 8 * time.Second
	publishFailWithin = 20 * time.Second
	recoverWithin     = 30 * time.Second
)

type faultEnv struct {
	*apptest.Env
	db, s3   *testkit.FaultProxy
	upstream *testkit.Upstream
	writer   *apptest.Client
	anon     *apptest.Client
	seq      atomic.Int32
}

func newFaultEnv(t *testing.T, configure func(*config.Config)) *faultEnv {
	t.Helper()
	testkit.RequireOptIn(t, testkit.EnvFaults, "test-faults")
	db := testkit.NewFaultProxy(t, testkit.DatabaseAddr(t))
	s3 := testkit.NewFaultProxy(t, testkit.S3Addr(t))
	up := testkit.NewUpstream(t)
	env := apptest.New(t, apptest.Options{Upstream: up.URL, Configure: func(c *config.Config) {
		c.Database.DSN = testkit.DSNVia(t, c.Database.DSN, db.Addr)
		c.Database.QueryTimeout = faultQueryTimeout
		c.S3.Endpoint = "http://" + s3.Addr
		c.S3.ResponseTimeout = faultQueryTimeout
		c.S3.MaxAttempts = 2
		if configure != nil {
			configure(c)
		}
	}})
	secret := env.Admin(t).CreateToken("faults", []string{"read", "write"}, nil)
	return &faultEnv{Env: env, db: db, s3: s3, upstream: up, writer: env.TokenClient(t, secret), anon: env.Client(t)}
}

func (e *faultEnv) jarPath() string {
	n := e.seq.Add(1)
	return fmt.Sprintf("/repository/maven-releases/com/acme/faults/1.%d/faults-1.%d.jar", n, n)
}

func timed[T any](fn func() T) (T, time.Duration) {
	var wall clock.Real
	start := wall.Now()
	v := fn()
	return v, wall.Now().Sub(start)
}

func expectStatus(t *testing.T, what string, within time.Duration, want []int, fn func() int) {
	t.Helper()
	status, took := timed(fn)
	if !slices.Contains(want, status) {
		t.Fatalf("%s: status %d, want one of %v (after %s)", what, status, want, took.Round(time.Millisecond))
	}
	if took > within {
		t.Fatalf("%s: answered %d after %s, want within %s", what, status, took.Round(time.Millisecond), within)
	}
}

func eventually(t *testing.T, what string, within time.Duration, cond func() bool) {
	t.Helper()
	var wall clock.Real
	deadline := wall.Now().Add(within)
	for !cond() {
		if wall.Now().After(deadline) {
			t.Fatalf("%s did not happen within %s", what, within)
		}
		_ = wall.Sleep(context.Background(), 200*time.Millisecond)
	}
}

func (e *faultEnv) ready() int {
	status, _ := e.anon.Get("/readyz")
	return status
}

func (e *faultEnv) expectRecovered(t *testing.T, published string, body []byte) {
	t.Helper()
	eventually(t, "readyz recovering without a restart", recoverWithin, func() bool { return e.ready() == http.StatusOK })
	eventually(t, "downloads recovering", recoverWithin, func() bool {
		status, got := e.anon.Get(published)
		return status == http.StatusOK && bytes.Equal(got, body)
	})
	eventually(t, "publishing recovering", recoverWithin, func() bool {
		return e.writer.Put(e.jarPath(), []byte("after recovery")) == http.StatusCreated
	})
}

type fault struct {
	name   string
	inject func(*testkit.FaultProxy)
}

var faults = []fault{
	{"refused", (*testkit.FaultProxy).Cut},
	{"unresponsive", (*testkit.FaultProxy).Hang},
}

func TestFaultDatabaseUnavailable(t *testing.T) {
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			e := newFaultEnv(t, nil)
			published, body := e.jarPath(), []byte("published before the outage")
			if status := e.writer.Put(published, body); status != http.StatusCreated {
				t.Fatalf("publish: status %d", status)
			}
			f.inject(e.db)
			expectStatus(t, "readyz", failFastWithin, []int{http.StatusServiceUnavailable}, e.ready)
			expectStatus(t, "download", failFastWithin, []int{http.StatusServiceUnavailable}, func() int {
				status, _ := e.anon.Get(published)
				return status
			})
			expectStatus(t, "publish", publishFailWithin, []int{http.StatusServiceUnavailable}, func() int {
				return e.writer.Put(e.jarPath(), []byte("during the outage"))
			})
			e.db.Restore()
			e.expectRecovered(t, published, body)
		})
	}
}

func TestFaultStorageUnavailable(t *testing.T) {
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			e := newFaultEnv(t, nil)
			published, body := e.jarPath(), []byte("published before the outage")
			if status := e.writer.Put(published, body); status != http.StatusCreated {
				t.Fatalf("publish: status %d", status)
			}
			f.inject(e.s3)
			expectStatus(t, "readyz", failFastWithin, []int{http.StatusServiceUnavailable}, e.ready)
			expectStatus(t, "download", failFastWithin, []int{http.StatusServiceUnavailable}, func() int {
				status, _ := e.anon.Get(published)
				return status
			})
			expectStatus(t, "publish", publishFailWithin, []int{http.StatusServiceUnavailable}, func() int {
				return e.writer.Put(e.jarPath(), []byte("during the outage"))
			})
			e.s3.Restore()
			e.expectRecovered(t, published, body)
		})
	}
}

func TestFaultUpstreamUnavailable(t *testing.T) {
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			e := newFaultEnv(t, nil)
			front := testkit.NewFaultProxy(t, testkit.HostOf(t, e.upstream.URL))
			repo, err := e.App.Store.GetRepository(t.Context(), "maven-central")
			testkit.NoErr(t, err, "get maven-central")
			repo.Config.Proxy.UpstreamURL = "http://" + front.Addr + "/"
			repo.Config.Proxy.ReadTimeoutSeconds = 2
			repo.Config.Proxy.ConnectTimeoutSeconds = 2
			_, err = e.App.Store.UpdateRepository(t.Context(), repo)
			testkit.NoErr(t, err, "point maven-central at the fault proxy")
			e.App.Repos.Invalidate()
			cached := "org/example/cached/1.0/cached-1.0.jar"
			content := []byte("cached before the outage")
			e.upstream.PutWithSHA1(cached, content)
			e.upstream.PutWithSHA1("org/example/missing/1.0/missing-1.0.jar", []byte("never fetched"))
			if status, got := e.anon.Get("/repository/maven-central/" + cached); status != http.StatusOK || !bytes.Equal(got, content) {
				t.Fatalf("fill the cache: status %d", status)
			}
			f.inject(front)
			for i := 0; i < 3; i++ {
				expectStatus(t, "cached file", failFastWithin, []int{http.StatusOK}, func() int {
					status, _ := e.anon.Get("/repository/maven-central/" + cached)
					return status
				})
				expectStatus(t, "cached file through the group", failFastWithin, []int{http.StatusOK}, func() int {
					status, _ := e.anon.Get("/repository/maven-public/" + cached)
					return status
				})
				expectStatus(t, "uncached file", failFastWithin, []int{http.StatusServiceUnavailable}, func() int {
					status, _ := e.anon.Get("/repository/maven-central/org/example/missing/1.0/missing-1.0.jar")
					return status
				})
			}
			expectStatus(t, "uncached file with the circuit open", time.Second, []int{http.StatusServiceUnavailable}, func() int {
				status, _ := e.anon.Get("/repository/maven-central/org/example/missing/1.0/missing-1.0.jar")
				return status
			})
			expectStatus(t, "readyz", failFastWithin, []int{http.StatusOK}, e.ready)
			front.Restore()
		})
	}
}

func TestFaultSSOUnavailable(t *testing.T) {
	testkit.RequireOptIn(t, testkit.EnvFaults, "test-faults")
	provider := testkit.NewOIDCProvider(t, clock.Real{})
	env := apptest.New(t, apptest.Options{Configure: apptest.WithOIDC(provider)})
	admin := env.Admin(t)
	secret := admin.CreateToken("sso-down", []string{"read", "write"}, nil)
	provider.Stop()
	start := env.Client(t).StartSSO("/")
	if start.Status == http.StatusFound && len(start.Location) > 0 && start.Location[0] != '/' {
		t.Fatalf("sso login redirected to the unavailable provider: %+v", start)
	}
	c := env.Client(t)
	if status := c.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": apptest.AdminUser, "password": apptest.AdminNewPass}, nil); status != http.StatusOK {
		t.Fatalf("local admin login with the provider down: status %d", status)
	}
	path := "/repository/maven-releases/com/acme/sso/1.0/sso-1.0.jar"
	if status := env.TokenClient(t, secret).Put(path, []byte("jar")); status != http.StatusCreated {
		t.Fatalf("publish with a token with the provider down: status %d", status)
	}
	if status, _ := env.TokenClient(t, secret).Get(path); status != http.StatusOK {
		t.Fatalf("download with a token with the provider down: status %d", status)
	}
}

func TestFaultReplicaStopsDuringTraffic(t *testing.T) {
	testkit.RequireOptIn(t, testkit.EnvFaults, "test-faults")
	r := newReplicas(t, nil)
	secret := r.a.Admin(t).CreateToken("traffic", []string{"read", "write"}, nil)
	published := "/repository/maven-releases/com/acme/traffic/1.0/traffic-1.0.jar"
	body := []byte("served by both replicas")
	if status := r.a.TokenClient(t, secret).Put(published, body); status != http.StatusCreated {
		t.Fatalf("publish: status %d", status)
	}
	onB := r.b.TokenClient(t, secret)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var requests atomic.Int32
	var failures []string
	var mu sync.Mutex
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				requests.Add(1)
				if status, got := onB.Get(published); status != http.StatusOK || !bytes.Equal(got, body) {
					mu.Lock()
					failures = append(failures, fmt.Sprintf("download: %d", status))
					mu.Unlock()
				}
				p := fmt.Sprintf("/repository/maven-releases/com/acme/traffic-%d/1.%d/traffic-%d-1.%d.jar", w, i, w, i)
				if status := onB.Put(p, []byte(p)); status != http.StatusCreated {
					mu.Lock()
					failures = append(failures, fmt.Sprintf("publish %s: %d", p, status))
					mu.Unlock()
				}
			}
		}()
	}
	eventually(t, "traffic on replica b", recoverWithin, func() bool { return requests.Load() > 20 })
	r.a.Server.CloseClientConnections()
	r.a.Server.Close()
	testkit.NoErr(t, r.a.App.Close(), "stop replica a")
	before := requests.Load()
	eventually(t, "traffic continuing on replica b", recoverWithin, func() bool { return requests.Load() > before+20 })
	close(stop)
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("%d requests to replica b failed while replica a stopped: %v", len(failures), failures[:min(len(failures), 5)])
	}
}
