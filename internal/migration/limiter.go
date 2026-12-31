package migration

import (
	"context"
	"io"
	"time"

	"example.com/packhouse/internal/clock"
)

const maxBurst = time.Second

type limiter struct {
	clock          clock.Clock
	bytesPerSecond int64
	filesPerSecond int
	byteStart      time.Time
	fileStart      time.Time
	bytes          int64
	files          int64
}

func newLimiter(c clock.Clock, bytesPerSecond int64, filesPerSecond int) *limiter {
	now := c.Now()
	return &limiter{clock: c, bytesPerSecond: bytesPerSecond, filesPerSecond: filesPerSecond, byteStart: now, fileStart: now}
}

func pace(ctx context.Context, c clock.Clock, start *time.Time, done int64, perSecond float64) error {
	due := start.Add(time.Duration(float64(done) / perSecond * float64(time.Second)))
	now := c.Now()
	if lag := now.Sub(due); lag > maxBurst {
		*start = start.Add(lag - maxBurst)
		return nil
	}
	if due.After(now) {
		return c.Sleep(ctx, due.Sub(now))
	}
	return nil
}

func (l *limiter) file(ctx context.Context) error {
	if l.filesPerSecond <= 0 {
		return nil
	}
	err := pace(ctx, l.clock, &l.fileStart, l.files, float64(l.filesPerSecond))
	l.files++
	return err
}

func (l *limiter) reader(ctx context.Context, r io.Reader) io.Reader {
	if l.bytesPerSecond <= 0 {
		return r
	}
	return &limitedReader{ctx: ctx, l: l, r: r}
}

type limitedReader struct {
	ctx context.Context
	l   *limiter
	r   io.Reader
}

func (lr *limitedReader) Read(p []byte) (int, error) {
	if max := int(lr.l.bytesPerSecond); len(p) > max && max > 0 {
		p = p[:max]
	}
	n, err := lr.r.Read(p)
	if n > 0 {
		lr.l.bytes += int64(n)
		if perr := pace(lr.ctx, lr.l.clock, &lr.l.byteStart, lr.l.bytes, float64(lr.l.bytesPerSecond)); perr != nil {
			return n, perr
		}
	}
	return n, err
}
