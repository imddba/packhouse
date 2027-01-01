package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

func TestParentAndBase(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, parent, base string
	}{
		{"", "", ""},
		{"a", "", "a"},
		{"a/", "", "a"},
		{"a/b", "a", "b"},
		{"a/b/c.jar", "a/b", "c.jar"},
		{"a/b/", "a", "b"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			t.Parallel()
			if got := parentOf(c.in); got != c.parent {
				t.Errorf("parentOf(%q) = %q, want %q", c.in, got, c.parent)
			}
			if got := baseOf(c.in); got != c.base {
				t.Errorf("baseOf(%q) = %q, want %q", c.in, got, c.base)
			}
		})
	}
}

func TestPathHashIsStableAndDistinct(t *testing.T) {
	t.Parallel()
	a, b := pathHash("a/b"), pathHash("a/b")
	if !bytes.Equal(a, b) || len(a) != 32 {
		t.Fatalf("hash not stable: %x %x", a, b)
	}
	if bytes.Equal(pathHash("a/b"), pathHash("a/c")) {
		t.Fatal("distinct paths share a hash")
	}
}

func TestCursorRoundTrip(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "a", "org/example/lib", "日本語", "123"} {
		enc := encodeCursor(s)
		if s == "" && enc != "" {
			t.Fatalf("empty cursor encoded to %q", enc)
		}
		dec, err := decodeCursor(enc)
		if err != nil || dec != s {
			t.Fatalf("round trip %q: got %q, %v", s, dec, err)
		}
	}
}

func TestDecodeCursorRejectsGarbage(t *testing.T) {
	t.Parallel()
	_, err := decodeCursor("!!not-base64!!")
	if !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("want invalid, got %v", err)
	}
}

func TestLikeEscaping(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, prefix, contains string
	}{
		{"", "%", "%%"},
		{"abc", "abc%", "%abc%"},
		{"a_b", `a!_b%`, `%a!_b%`},
		{"50%", `50!%%`, `%50!%%`},
		{`a\b`, `a\b%`, `%a\b%`},
		{"a!b", `a!!b%`, `%a!!b%`},
	}
	for _, c := range cases {
		if got := likePrefix(c.in); got != c.prefix {
			t.Errorf("likePrefix(%q) = %q, want %q", c.in, got, c.prefix)
		}
		if got := likeContains(c.in); got != c.contains {
			t.Errorf("likeContains(%q) = %q, want %q", c.in, got, c.contains)
		}
	}
}

func TestClampLimit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		n, want int
	}{
		{-1, 10},
		{0, 10},
		{1, 1},
		{50, 50},
		{100, 100},
		{101, 100},
	}
	for _, c := range cases {
		if got := clampLimit(c.n, 10, 100); got != c.want {
			t.Errorf("clampLimit(%d) = %d, want %d", c.n, got, c.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		code apperr.Code
		msg  string
	}{
		{"gorm not found", gorm.ErrRecordNotFound, apperr.NotFound, "thing not found"},
		{"sql no rows", fmt.Errorf("wrapped: %w", sql.ErrNoRows), apperr.NotFound, "thing not found"},
		{"duplicate", gorm.ErrDuplicatedKey, apperr.Conflict, "thing already exists"},
		{"foreign key", gorm.ErrForeignKeyViolated, apperr.Conflict, "thing is still referenced"},
		{"deadline", context.DeadlineExceeded, apperr.Unavailable, "database timeout"},
		{"restrict", fmt.Errorf("delete: %w", &pgconn.PgError{Code: "23001"}), apperr.Conflict, "thing is still referenced"},
		{"other pg error", &pgconn.PgError{Code: "22001"}, apperr.Internal, "internal error"},
		{"other", errors.New("boom"), apperr.Internal, "internal error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := translate(c.err, "thing")
			if apperr.CodeOf(got) != c.code || apperr.MessageOf(got) != c.msg {
				t.Fatalf("translate = %v (%s), want %s %q", got, apperr.CodeOf(got), c.code, c.msg)
			}
		})
	}
	if translate(nil, "thing") != nil {
		t.Fatal("nil error must stay nil")
	}
}

func TestRepositoryRowRejectsMalformedConfig(t *testing.T) {
	t.Parallel()
	_, err := repositoryRow{Config: []byte(`[1]`)}.toEngine(nil)
	if !apperr.Is(err, apperr.Internal) {
		t.Fatalf("want internal, got %v", err)
	}
	r, err := repositoryRow{Name: "x"}.toEngine(nil)
	if err != nil || r.Name != "x" {
		t.Fatalf("empty config: %+v %v", r, err)
	}
}

type legacyFunc func(model.Format, json.RawMessage) json.RawMessage

func (f legacyFunc) LegacySettings(format model.Format, config json.RawMessage) json.RawMessage {
	return f(format, config)
}

func TestRepositoryRowUpgradesLegacySettings(t *testing.T) {
	t.Parallel()
	var seen model.Format
	legacy := legacyFunc(func(f model.Format, config json.RawMessage) json.RawMessage {
		seen = f
		if strings.Contains(string(config), "release") {
			return json.RawMessage(`{"version_policy":"release"}`)
		}
		return nil
	})
	r, err := repositoryRow{Format: "maven", Config: []byte(`{"visibility":"public","version_policy":"release"}`)}.toEngine(legacy)
	if err != nil || seen != model.FormatMaven || string(r.Config.Settings) != `{"version_policy":"release"}` {
		t.Fatalf("legacy config: %+v %q %v", r.Config, seen, err)
	}
	seen = ""
	r, err = repositoryRow{Format: "maven", Config: []byte(`{"settings":{"version_policy":"snapshot"}}`)}.toEngine(legacy)
	if err != nil || seen != "" || string(r.Config.Settings) != `{"version_policy":"snapshot"}` {
		t.Fatalf("current config: %+v %q %v", r.Config, seen, err)
	}
}

func TestTokenRowSplitsScopes(t *testing.T) {
	t.Parallel()
	tok := tokenRow{Scopes: "read,,write", Repositories: []byte(`["a","b"]`)}.toAuth()
	if len(tok.Scopes) != 2 || tok.Scopes[0] != model.ActionRead || tok.Scopes[1] != model.ActionWrite {
		t.Fatalf("scopes: %v", tok.Scopes)
	}
	if len(tok.Repositories) != 2 {
		t.Fatalf("repositories: %v", tok.Repositories)
	}
	empty := tokenRow{}.toAuth()
	if empty.Scopes != nil || empty.Repositories != nil {
		t.Fatalf("empty token: %+v", empty)
	}
}

func TestProxyRowCopiesOptionalTimes(t *testing.T) {
	t.Parallel()
	e := proxyRow{Path: "p"}.toEngine()
	if !e.FetchedAt.IsZero() || !e.ExpiresAt.IsZero() {
		t.Fatalf("zero times expected: %+v", e)
	}
}
