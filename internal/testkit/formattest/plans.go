//go:build integration

package formattest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/packhouse/internal/store/sqlstore"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const (
	fillPackages     = 50000
	fillVersions     = 1
	fillFiles        = 2
	fillProxyEntries = 40000
	fillAuditEntries = 30000
	fillKeywords     = 500
	fillBatch        = 500
	largeTableRows   = 1000
	maxRowsRead      = 1000
)

var largeTables = map[string]bool{
	"package": true, "version": true, "version_details": true, "version_keyword": true, "asset": true, "directory": true, "proxy_entry": true, "cached_file": true, "audit_log": true,
}

func isLarge(rel string) bool {
	return largeTables[rel] || strings.HasPrefix(rel, "audit_log_")
}

type planScenario struct {
	path string
	name string
	run  func(t *testing.T, s *planSuite)
}

var readsMatches = map[string][]sqlstore.Driver{
	"search: substring matching many packages": {sqlstore.Postgres, sqlstore.MySQL},
	"browse: proxy directory":                  {sqlstore.MySQL},
}

var usesIndex = map[string]string{
	"search: no query, most recent first":                      "ix_package_repository_updated",
	"search: no query, most downloaded first":                  "ix_package_repository_downloads",
	"search: no query, next page":                              "ix_package_repository_updated",
	"search: no query within the proxy":                        "ix_package_repository_updated",
	"search: no query within the group, most downloaded first": "ix_package_repository_downloads",
}

