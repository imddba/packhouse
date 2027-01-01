//go:build integration

package sqlstore_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
)

func TestQueryTraceSeesEveryStatementKind(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	_, dsn := testkit.Store(t, clk)
	var mu sync.Mutex
	var seen []string
	st, err := sqlstore.Open(sqlstore.Options{Driver: testkit.Driver(), DSN: dsn, Clock: clk, Trace: func(_ context.Context, sql string, _ []any) {
		mu.Lock()
		seen = append(seen, sql)
		mu.Unlock()
	}})
	testkit.NoErr(t, err, "open traced store")
	t.Cleanup(func() { _ = st.Close() })

	ctx := t.Context()
	repo := hostedRepo(t, st, "traced")
	_, err = st.GetRepository(ctx, repo.Name)
	testkit.NoErr(t, err, "get repository")
	repo.Config.Visibility = model.VisibilityPrivate
	_, err = st.UpdateRepository(ctx, repo)
	testkit.NoErr(t, err, "update repository")
	testkit.NoErr(t, st.DeleteRepository(ctx, repo.ID), "delete repository")

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"INSERT", "SELECT", "UPDATE", "DELETE"} {
		if !slices.ContainsFunc(seen, func(s string) bool { return strings.HasPrefix(strings.TrimSpace(s), want) }) {
			t.Errorf("no %s statement traced in %q", want, seen)
		}
	}
}
