package node

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"syncking/internal/config"
)

const burst = 4 << 20

type limits struct {
	mu       sync.RWMutex
	up, down *rate.Limiter
	paused   bool
	limitLAN bool
}

func newLimits() *limits {
	return &limits{up: rate.NewLimiter(rate.Inf, burst), down: rate.NewLimiter(rate.Inf, burst)}
}

func toLimit(kbps int64) rate.Limit {
	if kbps <= 0 {
		return rate.Inf
	}
	return rate.Limit(kbps * 1024)
}

func (l *limits) set(up, down int64, limitLAN bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.paused = up < 0 || down < 0
	l.up.SetLimit(toLimit(up))
	l.down.SetLimit(toLimit(down))
	l.limitLAN = limitLAN
}

var errPaused = errors.New("transfers paused by schedule")

func (l *limits) wait(ctx context.Context, lim *rate.Limiter, n int, lan bool) error {
	l.mu.RLock()
	paused, limitLAN := l.paused, l.limitLAN
	l.mu.RUnlock()
	if paused {
		return errPaused
	}
	if lan && !limitLAN {
		return nil
	}
	for n > 0 {
		c := min(n, burst)
		if err := lim.WaitN(ctx, c); err != nil {
			return err
		}
		n -= c
	}
	return nil
}

func (l *limits) waitUp(ctx context.Context, n int, lan bool) error {
	return l.wait(ctx, l.up, n, lan)
}
func (l *limits) waitDown(ctx context.Context, n int, lan bool) error {
	return l.wait(ctx, l.down, n, lan)
}

// applyLimits computes effective limits from settings and the schedule.
func (n *Node) applyLimits() {
	n.cfg.Lock()
	up, down, lan := n.cfg.UploadLimit, n.cfg.DownloadLimit, n.cfg.LimitLAN
	if n.cfg.ScheduleEnabled {
		if r := activeRule(n.cfg.Schedule, time.Now()); r != nil {
			up, down = r.Up, r.Down
		}
	}
	n.cfg.Unlock()
	n.limits.set(up, down, lan)
}

func activeRule(rules []config.ScheduleRule, t time.Time) *config.ScheduleRule {
	wd, h := int(t.Weekday()), t.Hour()
	for i := range rules {
		r := &rules[i]
		dayOK := len(r.Days) == 0
		for _, d := range r.Days {
			if d == wd {
				dayOK = true
			}
		}
		if dayOK && h >= r.FromHour && h < r.ToHour {
			return r
		}
	}
	return nil
}

// statsLoop updates transfer rates and schedule-driven limits.
func (n *Node) statsLoop(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	i := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, c := range n.allConns() {
			in, out := c.in.Load(), c.out.Load()
			c.rateIn.Store((in - c.lastIn) / 2)
			c.rateOut.Store((out - c.lastOut) / 2)
			c.lastIn, c.lastOut = in, out
		}
		i++
		if i%15 == 0 {
			n.applyLimits()
		}
	}
}