var planScenarios = []planScenario{
	{"publish", "publish to hosted", func(t *testing.T, s *planSuite) { s.publish(t, s.pkg) }},
	{"publish", "portal upload through the group", func(t *testing.T, s *planSuite) { s.portalUpload(t) }},
	{"download", "hosted file", func(t *testing.T, s *planSuite) { s.get(t, s.hosted, s.fx.Main(t, s.pkg).Path) }},
	{"download", "hosted file through the group", func(t *testing.T, s *planSuite) { s.get(t, s.group, s.fx.Main(t, s.pkg).Path) }},
	{"download", "proxy file, cache fill", func(t *testing.T, s *planSuite) { s.proxyMain(t) }},
	{"download", "proxy file, cache hit", func(t *testing.T, s *planSuite) { s.proxyMain(t) }},
	{"download", "proxy file through the group", func(t *testing.T, s *planSuite) { s.proxyThroughGroup(t) }},
	{"metadata", "hosted package metadata", func(t *testing.T, s *planSuite) { s.get(t, s.hosted, s.fx.Metadata(s.pkg)) }},
	{"metadata", "group package metadata", func(t *testing.T, s *planSuite) { s.get(t, s.group, s.fx.Metadata(s.pkg)) }},
	{"metadata", "proxy package metadata", func(t *testing.T, s *planSuite) { s.proxyMetadata(t) }},
	{"browse", "hosted root directory", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/repositories/"+s.hosted+"/browse") }},
	{"browse", "hosted directory with many entries", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/repositories/"+s.hosted+"/browse?path=fill&limit=100")
	}},
	{"browse", "hosted directory, next page", func(t *testing.T, s *planSuite) { s.browseNextPage(t) }},
	{"browse", "proxy directory", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/repositories/"+s.proxy+"/browse?path=fill") }},
	{"search", "by name", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/components?q="+url.QueryEscape(s.fx.ComponentName(s.pkg)))
	}},
	{"search", "by name within the group", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/components?repository="+s.group+"&q="+url.QueryEscape(s.pkg.Name))
	}},
	{"search", "substring matching many packages", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/components?q=pkg-1") }},
	{"search", "by keyword", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/components?q=fill-kw-7") }},
	{"search", "cached packages of the proxy", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/components?repository="+s.proxy+"&q=remote-4321")
	}},
	{"search", "by name through the group with cached packages", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/components?repository="+s.group+"&q=remote-4320")
	}},
	{"index", "record cache fills", func(t *testing.T, s *planSuite) { s.indexFills(t) }},
	{"search", "no query, most recent first", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/components") }},
	{"search", "no query, most downloaded first", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/components?sort=downloads") }},
	{"search", "no query, next page", func(t *testing.T, s *planSuite) { s.searchNextPage(t) }},
	{"search", "no query within the proxy", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/components?repository="+s.proxy) }},
	{"search", "no query within the group, most downloaded first", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/components?repository="+s.group+"&sort=downloads")
	}},
	{"search", "by checksum", func(t *testing.T, s *planSuite) {
		s.api(t, "/api/v1/components?checksum="+s.fillSHA256)
	}},
	{"audit", "newest entries", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/audit") }},
	{"audit", "by actor", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/audit?actor=fill-user-7") }},
	{"audit", "by action", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/audit?action=fill-action-3") }},
	{"audit", "by repository", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/audit?repository=fill-repo-5") }},
	{"audit", "failures", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/audit?result=failure") }},
	{"audit", "time range", func(t *testing.T, s *planSuite) { s.auditRange(t) }},
	{"audit", "next page", func(t *testing.T, s *planSuite) { s.auditNextPage(t) }},
	{"audit", "CSV export of failures", func(t *testing.T, s *planSuite) { s.api(t, "/api/v1/audit/export?result=failure") }},
	{"browse", "package page", func(t *testing.T, s *planSuite) { s.api(t, fmt.Sprintf("/api/v1/components/%d", s.componentID(t))) }},
	{"browse", "version list", func(t *testing.T, s *planSuite) {
		s.api(t, fmt.Sprintf("/api/v1/components/%d/versions", s.componentID(t)))
	}},
	{"browse", "cached package page", func(t *testing.T, s *planSuite) { s.api(t, fmt.Sprintf("/api/v1/components/%d", s.cachedID)) }},
	{"browse", "cached version list", func(t *testing.T, s *planSuite) {
		s.api(t, fmt.Sprintf("/api/v1/components/%d/versions", s.cachedID))
	}},
	{"browse", "cached version page", func(t *testing.T, s *planSuite) {
		s.api(t, fmt.Sprintf("/api/v1/components/%d/versions/1.0.0", s.cachedID))
	}},
	{"browse", "version page", func(t *testing.T, s *planSuite) {
		s.api(t, fmt.Sprintf("/api/v1/components/%d/versions/%s", s.componentID(t), url.PathEscape(s.pkg.Version)))
	}},
}

type capturedQuery struct {
	sql  string
	vars []any
}

type planCollector struct {
	mu      sync.Mutex
	current string
	queries map[string][]capturedQuery
}

func (c *planCollector) record(_ context.Context, query string, vars []any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != "" {
		c.queries[c.current] = append(c.queries[c.current], capturedQuery{sql: query, vars: vars})
	}
}

func (c *planCollector) during(name string, fn func()) []capturedQuery {
	c.mu.Lock()
	c.current = name
	c.mu.Unlock()
	fn()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = ""
	return c.queries[name]
}

type planSuite struct {
	suite
	pkg        Package
	fillSHA256 string
	component  int64
	cachedID   int64
}

func Plans(t *testing.T, fx Fixture) {
	t.Helper()
	testkit.RequireOptIn(t, testkit.EnvPlans, "test-plans")
	collector := &planCollector{queries: map[string][]capturedQuery{}}
	up := testkit.NewUpstream(t)
	env := apptest.New(t, apptest.Options{Upstream: up.URL, QueryTrace: collector.record})
	admin := env.Admin(t)
	s := &planSuite{suite: suite{t: t, fx: fx, env: env, upstream: up, admin: admin, secret: admin.CreateToken("plans", []string{"read", "write"}, nil)}}
	m, ok := env.App.Formats.Module(fx.Format())
	if !ok {
		t.Fatalf("format %s is not registered", fx.Format())
	}
	s.module = m
	s.findDefaults()
	s.pkg = fx.Package("plans", "target", fx.Versions()[0])
	db := env.App.Store.DB()
	driver := env.App.Store.Driver()
	fill := newFiller(t, db, driver, env.Clock.Now())
	s.fillSHA256 = fill.hosted(s.repoID(t, s.hosted))
	s.cachedID = fill.proxy(s.repoID(t, s.proxy))
	fill.audit()
	fill.analyze()
	canary := capturedQuery{sql: "SELECT id FROM asset WHERE size > ?", vars: []any{0}}
	if driver == sqlstore.Postgres {
		canary.sql = "SELECT id FROM asset WHERE size > $1"
	}
	if problem, _ := explain(t, db, driver, canary); problem == "" {
		t.Fatal("the plan check did not notice a full scan of asset")
	}
	var failures []string
	for _, sc := range planScenarios {
		name := sc.path + ": " + sc.name
		queries := collector.during(name, func() { sc.run(t, s) })
		var used []string
		for _, q := range dedupe(queries) {
			problem, indexes := explain(t, db, driver, q)
			used = append(used, indexes...)
			if problem != "" {
				failures = append(failures, fmt.Sprintf("%s\n  query: %s\n  %s", name, oneLine(q.sql), problem))
			}
			read, detail := rowsRead(t, db, driver, q)
			if read > maxRowsRead && !slices.Contains(readsMatches[name], driver) {
				failures = append(failures, fmt.Sprintf("%s\n  query: %s\n  reads %d rows of a large table, more than %d: %s", name, oneLine(q.sql), read, maxRowsRead, detail))
			}
			if explainable(q.sql) {
				t.Logf("plan | %s | %s | %d | %s", name, strings.Join(indexes, ", "), read, oneLine(q.sql))
			}
		}
		if want := usesIndex[name]; want != "" && !slices.Contains(used, want) {
			failures = append(failures, fmt.Sprintf("%s\n  does not use %s: %s", name, want, strings.Join(used, ", ")))
		}
		t.Logf("%s: %d queries", name, len(queries))
	}
	if len(failures) > 0 {
		t.Fatalf("%d request path queries scan a large table:\n%s", len(failures), strings.Join(failures, "\n"))
	}
}

func (s *planSuite) repoID(t *testing.T, name string) int64 {
	t.Helper()
	repo, err := s.env.App.Store.GetRepository(t.Context(), name)
	if err != nil {
		t.Fatalf("repository %s: %v", name, err)
	}
	return repo.ID
}

func (s *planSuite) get(t *testing.T, repo, path string) {
	t.Helper()
	if r := s.repo(t, http.MethodGet, repo, path, nil); r.status != http.StatusOK {
		t.Fatalf("GET %s/%s: status %d %s", repo, path, r.status, r.body)
	}
}

func (s *planSuite) api(t *testing.T, path string) {
	t.Helper()
	if status, body := s.admin.Get(path); status != http.StatusOK {
		t.Fatalf("GET %s: status %d %s", path, status, body)
	}
}

func (s *planSuite) upstreamPackage(t *testing.T) Package {
	t.Helper()
	p := s.fx.Package("upstream", "proxied", s.fx.Versions()[0])
	files := s.fx.Publish(t, p)
	if up, ok := s.fx.(UpstreamFiles); ok {
		files = up.UpstreamFiles(t, p)
	}
	for _, f := range append(files, s.fx.Main(t, p)) {
		s.upstream.PutWithSHA1(f.Path, f.Body)
	}
	return p
}

func (s *planSuite) proxyMain(t *testing.T) {
	t.Helper()
	s.get(t, s.proxy, s.fx.Main(t, s.upstreamPackage(t)).Path)
}

func (s *planSuite) proxyThroughGroup(t *testing.T) {
	t.Helper()
	s.get(t, s.group, s.fx.Main(t, s.upstreamPackage(t)).Path)
}

func (s *planSuite) proxyMetadata(t *testing.T) {
	t.Helper()
	path := s.fx.Metadata(s.upstreamPackage(t))
	if r := s.repo(t, http.MethodGet, s.proxy, path, nil); r.status != http.StatusOK && r.status != http.StatusNotFound {
		t.Fatalf("GET %s/%s: status %d %s", s.proxy, path, r.status, r.body)
	}
}

func (s *planSuite) indexFills(t *testing.T) {
	t.Helper()
	p := s.fx.Package("upstream", "indexed", s.fx.Versions()[0])
	files := s.fx.Publish(t, p)
	if up, ok := s.fx.(UpstreamFiles); ok {
		files = up.UpstreamFiles(t, p)
	}
	for _, f := range append(files, s.fx.Main(t, p)) {
		s.upstream.PutWithSHA1(f.Path, f.Body)
	}
	s.get(t, s.proxy, s.fx.Main(t, p).Path)
	res, err := s.env.App.Jobs.FlushCacheFills(t.Context())
	if err != nil || res.Indexed == 0 {
		t.Fatalf("index cache fills: %+v %v", res, err)
	}
}

func (s *planSuite) browseNextPage(t *testing.T) {
	t.Helper()
	var page struct {
		NextCursor string `json:"next_cursor"`
	}
	if status := s.admin.JSON(http.MethodGet, "/api/v1/repositories/"+s.hosted+"/browse?path=fill&limit=50", nil, &page); status != http.StatusOK || page.NextCursor == "" {
		t.Fatalf("browse first page: status %d %+v", status, page)
	}
	s.api(t, "/api/v1/repositories/"+s.hosted+"/browse?path=fill&limit=50&cursor="+url.QueryEscape(page.NextCursor))
}

func (s *planSuite) searchNextPage(t *testing.T) {
	t.Helper()
	var page struct {
		NextCursor string `json:"next_cursor"`
	}
	if status := s.admin.JSON(http.MethodGet, "/api/v1/components?limit=50", nil, &page); status != http.StatusOK || page.NextCursor == "" {
		t.Fatalf("search first page: status %d %+v", status, page)
	}
	s.api(t, "/api/v1/components?limit=50&cursor="+url.QueryEscape(page.NextCursor))
}

func (s *planSuite) auditRange(t *testing.T) {
	t.Helper()
	now := s.env.Clock.Now()
	since := url.QueryEscape(now.Add(-50 * time.Hour).Format(time.RFC3339))
	until := url.QueryEscape(now.Add(-48 * time.Hour).Format(time.RFC3339))
	s.api(t, "/api/v1/audit?since="+since+"&until="+until)
}

func (s *planSuite) auditNextPage(t *testing.T) {
	t.Helper()
	var page struct {
		NextCursor string `json:"next_cursor"`
	}
	if status := s.admin.JSON(http.MethodGet, "/api/v1/audit?action=fill-action-3&limit=100", nil, &page); status != http.StatusOK || page.NextCursor == "" {
		t.Fatalf("audit first page: status %d %+v", status, page)
	}
	s.api(t, "/api/v1/audit?action=fill-action-3&limit=100&cursor="+url.QueryEscape(page.NextCursor))
}

func (s *planSuite) componentID(t *testing.T) int64 {
	t.Helper()
	if s.component != 0 {
		return s.component
	}
	var page struct {
		Items []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	name := s.fx.ComponentName(s.pkg)
	if status := s.admin.JSON(http.MethodGet, "/api/v1/components?repository="+s.hosted+"&q="+url.QueryEscape(name), nil, &page); status != http.StatusOK {
		t.Fatalf("search %s: status %d", name, status)
	}
	for _, it := range page.Items {
		if it.Name == name {
			s.component = it.ID
			return it.ID
		}
	}
	t.Fatalf("component %s not found: %+v", name, page.Items)
	return 0
}

func dedupe(qs []capturedQuery) []capturedQuery {
	seen := map[string]bool{}
	var out []capturedQuery
	for _, q := range qs {
		if seen[q.sql] {
			continue
		}
		seen[q.sql] = true
		out = append(out, q)
	}
	return out
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func explainable(query string) bool {
	head := strings.ToUpper(strings.TrimSpace(query))
	for _, p := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "WITH"} {
		if strings.HasPrefix(head, p) {
			return !strings.Contains(head, "INFORMATION_SCHEMA") && !strings.HasPrefix(head, "SELECT @@")
		}
	}
	return false
}

func explain(t *testing.T, db *sql.DB, driver sqlstore.Driver, q capturedQuery) (string, []string) {
	t.Helper()
	if !explainable(q.sql) {
		return "", nil
	}
	prefix := "EXPLAIN (FORMAT JSON) "
	if driver == sqlstore.MySQL {
		prefix = "EXPLAIN FORMAT=JSON "
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "explain failed: " + err.Error(), nil
	}
	defer func() { _ = tx.Rollback() }()
	if driver == sqlstore.Postgres {
		if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			return "explain failed: " + err.Error(), nil
		}
	}
	var raw string
	if err := tx.QueryRowContext(ctx, prefix+q.sql, q.vars...).Scan(&raw); err != nil {
		return "explain failed: " + err.Error(), nil
	}
	var plan any
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return "unreadable plan: " + err.Error(), nil
	}
	var scans []string
	if driver == sqlstore.MySQL {
		mysqlScans(plan, &scans)
	} else {
		postgresScans(plan, false, &scans)
	}
	indexes := map[string]bool{}
	indexesIn(plan, indexes)
	names := make([]string, 0, len(indexes))
	for n := range indexes {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(scans) == 0 {
		return "", names
	}
	sort.Strings(scans)
	return "full scan: " + strings.Join(scans, "; "), names
}

var mysqlActual = regexp.MustCompile(`-> (.+?) \(.*actual time=\S+ rows=([0-9.e+]+) loops=([0-9]+)\)`)

func rowsRead(t *testing.T, db *sql.DB, driver sqlstore.Driver, q capturedQuery) (int, string) {
	t.Helper()
	head := strings.ToUpper(strings.TrimSpace(q.sql))
	if !strings.HasPrefix(head, "SELECT") || !explainable(q.sql) {
		return 0, ""
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if driver == sqlstore.MySQL {
		rows, err := tx.QueryContext(ctx, "EXPLAIN ANALYZE "+q.sql, q.vars...)
		if err != nil {
			t.Fatalf("explain analyze %s: %v", oneLine(q.sql), err)
		}
		defer func() { _ = rows.Close() }()
		most, detail := 0, ""
		for rows.Next() {
			var tree string
			if err := rows.Scan(&tree); err != nil {
				t.Fatalf("scan explain analyze: %v", err)
			}
			for _, m := range mysqlActual.FindAllStringSubmatch(tree, -1) {
				if !strings.Contains(m[1], " on ") || strings.Contains(m[1], "<temporary>") || strings.Contains(m[1], "<derived") {
					continue
				}
				r, _ := strconv.ParseFloat(m[2], 64)
				loops, _ := strconv.Atoi(m[3])
				if n := int(r * float64(loops)); n > most {
					most, detail = n, m[1]
				}
			}
		}
		return most, detail
	}
	if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatalf("disable sequential scans: %v", err)
	}
	var raw string
	if err := tx.QueryRowContext(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+q.sql, q.vars...).Scan(&raw); err != nil {
		t.Fatalf("explain analyze %s: %v", oneLine(q.sql), err)
	}
	var plan any
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		t.Fatalf("explain analyze: %v", err)
	}
	most, detail := 0, ""
	postgresRead(plan, &most, &detail)
	return most, detail
}

func postgresRead(node any, most *int, detail *string) {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			postgresRead(v, most, detail)
		}
	case map[string]any:
		rel, _ := n["Relation Name"].(string)
		if isLarge(rel) {
			rows, _ := n["Actual Rows"].(float64)
			removed, _ := n["Rows Removed by Filter"].(float64)
			recheck, _ := n["Rows Removed by Index Recheck"].(float64)
			loops, _ := n["Actual Loops"].(float64)
			if read := int((rows + removed + recheck) * loops); read > *most {
				kind, _ := n["Node Type"].(string)
				*most, *detail = read, kind+" on "+rel
			}
		}
		for _, v := range n {
			postgresRead(v, most, detail)
		}
	}
}

func indexesIn(node any, out map[string]bool) {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			indexesIn(v, out)
		}
	case map[string]any:
		for _, k := range []string{"Index Name", "key"} {
			if name, ok := n[k].(string); ok {
				out[name] = true
			}
		}
		for _, v := range n {
			indexesIn(v, out)
		}
	}
}

func postgresScans(node any, limited bool, out *[]string) {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			postgresScans(v, limited, out)
		}
	case map[string]any:
		kind, _ := n["Node Type"].(string)
		rel, _ := n["Relation Name"].(string)
		_, cond := n["Index Cond"]
		switch {
		case kind == "Limit":
			limited = true
		case !isLarge(rel):
		case kind == "Seq Scan":
			*out = append(*out, "Seq Scan on "+rel)
		case strings.HasSuffix(kind, "Index Scan") && !cond && !limited:
			*out = append(*out, kind+" without a condition on "+rel)
		}
		for _, v := range n {
			postgresScans(v, limited, out)
		}
	}
}

