//go:build integration

package maven_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"example.com/packhouse/internal/adapter/maven"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit/apptest"
)

var adminPrincipal = engine.Principal{Username: "admin", Admin: true}

func uploadAdapter(t *testing.T, f *fixture) (*maven.Adapter, func(string) engine.Repository) {
	t.Helper()
	a := maven.New(f.env.App.Engine, f.env.App.Repos, f.env.App.Authz, slog.New(slog.NewTextHandler(io.Discard, nil)))
	repo := func(name string) engine.Repository {
		r, err := f.env.App.Repos.Get(context.Background(), name)
		if err != nil {
			t.Fatalf("repo %s: %v", name, err)
		}
		return r
	}
	return a, repo
}

func expectCode(t *testing.T, what string, err error, code apperr.Code) {
	t.Helper()
	if !apperr.Is(err, code) {
		t.Fatalf("%s: err = %v, want %s", what, err, code)
	}
}

func TestPortalUploadGeneratesPOMThroughGroupWriteMember(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, repo := uploadAdapter(t, f)
	ctx := context.Background()
	s, err := a.BeginUpload(ctx, repo("maven-public"), adminPrincipal, maven.UploadCoordinates{
		GroupID: "org.example", ArtifactID: "portal", Version: "2.0", Packaging: "war", GeneratePOM: true,
	})
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if s.Target().Name != "maven-releases" {
		t.Errorf("target = %s", s.Target().Name)
	}
	war, err := s.Add(ctx, "", ".war", strings.NewReader("war-bytes"))
	if err != nil {
		t.Fatalf("Add war: %v", err)
	}
	if war.Path != "org/example/portal/2.0/portal-2.0.war" || war.Size != int64(len("war-bytes")) {
		t.Errorf("war asset = %+v", war)
	}
	if _, err := s.Add(ctx, " sources ", "jar", strings.NewReader("src")); err != nil {
		t.Fatalf("Add sources: %v", err)
	}
	_, err = s.Add(ctx, "", "", strings.NewReader("x"))
	expectCode(t, "missing extension", err, apperr.Invalid)
	_, err = s.Add(ctx, "", "tar/gz", strings.NewReader("x"))
	expectCode(t, "extension with slash", err, apperr.Invalid)
	_, err = s.Add(ctx, "bad classifier", "jar", strings.NewReader("x"))
	expectCode(t, "invalid classifier", err, apperr.Invalid)
	_, err = s.Add(ctx, "", "war", strings.NewReader("x"))
	expectCode(t, "duplicate file", err, apperr.Invalid)
	_, err = s.Add(ctx, "", "ja r", strings.NewReader("x"))
	expectCode(t, "extension outside layout", err, apperr.Invalid)

	assets, err := s.Finish(ctx)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if len(assets) != 3 || assets[2].Path != "org/example/portal/2.0/portal-2.0.pom" {
		t.Fatalf("assets = %+v", assets)
	}
	pom := f.anon.mustGet("maven-releases/org/example/portal/2.0/portal-2.0.pom")
	apptest.Contains(t, pom.body, "<packaging>war</packaging>")
	meta := f.anon.mustGet("maven-public/org/example/portal/maven-metadata.xml")
	apptest.Contains(t, meta.body, "<release>2.0</release>")

	again, err := a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "portal", Version: "2.0"})
	if err != nil {
		t.Fatalf("second BeginUpload: %v", err)
	}
	_, err = again.Add(ctx, "", "war", strings.NewReader("other"))
	expectCode(t, "redeploy through portal", err, apperr.Conflict)
	_, err = again.Finish(ctx)
	expectCode(t, "finish with no files", err, apperr.Invalid)
}

func TestPortalUploadKeepsProvidedPOMAndDefaultsPackaging(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, repo := uploadAdapter(t, f)
	ctx := context.Background()
	s, err := a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "own", Version: "1.0", GeneratePOM: true})
	if err != nil {
		t.Fatal(err)
	}
	custom := pomFor("org.example", "own", "1.0")
	if _, err := s.Add(ctx, "", "pom", strings.NewReader(string(custom))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, "", "jar", strings.NewReader("jar")); err != nil {
		t.Fatal(err)
	}
	assets, err := s.Finish(ctx)
	if err != nil || len(assets) != 2 {
		t.Fatalf("Finish = %+v %v", assets, err)
	}
	if r := f.anon.mustGet("maven-releases/org/example/own/1.0/own-1.0.pom"); string(r.body) != string(custom) {
		t.Errorf("provided POM replaced: %q", r.body)
	}

	gen, err := a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "gen", Version: "1.0", GeneratePOM: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gen.Add(ctx, "", "jar", strings.NewReader("jar")); err != nil {
		t.Fatal(err)
	}
	if _, err := gen.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	apptest.Contains(t, f.anon.mustGet("maven-releases/org/example/gen/1.0/gen-1.0.pom").body, "<packaging>jar</packaging>")

	noPom, err := a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "bare", Version: "1.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noPom.Add(ctx, "", "zip", strings.NewReader("zip")); err != nil {
		t.Fatal(err)
	}
	if assets, err := noPom.Finish(ctx); err != nil || len(assets) != 1 {
		t.Fatalf("Finish without POM = %+v %v", assets, err)
	}
	expectStatus(t, "no POM generated", f.anon.get("maven-releases/org/example/bare/1.0/bare-1.0.pom").status, 404)
}

func TestPortalUploadReportsGeneratedPOMConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, repo := uploadAdapter(t, f)
	ctx := context.Background()
	coords := maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "clash", Version: "1.0", GeneratePOM: true}
	first, err := a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, coords)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Add(ctx, "", "jar", strings.NewReader("jar")); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	second, err := a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, coords)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.Add(ctx, "tests", "jar", strings.NewReader("tests")); err != nil {
		t.Fatal(err)
	}
	assets, err := second.Finish(ctx)
	expectCode(t, "generated POM already exists", err, apperr.Conflict)
	if len(assets) != 1 {
		t.Errorf("assets returned with error = %+v", assets)
	}
}

func TestPortalUploadRejectsBadRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, repo := uploadAdapter(t, f)
	ctx := context.Background()
	ok := maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "lib", Version: "1.0"}
	_, err := a.BeginUpload(ctx, repo("maven-central"), adminPrincipal, ok)
	expectCode(t, "proxy target", err, apperr.MethodNotAllowed)
	_, err = a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, maven.UploadCoordinates{GroupID: "org.example", ArtifactID: "lib", Version: "1.0-SNAPSHOT"})
	expectCode(t, "snapshot version", err, apperr.Invalid)
	_, err = a.BeginUpload(ctx, repo("maven-snapshots"), adminPrincipal, ok)
	expectCode(t, "release into snapshot repository", err, apperr.Invalid)
	_, err = a.BeginUpload(ctx, repo("maven-releases"), adminPrincipal, maven.UploadCoordinates{GroupID: "org example", ArtifactID: "lib", Version: "1.0"})
	expectCode(t, "invalid group", err, apperr.Invalid)
	_, err = a.BeginUpload(ctx, repo("maven-releases"), engine.Anonymous(), ok)
	expectCode(t, "anonymous", err, apperr.Unauthenticated)
	_, err = a.BeginUpload(ctx, repo("maven-releases"), engine.Principal{Username: "nobody"}, ok)
	expectCode(t, "user without grants", err, apperr.Forbidden)
}
