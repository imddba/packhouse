package api

import (
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/model"
)

func TestAuditCSVRowNeutralizesFormulas(t *testing.T) {
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	row := auditCSVRow(model.AuditEntry{
		OccurredAt: at, Actor: "=cmd", RemoteAddr: "10.0.0.1", Action: "upload", Repository: "+repo", Path: "-p", Result: "failure",
		Details: map[string]any{"request_id": "abc", "reason": "@x"},
	})
	want := []string{"2027-01-02T03:04:05Z", "'=cmd", "10.0.0.1", "upload", "'+repo", "'-p", "failure", "abc", `{"reason":"@x","request_id":"abc"}`}
	if strings.Join(row, "|") != strings.Join(want, "|") {
		t.Fatalf("row = %q", row)
	}
	if got := auditCSVRow(model.AuditEntry{OccurredAt: at, Actor: "a", Action: "login", Result: "success"}); got[7] != "" || got[8] != "" {
		t.Fatalf("row without details = %q", got)
	}
	for in, want := range map[string]string{"": "", "plain": "plain", "\tx": "'\tx", "\rx": "'\rx", "@": "'@"} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q", in, got)
		}
	}
}

func TestAuditQueryTrimsFilters(t *testing.T) {
	actor, empty := " bob ", ""
	since := time.Date(2027, 1, 1, 0, 0, 0, 0, time.FixedZone("x", 3600))
	q := auditQuery(&actor, &empty, nil, nil, &since, nil)
	if q.Actor != "bob" || q.Action != "" || q.Repository != "" || !q.Since.Equal(since) || q.Since.Location() != time.UTC || !q.Until.IsZero() {
		t.Fatalf("query = %+v", q)
	}
}