func mysqlScans(node any, out *[]string) {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			mysqlScans(v, out)
		}
	case map[string]any:
		access, _ := n["access_type"].(string)
		rows, _ := n["rows_examined_per_scan"].(float64)
		if (access == "ALL" || access == "index") && rows >= largeTableRows {
			name, _ := n["table_name"].(string)
			*out = append(*out, fmt.Sprintf("%s access on %s examining %.0f rows", access, name, rows))
		}
		for _, v := range n {
			mysqlScans(v, out)
		}
	}
}

type filler struct {
	t      *testing.T
	db     *sql.DB
	driver sqlstore.Driver
	now    time.Time
}

func newFiller(t *testing.T, db *sql.DB, driver sqlstore.Driver, now time.Time) *filler {
	return &filler{t: t, db: db, driver: driver, now: now}
}

func hashOf(p string) []byte {
	sum := sha256.Sum256([]byte(p))
	return sum[:]
}

func parentOf(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func (f *filler) insert(table string, cols []string, rows [][]any) {
	f.t.Helper()
	for start := 0; start < len(rows); start += fillBatch {
		end := min(start+fillBatch, len(rows))
		var b strings.Builder
		args := make([]any, 0, (end-start)*len(cols))
		fmt.Fprintf(&b, "INSERT INTO %s (%s) VALUES ", table, strings.Join(cols, ", "))
		n := 0
		for i, row := range rows[start:end] {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("(")
			for j := range row {
				if j > 0 {
					b.WriteString(", ")
				}
				n++
				if f.driver == sqlstore.MySQL {
					b.WriteString("?")
				} else {
					fmt.Fprintf(&b, "$%d", n)
				}
			}
			b.WriteString(")")
			args = append(args, row...)
		}
		if _, err := f.db.ExecContext(f.t.Context(), b.String(), args...); err != nil {
			f.t.Fatalf("fill %s: %v", table, err)
		}
	}
}

func (f *filler) ids(query string, args ...any) []int64 {
	f.t.Helper()
	if f.driver != sqlstore.MySQL {
		for i := 1; strings.Contains(query, "?"); i++ {
			query = strings.Replace(query, "?", fmt.Sprintf("$%d", i), 1)
		}
	}
	rows, err := f.db.QueryContext(f.t.Context(), query, args...)
	if err != nil {
		f.t.Fatalf("read ids: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			f.t.Fatalf("scan id: %v", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("read ids: %v", err)
	}
	return out
}

func (f *filler) directory(repoID int64, seen map[string]bool, rows *[][]any, dir string) {
	for dir != "" && !seen[dir] {
		seen[dir] = true
		*rows = append(*rows, []any{repoID, hashOf(dir), hashOf(parentOf(dir)), dir, dir[strings.LastIndex(dir, "/")+1:], f.now, f.now})
		dir = parentOf(dir)
	}
}

func (f *filler) hosted(repoID int64) string {
	f.t.Helper()
	pkgs := make([][]any, 0, fillPackages)
	for i := 0; i < fillPackages; i++ {
		name := fmt.Sprintf("fill/pkg-%d", i)
		pkgs = append(pkgs, []any{repoID, name, name, "fill", int64(fillVersions), f.now.Add(-time.Duration(i) * time.Second), f.now, int64(i % 97)})
	}
	f.insert("package", []string{"repository_id", "name", "name_lower", "namespace", "revision", "created_at", "updated_at", "download_count"}, pkgs)
	pkgIDs := f.ids("SELECT id FROM package WHERE repository_id = ? AND namespace = 'fill' ORDER BY id", repoID)
	versions := make([][]any, 0, len(pkgIDs)*fillVersions)
	for _, id := range pkgIDs {
		for v := 0; v < fillVersions; v++ {
			versions = append(versions, []any{id, fmt.Sprintf("1.%d.0", v), "normal", "fill", f.now, f.now, f.now})
		}
	}
	f.insert("version", []string{"package_id", "version", "status", "published_by", "published_at", "created_at", "updated_at"}, versions)
	versionIDs := f.ids("SELECT v.id FROM version v JOIN package p ON p.id = v.package_id WHERE p.repository_id = ? AND p.namespace = 'fill' ORDER BY v.id", repoID)
	details := make([][]any, 0, len(versionIDs))
	for _, id := range versionIDs {
		details = append(details, []any{id, "filler package", "", "", "", "", false, "{}", f.now})
	}
	f.insert("version_details", []string{"version_id", "description", "license", "homepage", "repository_url", "readme_html", "readme_truncated", "extra", "updated_at"}, details)
	keywords := make([][]any, 0, len(versionIDs))
	for i, id := range versionIDs {
		keywords = append(keywords, []any{id, fmt.Sprintf("fill-kw-%d", i%fillKeywords), pkgIDs[i/fillVersions]})
	}
	f.insert("version_keyword", []string{"version_id", "keyword", "package_id"}, keywords)
	var assets, dirs [][]any
	seen := map[string]bool{}
	sha := strings.Repeat("ab", 32)
	for i, vid := range versionIDs {
		pkgIndex := i / fillVersions
		dir := fmt.Sprintf("fill/pkg-%d/1.%d.0", pkgIndex, i%fillVersions)
		f.directory(repoID, seen, &dirs, dir)
		for j := 0; j < fillFiles; j++ {
			p := fmt.Sprintf("%s/file-%d.bin", dir, j)
			sum := fmt.Sprintf("%064x", i*fillFiles+j)
			assets = append(assets, []any{repoID, p, hashOf(p), hashOf(dir), fmt.Sprintf("file-%d.bin", j), int64(100), sum, "", pkgIDs[pkgIndex], vid, "visible", f.now, f.now})
		}
	}
	assets[0][6] = sha
	f.insert("asset", []string{"repository_id", "path", "path_hash", "parent_hash", "name", "size", "sha256", "sha1", "package_id", "version_id", "status", "created_at", "updated_at"}, assets)
	f.insert("directory", []string{"repository_id", "path_hash", "parent_hash", "path", "name", "created_at", "updated_at"}, dirs)
	return sha
}

func (f *filler) proxy(repoID int64) int64 {
	f.t.Helper()
	entries := make([][]any, 0, fillProxyEntries)
	for i := 0; i < fillProxyEntries; i++ {
		p := fmt.Sprintf("fill/remote-%d/file-%d.bin", i/4, i%4)
		entries = append(entries, []any{repoID, p, hashOf(p), false, int64(100), fmt.Sprintf("%064x", i), f.now, f.now, f.now, f.now})
	}
	f.insert("proxy_entry", []string{"repository_id", "path", "path_hash", "mutable", "size", "sha256", "fetched_at", "last_downloaded_at", "created_at", "updated_at"}, entries)
	pkgs := make([][]any, 0, fillProxyEntries/4)
	for i := 0; i < fillProxyEntries/4; i++ {
		name := fmt.Sprintf("fill/remote-%d", i)
		pkgs = append(pkgs, []any{repoID, name, name, "fill", int64(1), f.now.Add(-time.Duration(i) * time.Second), f.now, int64(i % 89)})
	}
	f.insert("package", []string{"repository_id", "name", "name_lower", "namespace", "revision", "created_at", "updated_at", "download_count"}, pkgs)
	pkgIDs := f.ids("SELECT id FROM package WHERE repository_id = ? ORDER BY id", repoID)
	versions := make([][]any, 0, len(pkgIDs))
	for _, id := range pkgIDs {
		versions = append(versions, []any{id, "1.0.0", "normal", "proxy-cache", f.now, f.now, f.now})
	}
	f.insert("version", []string{"package_id", "version", "status", "published_by", "published_at", "created_at", "updated_at"}, versions)
	versionIDs := f.ids("SELECT v.id FROM version v JOIN package p ON p.id = v.package_id WHERE p.repository_id = ? ORDER BY v.id", repoID)
	entryIDs := f.ids("SELECT id FROM proxy_entry WHERE repository_id = ? ORDER BY id", repoID)
	links := make([][]any, 0, len(entryIDs))
	for i, id := range entryIDs {
		links = append(links, []any{repoID, id, pkgIDs[i/4], versionIDs[i/4]})
	}
	f.insert("cached_file", []string{"repository_id", "entry_id", "package_id", "version_id"}, links)
	return pkgIDs[7]
}

func (f *filler) audit() {
	f.t.Helper()
	rows := make([][]any, 0, fillAuditEntries)
	for i := 0; i < fillAuditEntries; i++ {
		result := "success"
		if i%300 == 0 {
			result = "failure"
		}
		rows = append(rows, []any{
			f.now.Add(-time.Duration(i) * time.Minute), fmt.Sprintf("fill-user-%d", i%400), fmt.Sprintf("fill-action-%d", i%100),
			fmt.Sprintf("fill-repo-%d", i%200), fmt.Sprintf("fill/pkg-%d", i), result, "{}",
		})
	}
	f.insert("audit_log", []string{"occurred_at", "actor", "action", "repository", "path", "result", "details"}, rows)
}

func (f *filler) analyze() {
	f.t.Helper()
	stmt := "ANALYZE"
	if f.driver == sqlstore.MySQL {
		names := make([]string, 0, len(largeTables))
		for n := range largeTables {
			names = append(names, n)
		}
		sort.Strings(names)
		stmt = "ANALYZE TABLE " + strings.Join(names, ", ")
	}
	rows, err := f.db.QueryContext(f.t.Context(), stmt)
	if err != nil {
		f.t.Fatalf("analyze: %v", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
	}
}
