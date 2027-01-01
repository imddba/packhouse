package migration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func fakeNexus(t *testing.T) *testkit.Nexus {
	t.Helper()
	n := testkit.NewNexus(t)
	n.RequireAuth("reader", "reader-secret", true)
	n.AddRepository(testkit.NexusRepo{Name: "maven-releases", Format: "maven2", Type: "hosted", WritePolicy: "ALLOW_ONCE", VersionPolicy: "RELEASE"})
	n.AddRepository(testkit.NexusRepo{Name: "maven-central", Format: "maven2", Type: "proxy", RemoteURL: "https://repo1.maven.org/maven2/"})
	n.AddRepository(testkit.NexusRepo{Name: "maven-public", Format: "maven2", Type: "group", Members: []string{"maven-releases", "maven-central"}})
	n.AddRepository(testkit.NexusRepo{Name: "pypi-hosted", Format: "pypi", Type: "hosted"})
	return n
}

func connect(t *testing.T, n *testkit.Nexus, pass string) *client {
	t.Helper()
	c, err := newClient(Connection{URL: n.URL + "/", Username: "reader", Password: pass}, nil, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientListsRepositoriesFromSettings(t *testing.T) {
	t.Parallel()
	n := fakeNexus(t)
	repos, err := connect(t, n, "reader-secret").Repositories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 4 {
		t.Fatalf("repos = %+v", repos)
	}
	byName := map[string]NexusRepository{}
	for _, r := range repos {
		byName[r.Name] = r
	}
	if r := byName["maven-releases"]; r.Format != "maven2" || r.WritePolicy != "ALLOW_ONCE" || !strings.Contains(string(r.Attributes), `"versionPolicy":"RELEASE"`) {
		t.Fatalf("hosted = %+v", r)
	}
	if r := byName["maven-central"]; r.RemoteURL != "https://repo1.maven.org/maven2/" {
		t.Fatalf("proxy = %+v", r)
	}
	if r := byName["maven-public"]; strings.Join(r.Members, ",") != "maven-releases,maven-central" {
		t.Fatalf("group = %+v", r)
	}
	if r := byName["pypi-hosted"]; r.Supported || r.PackhouseFormat != "" {
		t.Fatalf("the client does not decide support: %+v", r)
	}
}

func TestClientFallsBackToRepositoriesEndpoint(t *testing.T) {
	t.Parallel()
	n := fakeNexus(t)
	n.DisableSettingsAPI()
	repos, err := connect(t, n, "reader-secret").Repositories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range repos {
		if r.Name == "maven-central" && r.RemoteURL != "" {
			t.Fatalf("plain endpoint has no remote url: %+v", r)
		}
	}
	if len(repos) != 4 {
		t.Fatalf("repos = %d", len(repos))
	}
}

func TestClientErrors(t *testing.T) {
	t.Parallel()
	n := fakeNexus(t)
	ctx := context.Background()
	if _, err := connect(t, n, "wrong").Repositories(ctx); !apperr.Is(err, apperr.Forbidden) {
		t.Fatalf("bad credentials: %v", err)
	}
	c := connect(t, n, "reader-secret")
	if _, err := c.Assets(ctx, "missing", ""); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("missing repository: %v", err)
	}
	n.FailAssetListing(http.StatusInternalServerError)
	if _, err := c.Assets(ctx, "maven-releases", ""); !apperr.Is(err, apperr.BadGateway) {
		t.Fatalf("server error: %v", err)
	}
	if _, err := c.Open(ctx, "maven-releases", "nope.jar"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("missing file: %v", err)
	}
	dead, err := newClient(Connection{URL: "http://127.0.0.1:1"}, nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dead.Repositories(ctx); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("unreachable: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := dead.Repositories(cancelled); err == nil || apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("cancelled context should surface ctx error: %v", err)
	}
	for _, bad := range []string{"ftp://nexus", "nexus.example.com", "http://user:pass@nexus", "http://"} {
		if _, err := newClient(Connection{URL: bad}, nil, time.Second); !apperr.Is(err, apperr.Invalid) {
			t.Fatalf("url %q accepted: %v", bad, err)
		}
	}
}

func TestClientPagesAssetsAndDownloads(t *testing.T) {
	t.Parallel()
	n := fakeNexus(t)
	n.SetPageSize(2)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for _, p := range []string{"a/b/1/b-1.jar", "a/b/1/b-1.pom", "a/b/2/b 2.jar"} {
		n.Put("maven-releases", p, []byte("content of "+p), at)
	}
	c := connect(t, n, "reader-secret")
	ctx := context.Background()
	var paths []string
	token := ""
	pages := 0
	for {
		page, err := c.Assets(ctx, "maven-releases", token)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, a := range page.Items {
			paths = append(paths, a.Path)
			if !a.Modified().Equal(at) || a.Checksum.SHA1 == "" || a.FileSize == 0 {
				t.Fatalf("asset = %+v", a)
			}
		}
		if page.ContinuationToken == "" {
			break
		}
		token = page.ContinuationToken
	}
	if pages != 2 || len(paths) != 3 {
		t.Fatalf("pages = %d paths = %v", pages, paths)
	}
	body, err := c.Open(ctx, "maven-releases", "a/b/2/b 2.jar")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(body)
	_ = body.Close()
	if string(data) != "content of a/b/2/b 2.jar" {
		t.Fatalf("download = %q", data)
	}
}

func TestAssetModified(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a    Asset
		want time.Time
	}{
		{Asset{LastModified: "2025-01-02T03:04:05.678+00:00"}, time.Date(2025, 1, 2, 3, 4, 5, 678000000, time.UTC)},
		{Asset{LastModified: "2025-01-02T03:04:05.000+0100"}, time.Date(2025, 1, 2, 2, 4, 5, 0, time.UTC)},
		{Asset{BlobCreated: "2025-01-02T03:04:05Z"}, time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)},
		{Asset{LastModified: "garbage"}, time.Time{}},
		{Asset{}, time.Time{}},
	}
	for _, c := range cases {
		if got := c.a.Modified(); !got.Equal(c.want) {
			t.Errorf("Modified(%+v) = %v, want %v", c.a, got, c.want)
		}
	}
}

