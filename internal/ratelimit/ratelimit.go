package ratelimit

import (
	"math"
	"sync"
	"time"

	"example.com/packhouse/internal/clock"
)

const (
	DefaultMaxKeys = 100000
	sweepInterval  = time.Minute
)

type Decision struct {
	Allowed    bool
	RetryAfter time.Duration
	Started    bool
}

type bucket struct {
	tokens    float64
	at        time.Time
	throttled bool
}

type Limiter struct {
	mu        sync.Mutex
	clock     clock.Clock
	perSecond float64
	burst     float64
	maxKeys   int
	buckets   map[string]*bucket
	lastSweep time.Time
}

func New(c clock.Clock, perMinute, maxKeys int) *Limiter {
	if perMinute <= 0 {
		return nil
	}
	if maxKeys <= 0 {
		maxKeys = DefaultMaxKeys
	}
	return &Limiter{
		clock: c, perSecond: float64(perMinute) / 60, burst: float64(perMinute), maxKeys: maxKeys,
		buckets: map[string]*bucket{}, lastSweep: c.Now(),
	}
}

func PerReplica(perMinute, replicas int) int {
	if perMinute <= 0 {
		return 0
	}
	if replicas < 1 {
		replicas = 1
	}
	return max(1, int(math.Ceil(float64(perMinute)/float64(replicas))))
}

func (l *Limiter) Take(key string) Decision {
	return l.decide(key, true)
}

func (l *Limiter) Check(key string) Decision {
	return l.decide(key, false)
}

func (l *Limiter) Record(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.bucket(key, l.clock.Now())
	b.tokens = max(0, b.tokens-1)
}

func (l *Limiter) Len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

func (l *Limiter) decide(key string, consume bool) Decision {
	if l == nil {
		return Decision{Allowed: true}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, tracked := l.buckets[key]; !tracked && !consume {
		return Decision{Allowed: true}
	}
	now := l.clock.Now()
	b := l.bucket(key, now)
	if b.tokens >= 1 {
		if consume {
			b.tokens--
		}
		b.throttled = false
		return Decision{Allowed: true}
	}
	started := !b.throttled
	b.throttled = true
	wait := time.Duration(math.Ceil((1 - b.tokens) / l.perSecond * float64(time.Second)))
	return Decision{RetryAfter: wait, Started: started}
}

func (l *Limiter) refill(b *bucket, now time.Time) {
	if elapsed := now.Sub(b.at); elapsed > 0 {
		b.tokens = min(l.burst, b.tokens+elapsed.Seconds()*l.perSecond)
	}
	b.at = now
}

func (l *Limiter) bucket(key string, now time.Time) *bucket {
	if b, ok := l.buckets[key]; ok {
		l.refill(b, now)
		return b
	}
	if now.Sub(l.lastSweep) >= sweepInterval || len(l.buckets) >= l.maxKeys {
		l.sweep(now)
	}
	for k := range l.buckets {
		if len(l.buckets) < l.maxKeys {
			break
		}
		delete(l.buckets, k)
	}
	b := &bucket{tokens: l.burst, at: now}
	l.buckets[key] = b
	return b
}

func (l *Limiter) sweep(now time.Time) {
	l.lastSweep = now
	for k, b := range l.buckets {
		l.refill(b, now)
		if b.tokens >= l.burst {
			delete(l.buckets, k)
		}
	}
}
