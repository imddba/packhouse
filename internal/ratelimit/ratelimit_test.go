package ratelimit

import (
	"fmt"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
)

func newClock() *clock.Fake {
	return clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
}

func TestTakeAllowsBurstThenThrottles(t *testing.T) {
	t.Parallel()
	c := newClock()
	l := New(c, 3, 0)
	for i := range 3 {
		if d := l.Take("10.0.0.1"); !d.Allowed {
			t.Fatalf("attempt %d denied", i)
		}
	}
	d := l.Take("10.0.0.1")
	if d.Allowed || !d.Started {
		t.Fatalf("fourth attempt = %+v, want denied and started", d)
	}
	if d.RetryAfter != 20*time.Second {
		t.Fatalf("retry after = %v, want 20s", d.RetryAfter)
	}
	if d := l.Take("10.0.0.1"); d.Allowed || d.Started {
		t.Fatalf("fifth attempt = %+v, want denied without a new start", d)
	}
	if d := l.Take("10.0.0.2"); !d.Allowed {
		t.Fatal("other address must not be throttled")
	}
	c.Advance(20 * time.Second)
	if d := l.Take("10.0.0.1"); !d.Allowed {
		t.Fatal("token must refill after retry-after")
	}
	if d := l.Take("10.0.0.1"); d.Allowed || !d.Started {
		t.Fatalf("after recovering, the next throttle must count as a new start: %+v", d)
	}
}

func TestCheckAndRecord(t *testing.T) {
	t.Parallel()
	c := newClock()
	l := New(c, 2, 0)
	if d := l.Check("a"); !d.Allowed {
		t.Fatal("unknown key must be allowed")
	}
	if l.Len() != 0 {
		t.Fatal("check must not track unknown keys")
	}
	l.Record("a")
	if d := l.Check("a"); !d.Allowed {
		t.Fatal("one failure of two must still be allowed")
	}
	l.Record("a")
	l.Record("a")
	d := l.Check("a")
	if d.Allowed || !d.Started || d.RetryAfter != 30*time.Second {
		t.Fatalf("check after exhausting = %+v", d)
	}
	if d := l.Check("a"); d.Started {
		t.Fatal("throttle start must be reported once")
	}
	c.Advance(30 * time.Second)
	if d := l.Check("a"); !d.Allowed {
		t.Fatal("must recover after refill")
	}
}

func TestNilLimiterAllowsEverything(t *testing.T) {
	t.Parallel()
	var l *Limiter
	if New(newClock(), 0, 0) != nil {
		t.Fatal("zero limit must disable the limiter")
	}
	l.Record("a")
	if !l.Take("a").Allowed || !l.Check("a").Allowed || l.Len() != 0 {
		t.Fatal("nil limiter must allow")
	}
}

func TestIdleKeysExpire(t *testing.T) {
	t.Parallel()
	c := newClock()
	l := New(c, 60, 0)
	for i := range 100 {
		l.Take(fmt.Sprintf("10.0.%d.1", i))
	}
	if l.Len() != 100 {
		t.Fatalf("len = %d, want 100", l.Len())
	}
	c.Advance(2 * time.Minute)
	l.Take("10.9.9.9")
	if l.Len() != 1 {
		t.Fatalf("idle keys must be swept, len = %d", l.Len())
	}
}

func TestKeysAreBounded(t *testing.T) {
	t.Parallel()
	c := newClock()
	l := New(c, 5, 50)
	for i := range 500 {
		l.Take(fmt.Sprintf("key-%d", i))
		l.Take(fmt.Sprintf("key-%d", i))
	}
	if n := l.Len(); n > 50 {
		t.Fatalf("len = %d, want at most 50", n)
	}
}

func TestPerReplica(t *testing.T) {
	t.Parallel()
	cases := []struct{ limit, replicas, want int }{
		{20, 1, 20}, {20, 2, 10}, {21, 2, 11}, {1, 5, 1}, {10, 0, 10}, {0, 2, 0}, {-1, 2, 0},
	}
	for _, tc := range cases {
		if got := PerReplica(tc.limit, tc.replicas); got != tc.want {
			t.Errorf("PerReplica(%d, %d) = %d, want %d", tc.limit, tc.replicas, got, tc.want)
		}
	}
}
