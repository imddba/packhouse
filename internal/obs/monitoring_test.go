package obs

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

const monitoringDir = "../../deploy/monitoring"

var (
	descName      = regexp.MustCompile(`fqName: "([^"]+)"`)
	descLabels    = regexp.MustCompile(`variableLabels: \{([^}]*)\}`)
	metricRef     = regexp.MustCompile(`\b(pkg_[a-z0-9_]+|go_sql_[a-z_]+|process_[a-z_]+|go_goroutines)\b`)
	selector      = regexp.MustCompile(`\b(pkg_[a-z0-9_]+)\{([^}]*)\}`)
	matcherLabel  = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)\s*(?:=~|!~|!=|=)`)
	alertLine     = regexp.MustCompile(`(?m)^\s*- alert: (\S+)\s*$`)
	runbookLine   = regexp.MustCompile(`(?m)^\s*runbook: "([^"]+)"\s*$`)
	histogramPart = regexp.MustCompile(`_(bucket|sum|count)$`)
	scrapeLabels  = []string{"job", "instance", "service"}
)

type nopConnector struct{}

func (nopConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("no database")
}

func (nopConnector) Driver() driver.Driver {
	return nil
}

func registeredMetrics(t *testing.T) map[string][]string {
	t.Helper()
	m := NewMetrics()
	m.RegisterBreakers(func() []BreakerState { return nil })
	m.RegisterRateLimitKeys(func() float64 { return 0 })
	db := sql.OpenDB(nopConnector{})
	t.Cleanup(func() { _ = db.Close() })
	m.Registry.MustRegister(collectors.NewDBStatsCollector(db, "test"))
	names := map[string][]string{}
	collect := func(c prometheus.Collector) {
		ch := make(chan *prometheus.Desc, 64)
		go func() {
			c.Describe(ch)
			close(ch)
		}()
		for d := range ch {
			s := d.String()
			name := descName.FindStringSubmatch(s)
			if name == nil {
				continue
			}
			var labels []string
			if l := descLabels.FindStringSubmatch(s); l != nil && l[1] != "" {
				labels = strings.Split(l[1], ",")
			}
			names[name[1]] = labels
		}
	}
	v := reflect.ValueOf(m).Elem()
	for i := range v.NumField() {
		if c, ok := v.Field(i).Interface().(prometheus.Collector); ok {
			collect(c)
		}
	}
	collect(breakerCollector{states: func() []BreakerState { return nil }})
	families, err := m.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if _, ok := names[f.GetName()]; !ok {
			names[f.GetName()] = nil
		}
		for _, metric := range f.GetMetric() {
			for _, l := range metric.GetLabel() {
				names[f.GetName()] = appendUnique(names[f.GetName()], l.GetName())
			}
		}
	}
	return names
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func knownMetric(names map[string][]string, ref string) ([]string, bool) {
	if labels, ok := names[ref]; ok {
		return labels, true
	}
	base := histogramPart.ReplaceAllString(ref, "")
	labels, ok := names[base]
	if ok && strings.HasSuffix(ref, "_bucket") {
		labels = append(append([]string{}, labels...), "le")
	}
	return labels, ok
}

func problems(names map[string][]string, expr string) []string {
	var out []string
	for _, ref := range metricRef.FindAllString(expr, -1) {
		if _, ok := knownMetric(names, ref); !ok {
			out = append(out, "unknown metric "+ref)
		}
	}
	for _, sel := range selector.FindAllStringSubmatch(expr, -1) {
		labels, ok := knownMetric(names, sel[1])
		if !ok {
			continue
		}
		for _, m := range matcherLabel.FindAllStringSubmatch(sel[2], -1) {
			if !contains(labels, m[1]) && !contains(scrapeLabels, m[1]) {
				out = append(out, "metric "+sel[1]+" has no label "+m[1])
			}
		}
	}
	return out
}

func checkExpression(t *testing.T, names map[string][]string, where, expr string) {
	t.Helper()
	for _, p := range problems(names, expr) {
		t.Errorf("%s: %s", where, p)
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func TestAlertRulesReferToRegisteredMetrics(t *testing.T) {
	t.Parallel()
	names := registeredMetrics(t)
	data, err := os.ReadFile(filepath.Join(monitoringDir, "alerts.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	checkExpression(t, names, "alerts.yml", text)
	runbook, err := os.ReadFile("../../docs/ops/runbook.md")
	if err != nil {
		t.Fatal(err)
	}
	alerts := alertLine.FindAllStringSubmatch(text, -1)
	links := runbookLine.FindAllStringSubmatch(text, -1)
	if len(alerts) == 0 || len(alerts) != len(links) {
		t.Fatalf("%d alerts but %d runbook links", len(alerts), len(links))
	}
	for i, a := range alerts {
		name := a[1]
		if want := "docs/ops/runbook.md#" + strings.ToLower(name); links[i][1] != want {
			t.Errorf("alert %s links to %s, want %s", name, links[i][1], want)
		}
		if !regexp.MustCompile(`(?m)^### ` + regexp.QuoteMeta(name) + `\s*$`).Match(runbook) {
			t.Errorf("runbook has no section for alert %s", name)
		}
	}
}

type dashboardPanel struct {
	Title   string                  `json:"title"`
	Targets []struct{ Expr string } `json:"targets"`
	Panels  []dashboardPanel        `json:"panels"`
}

func TestDashboardsReferToRegisteredMetrics(t *testing.T) {
	t.Parallel()
	names := registeredMetrics(t)
	files, err := filepath.Glob(filepath.Join(monitoringDir, "grafana", "*.json"))
	if err != nil || len(files) < 5 {
		t.Fatalf("dashboards = %v, %v", files, err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			UID        string           `json:"uid"`
			Panels     []dashboardPanel `json:"panels"`
			Templating struct {
				List []struct {
					Definition string `json:"definition"`
				} `json:"list"`
			} `json:"templating"`
		}
		if err := json.Unmarshal(data, &d); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if d.UID == "" {
			t.Errorf("%s has no uid", f)
		}
		queries := 0
		var walk func(ps []dashboardPanel)
		walk = func(ps []dashboardPanel) {
			for _, p := range ps {
				for _, target := range p.Targets {
					queries++
					if metricRef.FindString(target.Expr) == "" && !strings.Contains(target.Expr, `up{job="packhouse"}`) {
						t.Errorf("%s panel %q query %q uses no Packhouse metric", filepath.Base(f), p.Title, target.Expr)
					}
					checkExpression(t, names, filepath.Base(f)+" panel "+p.Title, target.Expr)
				}
				walk(p.Panels)
			}
		}
		walk(d.Panels)
		for _, v := range d.Templating.List {
			checkExpression(t, names, filepath.Base(f)+" variable", v.Definition)
		}
		if queries == 0 {
			t.Errorf("%s has no queries", f)
		}
	}
}

func TestMonitoringCheckRejectsUnknownNames(t *testing.T) {
	t.Parallel()
	names := registeredMetrics(t)
	for _, expr := range []string{`rate(pkg_no_such_metric_total[5m])`, `pkg_job_backlog{job_name="recycle",kind="x"}`} {
		if len(problems(names, expr)) != 1 {
			t.Errorf("%s: problems = %v, want one", expr, problems(names, expr))
		}
	}
	for _, expr := range []string{`sum(rate(pkg_http_request_duration_seconds_bucket{kind="api",job="packhouse"}[5m]))`, `go_sql_open_connections`, `pkg_upstream_circuit_open{repo="x"}`} {
		if p := problems(names, expr); len(p) != 0 {
			t.Errorf("%s: problems = %v", expr, p)
		}
	}
}
