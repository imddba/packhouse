package auth

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

func TestHashPasswordRoundTrip(t *testing.T) {
	t.Parallel()
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected encoding %q", h)
	}
	if !VerifyPassword(h, "correct horse battery") {
		t.Fatal("password did not verify")
	}
	if VerifyPassword(h, "wrong horse battery") {
		t.Fatal("wrong password verified")
	}
	other, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if other == h {
		t.Fatal("hashes must be salted")
	}
}

func TestVerifyPasswordRejectsMalformedEncodings(t *testing.T) {
	t.Parallel()
	good, err := HashPassword("secret-password")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(good, "$")
	join := func(mod func(p []string)) string {
		cp := append([]string(nil), parts...)
		mod(cp)
		return strings.Join(cp, "$")
	}
	cases := map[string]string{
		"empty":           "",
		"too few parts":   "$argon2id$v=19$m=1,t=1,p=1$abc",
		"wrong algorithm": join(func(p []string) { p[1] = "argon2i" }),
		"bad version":     join(func(p []string) { p[2] = "v=x" }),
		"other version":   join(func(p []string) { p[2] = "v=16" }),
		"bad params":      join(func(p []string) { p[3] = "m=a,t=b,p=c" }),
		"bad salt":        join(func(p []string) { p[4] = "!!!" }),
		"bad key":         join(func(p []string) { p[5] = "!!!" }),
		"short key":       join(func(p []string) { p[5] = base64.RawStdEncoding.EncodeToString([]byte("short")) }),
	}
	for name, enc := range cases {
		if VerifyPassword(enc, "secret-password") {
			t.Errorf("%s: malformed hash verified", name)
		}
	}
}

func TestDummyHashIsUsable(t *testing.T) {
	t.Parallel()
	if !VerifyPassword(dummyHash, "packhouse-timing-equalizer") {
		t.Fatal("dummy hash does not verify its own password")
	}
}

func TestTokenSecretShapeAndUniqueness(t *testing.T) {
	t.Parallel()
	a, err := NewTokenSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewTokenSecret()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("secrets repeat")
	}
	if !LooksLikeToken(a) || !strings.HasPrefix(a, TokenPrefix) || len(a) != len(TokenPrefix)+tokenBodyLen {
		t.Fatalf("bad secret %q", a)
	}
	for _, r := range strings.TrimPrefix(a, TokenPrefix) {
		if !strings.ContainsRune(base62Charset, r) {
			t.Fatalf("secret has non base62 character %q", r)
		}
	}
}

func TestSessionIDShape(t *testing.T) {
	t.Parallel()
	id, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != sessionIDLen || LooksLikeToken(id) {
		t.Fatalf("bad session id %q", id)
	}
}

func TestHashSecretIsSHA256(t *testing.T) {
	t.Parallel()
	a, b := HashSecret("x"), HashSecret("x")
	if len(a) != 32 || string(a) != string(b) {
		t.Fatalf("hash not deterministic sha256: %x %x", a, b)
	}
	if string(HashSecret("y")) == string(a) {
		t.Fatal("distinct inputs share a hash")
	}
}

