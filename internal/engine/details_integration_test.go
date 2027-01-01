//go:build integration

package engine_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/testkit"
)

func TestRecordDetailsAndSummaries(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	repo := h.hosted(engine.WriteDenyRedeploy, nil)
	h.hosted(engine.WriteDenyRedeploy, nil)
	h.proxy("http://127.0.0.1:1/", nil)
	a := must(h.eng.Put(h.ctx, engine.PutRequest{
		Repo: repo, Path: "g/a/1.0/a-1.0.pom", Body: bytes.NewReader([]byte("<project/>")), Actor: "tester",
		Coordinates: &engine.Coordinates{Package: "g:a", Namespace: "g", Version: "1.0"},
	}))(t)

	body := must(h.eng.OpenAsset(h.ctx, repo, a))(t)
	data, _ := io.ReadAll(body)
	_ = body.Close()
	if string(data) != "<project/>" {
		t.Fatalf("opened asset = %q", data)
	}

	err := h.eng.RecordDetails(h.ctx, repo, *a.VersionID, func(context.Context) (engine.VersionDetails, error) {
		return engine.VersionDetails{Description: "  described\n", Homepage: "javascript:alert(1)", RepositoryURL: "https://git.example.com/g/a"}, nil
	})
	testkit.NoErr(t, err, "record")
	d := must(h.raw.GetVersionDetails(h.ctx, *a.VersionID))(t)
	if d.Description != "described" || d.Homepage != "" || d.RepositoryURL != "https://git.example.com/g/a" {
		t.Fatalf("normalized details = %+v", d)
	}
	boom := errors.New("boom")
	if err := h.eng.RecordDetails(h.ctx, repo, *a.VersionID, func(context.Context) (engine.VersionDetails, error) {
		return engine.VersionDetails{}, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("failed extraction = %v", err)
	}
	if d := must(h.raw.GetVersionDetails(h.ctx, *a.VersionID))(t); d.Description != "described" {
		t.Fatalf("failed extraction overwrote details: %+v", d)
	}

	testkit.NoErr(t, h.eng.SummarizeRepositories(h.ctx), "summarize")
	stats := must(h.raw.ListRepositoryStats(h.ctx))(t)
	if len(stats) != 2 || stats[repo.ID].Files != 1 || stats[repo.ID].Packages != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}
