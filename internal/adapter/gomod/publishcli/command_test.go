package publishcli

import (
	"bytes"
	"context"
	"testing"
)

func TestCommandReportsErrors(t *testing.T) {
	t.Setenv("PKG_TOKEN", "")
	cmd := Command()
	if cmd.Name() != "go-publish" {
		t.Fatalf("name = %s", cmd.Name())
	}
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--repository", "http://127.0.0.1:1/repository/go-hosted/", "--dir", t.TempDir(), "--version", "v1.0.0"})
	if err := cmd.ExecuteContext(context.Background()); err == nil {
		t.Fatalf("publishing an empty directory succeeded: %s", out.String())
	}
}
