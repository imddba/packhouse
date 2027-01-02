package jobs

import (
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

func TestScheduleEvery(t *testing.T) {
	t.Parallel()
	s := Schedule{Every: time.Hour}
	now := at("2026-06-01T12:30:00Z")
	if s.OnDemand() {
		t.Fatal("interval schedule is not on demand")
	}
	if got := s.DueBefore(now); !got.Equal(at("2026-06-01T11:30:00Z")) {
		t.Fatalf("due before = %s", got)
	}
	if got := s.Next(now); !got.Equal(at("2026-06-01T13:30:00Z")) {
		t.Fatalf("next = %s", got)
	}
	if s.String() != "every 1h0m0s" || s.Kind() != KindEvery {
		t.Fatalf("string = %q, kind = %q", s.String(), s.Kind())
	}
}

func TestScheduleDaily(t *testing.T) {
	t.Parallel()
	s := Schedule{Daily: true, At: 3 * time.Hour}
	cases := []struct {
		now, due, next string
	}{
		{"2026-06-01T12:00:00Z", "2026-06-01T03:00:00Z", "2026-06-02T03:00:00Z"},
		{"2026-06-01T02:59:00Z", "2026-05-31T03:00:00Z", "2026-06-01T03:00:00Z"},
		{"2026-06-01T03:00:00Z", "2026-06-01T03:00:00Z", "2026-06-02T03:00:00Z"},
	}
	for _, c := range cases {
		if got := s.DueBefore(at(c.now)); !got.Equal(at(c.due)) {
			t.Errorf("due before %s = %s, want %s", c.now, got, c.due)
		}
		if got := s.Next(at(c.now)); !got.Equal(at(c.next)) {
			t.Errorf("next after %s = %s, want %s", c.now, got, c.next)
		}
	}
	if s.String() != "daily at 03:00 UTC" {
		t.Fatalf("string = %q", s.String())
	}
}

func TestScheduleDailyInTimeZone(t *testing.T) {
	t.Parallel()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	s := Schedule{Daily: true, At: 3*time.Hour + 30*time.Minute, Loc: loc}
	if got := s.DueBefore(at("2026-06-01T20:00:00Z")); !got.Equal(at("2026-06-01T19:30:00Z")) {
		t.Fatalf("due before = %s", got)
	}
	if got := s.Next(at("2026-06-01T19:30:00Z")); !got.Equal(at("2026-06-02T19:30:00Z")) {
		t.Fatalf("next = %s", got)
	}
	if s.String() != "daily at 03:30 Asia/Shanghai" || s.Kind() != KindDaily || s.Clock() != "03:30" || s.Zone() != "Asia/Shanghai" {
		t.Fatalf("string = %q, kind = %q, clock = %q, zone = %q", s.String(), s.Kind(), s.Clock(), s.Zone())
	}
}

func TestScheduleWeekly(t *testing.T) {
	t.Parallel()
	s := Schedule{Weekly: true, Weekday: time.Sunday, At: 4 * time.Hour}
	now := at("2026-06-03T12:00:00Z")
	if got := s.DueBefore(now); !got.Equal(at("2026-05-31T04:00:00Z")) {
		t.Fatalf("due before = %s", got)
	}
	if got := s.Next(at("2026-05-31T04:00:00Z")); !got.Equal(at("2026-06-07T04:00:00Z")) {
		t.Fatalf("next = %s", got)
	}
	if got := s.Next(now); !got.Equal(at("2026-06-07T04:00:00Z")) {
		t.Fatalf("next from midweek = %s", got)
	}
	if s.String() != "weekly on Sunday at 04:00 UTC" || s.Kind() != KindWeekly || s.Zone() != "UTC" {
		t.Fatalf("string = %q, kind = %q, zone = %q", s.String(), s.Kind(), s.Zone())
	}
}

func TestScheduleOnDemand(t *testing.T) {
	t.Parallel()
	var s Schedule
	if !s.OnDemand() {
		t.Fatal("zero schedule is on demand")
	}
	if got := s.DueBefore(at("2026-06-01T12:00:00Z")); !got.Equal(onDemand) {
		t.Fatalf("due before = %s", got)
	}
	if s.Next(at("2026-06-01T12:00:00Z")) != nil {
		t.Fatal("on-demand jobs have no next run")
	}
	if s.String() != "on demand" || s.Kind() != KindOnDemand {
		t.Fatalf("string = %q, kind = %q", s.String(), s.Kind())
	}
}

func TestDefaults(t *testing.T) {
	t.Parallel()
	c := Config{}.withDefaults()
	if c.Interval != 30*time.Second || c.Lease != 2*time.Minute || c.BatchSize != 1000 {
		t.Fatalf("config defaults = %+v", c)
	}
	s := Settings{}.withDefaults()
	if s.RecycleRetention != 7*24*time.Hour || s.PendingMaxAge != 24*time.Hour || s.AuditRetention != 365*24*time.Hour ||
		s.AuditMonthsAhead != 2 || s.ExportRetention != 30*24*time.Hour || s.OrphanMinAge != 24*time.Hour ||
		s.OrphanReportLimit != 10000 || s.ScrubSampleSize != 1000 || s.PreviewLimit != 500 {
		t.Fatalf("settings defaults = %+v", s)
	}
}