func TestLooksLikeToken(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("a", tokenBodyLen)
	cases := map[string]bool{
		TokenPrefix + body:       true,
		TokenPrefix + body + "a": false,
		TokenPrefix + body[1:]:   false,
		"tok_" + body:            false,
		"":                       false,
		strings.Repeat("a", 44):  false,
	}
	for in, want := range cases {
		if got := LooksLikeToken(in); got != want {
			t.Errorf("LooksLikeToken(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	t.Parallel()
	if got := truncate("abcdef", 3); got != "abc" {
		t.Fatalf("truncate long = %q", got)
	}
	if got := truncate("ab", 3); got != "ab" {
		t.Fatalf("truncate short = %q", got)
	}
}

func TestIdentityFromContext(t *testing.T) {
	t.Parallel()
	if id := IdentityFrom(context.Background()); !id.Principal.Anonymous || id.User != nil {
		t.Fatalf("default identity = %+v", id)
	}
	u := &User{ID: 7, Username: "alice"}
	ctx := WithIdentity(context.Background(), Identity{Principal: engine.Principal{UserID: 7, Username: "alice"}, User: u, SessionID: "sid"})
	id := IdentityFrom(ctx)
	if id.Principal.Username != "alice" || id.User != u || id.SessionID != "sid" {
		t.Fatalf("identity = %+v", id)
	}
}

func TestImpliesActionHierarchy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		granted, wanted engine.Action
		want            bool
	}{
		{engine.ActionRead, engine.ActionRead, true},
		{engine.ActionAdmin, engine.ActionDelete, true},
		{engine.ActionWrite, engine.ActionRead, true},
		{engine.ActionDelete, engine.ActionRead, true},
		{engine.ActionRead, engine.ActionWrite, false},
		{engine.ActionWrite, engine.ActionDelete, false},
		{engine.ActionDelete, engine.ActionWrite, false},
		{engine.ActionWrite, engine.ActionAdmin, false},
	}
	for _, c := range cases {
		if got := implies(c.granted, c.wanted); got != c.want {
			t.Errorf("implies(%s, %s) = %v, want %v", c.granted, c.wanted, got, c.want)
		}
	}
}

func TestTokenAllows(t *testing.T) {
	t.Parallel()
	repo := engine.Repository{Name: "r1"}
	session := engine.Principal{Username: "u"}
	if !tokenAllows(session, repo, engine.ActionDelete) {
		t.Fatal("non token principal must pass")
	}
	tok := engine.Principal{Username: "u", ViaToken: true, TokenScopes: []engine.Action{engine.ActionWrite}}
	if tokenAllows(tok, repo, engine.ActionAdmin) {
		t.Fatal("admin action needs the write and delete scopes")
	}
	full := engine.Principal{Username: "u", ViaToken: true, TokenScopes: []engine.Action{engine.ActionWrite, engine.ActionDelete}}
	if !tokenAllows(full, repo, engine.ActionAdmin) {
		t.Fatal("write and delete scopes allow admin actions")
	}
	if !tokenAllows(tok, repo, engine.ActionWrite) || !tokenAllows(tok, repo, engine.ActionRead) {
		t.Fatal("write scope must allow write and read")
	}
	if tokenAllows(tok, repo, engine.ActionDelete) {
		t.Fatal("write scope must not allow delete")
	}
	restricted := tok
	restricted.TokenRepos = []string{"other"}
	if tokenAllows(restricted, repo, engine.ActionWrite) {
		t.Fatal("repository restriction ignored")
	}
	restricted.TokenRepos = []string{"r1"}
	if !tokenAllows(restricted, repo, engine.ActionWrite) {
		t.Fatal("listed repository rejected")
	}
	empty := engine.Principal{ViaToken: true}
	if tokenAllows(empty, repo, engine.ActionRead) {
		t.Fatal("token without scopes must not read")
	}
}

func TestDedupeActionsSorts(t *testing.T) {
	t.Parallel()
	got := dedupeActions([]engine.Action{engine.ActionWrite, engine.ActionRead, engine.ActionWrite})
	if len(got) != 2 || got[0] != engine.ActionRead || got[1] != engine.ActionWrite {
		t.Fatalf("dedupe = %v", got)
	}
}

func TestNormalizeGroups(t *testing.T) {
	t.Parallel()
	got, err := normalizeGroups([]string{" devs ", "", "ops", "devs"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "devs,ops" {
		t.Fatalf("groups = %v", got)
	}
	if _, err := normalizeGroups([]string{"bad group"}); err == nil {
		t.Fatal("invalid group accepted")
	}
	if _, err := normalizeGroups([]string{strings.Repeat("g", 129)}); err == nil {
		t.Fatal("overlong group accepted")
	}
}

func TestSubjectAndRepoMatching(t *testing.T) {
	t.Parallel()
	p := engine.Principal{Username: "alice", Groups: []string{"devs"}}
	if !subjectMatches(Grant{SubjectType: SubjectUser, Subject: "alice"}, p) {
		t.Fatal("user subject mismatch")
	}
	if !subjectMatches(Grant{SubjectType: SubjectGroup, Subject: "devs"}, p) {
		t.Fatal("group subject mismatch")
	}
	if subjectMatches(Grant{SubjectType: "role", Subject: "alice"}, p) {
		t.Fatal("unknown subject type matched")
	}
	repo := engine.Repository{Name: "r1", Format: model.FormatMaven}
	if !repoMatches(Grant{Repository: "r1"}, repo) || repoMatches(Grant{Repository: "r2"}, repo) {
		t.Fatal("repository name matching broken")
	}
	if !repoMatches(Grant{}, repo) || !repoMatches(Grant{RepositoryFormat: "maven"}, repo) || repoMatches(Grant{RepositoryFormat: "npm"}, repo) {
		t.Fatal("format matching broken")
	}
}