func TestLimiterPacesFilesAndBytes(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fc := clock.NewFake(start)
	ctx := context.Background()
	l := newLimiter(fc, 0, 2)
	for range 5 {
		if err := l.file(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := fc.Now().Sub(start); got != 2*time.Second {
		t.Fatalf("5 files at 2/s took %v", got)
	}
	fc2 := clock.NewFake(start)
	bl := newLimiter(fc2, 1000, 0)
	data, err := io.ReadAll(bl.reader(ctx, strings.NewReader(strings.Repeat("x", 3000))))
	if err != nil || len(data) != 3000 {
		t.Fatalf("read %d %v", len(data), err)
	}
	if got := fc2.Now().Sub(start); got != 3*time.Second {
		t.Fatalf("3000 bytes at 1000/s took %v", got)
	}
	fc2.Advance(time.Hour)
	if _, err := io.ReadAll(bl.reader(ctx, strings.NewReader("yy"))); err != nil {
		t.Fatal(err)
	}
	unlimited := newLimiter(fc2, 0, 0)
	r := strings.NewReader("z")
	if unlimited.reader(ctx, r) != io.Reader(r) || unlimited.file(ctx) != nil {
		t.Fatal("unlimited limiter should not wrap or wait")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	slow := newLimiter(clock.NewFake(start), 1, 1)
	_ = slow.file(cancelled)
	if err := slow.file(cancelled); err == nil {
		t.Fatal("cancelled wait should fail")
	}
	if _, err := io.ReadAll(slow.reader(cancelled, strings.NewReader("abc"))); err == nil {
		t.Fatal("cancelled read should fail")
	}
}

func TestJobInputValidation(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	until := since.Add(-time.Hour)
	bad := []JobInput{
		{},
		{Mode: "sync", Mappings: []Mapping{{Source: "a"}}},
		{Options: model.MigrationOptions{Conflict: "merge"}, Mappings: []Mapping{{Source: "a"}}},
		{Options: model.MigrationOptions{BytesPerSecond: -1}, Mappings: []Mapping{{Source: "a"}}},
		{Options: model.MigrationOptions{Since: &since, Until: &until}, Mappings: []Mapping{{Source: "a"}}},
		{Mappings: []Mapping{{Source: " "}}},
		{Mappings: []Mapping{{Source: "a"}, {Source: "a", Target: "b"}}},
		{Name: strings.Repeat("n", 201), Mappings: []Mapping{{Source: "a"}}},
	}
	for i, in := range bad {
		if err := in.normalize(); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("case %d accepted: %v", i, err)
		}
	}
	ok := JobInput{Name: "  run  ", Mappings: []Mapping{{Source: " maven-releases "}}}
	if err := ok.normalize(); err != nil {
		t.Fatal(err)
	}
	if ok.Name != "run" || ok.Mode != model.MigrationImport || ok.Options.Conflict != model.ConflictSkip || ok.Mappings[0].Target != "maven-releases" {
		t.Fatalf("normalized = %+v", ok)
	}
}

type fakeModule struct{}

func (fakeModule) Format() model.Format { return model.FormatMaven }

func (fakeModule) NexusFormats() []string { return []string{"maven2"} }

func (fakeModule) NexusSettings(repository json.RawMessage) json.RawMessage {
	var src struct {
		Maven struct {
			VersionPolicy string `json:"versionPolicy"`
		} `json:"maven"`
	}
	_ = json.Unmarshal(repository, &src)
	return json.RawMessage(`{"version_policy":"` + strings.ToLower(src.Maven.VersionPolicy) + `"}`)
}

func (fakeModule) NormalizeSettings(_ model.RepoType, _, in json.RawMessage) (json.RawMessage, error) {
	if strings.Contains(string(in), `""`) {
		return json.RawMessage(`{"version_policy":"mixed"}`), nil
	}
	return in, nil
}

func (fakeModule) LegacySettings(json.RawMessage) json.RawMessage { return nil }

func (fakeModule) DefaultWritePolicy(settings json.RawMessage) model.WritePolicy {
	if strings.Contains(string(settings), "snapshot") {
		return model.WriteAllowRedeploy
	}
	return ""
}

func (fakeModule) ImportKind(string) engine.ImportKind { return engine.ImportFile }

func (fakeModule) Import(context.Context, engine.ImportRequest) (engine.ImportResult, error) {
	return engine.ImportResult{}, nil
}

func TestHostedConfigFollowsNexusPolicies(t *testing.T) {
	t.Parallel()
	formats, err := format.NewRegistry(fakeModule{})
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Formats: formats})
	cases := []struct {
		write, version string
		wp             model.WritePolicy
		settings       string
	}{
		{"ALLOW_ONCE", "RELEASE", model.WriteDenyRedeploy, `{"version_policy":"release"}`},
		{"ALLOW", "SNAPSHOT", model.WriteAllowRedeploy, `{"version_policy":"snapshot"}`},
		{"", "SNAPSHOT", model.WriteAllowRedeploy, `{"version_policy":"snapshot"}`},
		{"DENY", "MIXED", model.WriteReadOnly, `{"version_policy":"mixed"}`},
		{"", "", model.WriteDenyRedeploy, `{"version_policy":"mixed"}`},
	}
	for _, c := range cases {
		attrs := json.RawMessage(`{"maven":{"versionPolicy":"` + c.version + `"}}`)
		got := s.hostedConfig(NexusRepository{PackhouseFormat: model.FormatMaven, WritePolicy: c.write, Attributes: attrs})
		if got.WritePolicy != c.wp || string(got.Settings) != c.settings || got.Visibility != model.VisibilityPublic {
			t.Errorf("%s/%s = %+v %s", c.write, c.version, got, got.Settings)
		}
	}
	other := s.hostedConfig(NexusRepository{PackhouseFormat: model.FormatGo, WritePolicy: ""})
	if other.WritePolicy != model.WriteDenyRedeploy || other.Settings != nil {
		t.Errorf("format without a module = %+v", other)
	}
	if m, ok := formats.NexusModule("maven2"); !ok || m.Format() != model.FormatMaven {
		t.Error("maven2 is mapped to maven")
	}
	if _, ok := formats.NexusModule("pypi"); ok {
		t.Error("pypi is not mapped")
	}
	if _, ok := s.importers[model.FormatMaven]; !ok {
		t.Error("importers come from the registry")
	}
}

func TestMigrationOptions(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(24 * time.Hour)
	o := model.MigrationOptions{Since: &since, Until: &until}
	if !o.InWindow(since) || o.InWindow(until) || o.InWindow(since.Add(-time.Second)) || !o.InWindow(time.Time{}) {
		t.Fatal("window")
	}
	if (Config{}).withDefaults() != (Config{Interval: 5 * time.Second, Lease: 2 * time.Minute, Timeout: time.Minute}) {
		t.Fatal("defaults")
	}
}
