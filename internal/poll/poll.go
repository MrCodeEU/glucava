// Package poll finds new Strava activities and hands them to the job queue.
package poll

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/MrCodeEU/glucava/internal/eventmsg"
	"github.com/MrCodeEU/glucava/internal/jobs"
)

// Lister returns the newest activities, newest first.
type Lister interface {
	ListRecent(ctx context.Context, limit int) ([]jobs.Activity, error)
}

// Enqueuer accepts jobs. *jobs.Queue satisfies it.
type Enqueuer interface {
	Enqueue(j jobs.Job) (bool, error)
}

// BufferSource lists done activities not yet reprocessed by the delayed
// PostBuffer pass. *store.PB satisfies it; leaving it nil disables the pass.
type BufferSource interface {
	DueForBuffer(ctx context.Context, since time.Time, limit int) ([]jobs.Activity, error)
}

// Poller checks Strava on an interval and whenever Signal fires.
//
// An activity is queued when all of these hold:
//   - it ended less than MaxAge ago (the glucose source keeps only a day),
//   - it has finished (its own end time has passed) — the description text
//     is activity-only and does not wait on the Post window; Post only
//     delays the chart photo (see jobs.Processor and BufferSource),
//   - the store has no record of it. Activities that are done, failed, pending or
//     processing are left alone; reprocess a failed one by hand.
type Poller struct {
	Lister   Lister
	Queue    Enqueuer
	Store    jobs.Store
	Signal   <-chan struct{}      // optional wake-up, e.g. from the trigger endpoint
	Interval func() time.Duration // read before every wait; default 10 minutes
	Limit    int                  // activities to fetch; default 20
	MaxAge   time.Duration        // default 24 hours
	Now      func() time.Time
	Buffer   BufferSource // optional; see BufferSource

	sessionReported bool // an expired session was reported and no poll has succeeded since

	mu sync.Mutex // serializes Once against the background loop and manual triggers
}

func (p *Poller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Once runs one poll and returns how many activities it queued. Safe to call
// from multiple goroutines (e.g. the background loop and a manual "check
// now"); calls serialize rather than race on sessionReported.
func (p *Poller) Once(ctx context.Context) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit, maxAge := p.Limit, p.MaxAge
	if limit <= 0 {
		limit = 20
	}
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}

	acts, err := p.Lister.ListRecent(ctx, limit)
	if err != nil {
		if errors.Is(err, jobs.ErrSessionExpired) && !p.sessionReported {
			p.sessionReported = true
			_ = p.Store.RecordEvent(ctx, jobs.Event{
				Type: jobs.EventSessionExpired, Severity: "error",
				Message: "polling failed: the Strava session has expired, sign in again on the Strava gateway",
				MsgKey:  eventmsg.KeyPollSession,
			})
		}
		return 0, fmt.Errorf("list activities: %w", err)
	}
	p.sessionReported = false
	set, err := p.Store.Settings(ctx)
	if err != nil {
		return 0, fmt.Errorf("load settings: %w", err)
	}

	now := p.now()
	queued := 0
	buffered := 0
	for _, a := range acts {
		end := a.End()
		if now.Sub(end) > maxAge {
			continue
		}
		if now.Before(end) {
			continue // not finished yet
		}
		prev, err := p.Store.Activity(ctx, a.StravaID)
		if err != nil {
			return queued, fmt.Errorf("look up %s: %w", a.StravaID, err)
		}
		if prev != nil {
			continue
		}
		ok, err := p.Queue.Enqueue(jobs.Job{Activity: a})
		if err != nil {
			return queued, fmt.Errorf("enqueue %s: %w", a.StravaID, err)
		}
		if ok {
			queued++
		}
	}

	if p.Buffer != nil && set.PostBuffer > 0 {
		due, err := p.Buffer.DueForBuffer(ctx, now.Add(-maxAge), 50)
		if err != nil {
			slog.Error("delayed reprocess", "err", err)
		}
		for _, a := range due {
			if now.Before(a.End().Add(set.Post + set.PostBuffer)) {
				continue // not due yet; the next poll checks again
			}
			a.BufferDone = true // set before enqueue: handle() saves whatever the job carries
			if ok, err := p.Queue.Enqueue(jobs.Job{Activity: a, Force: true}); err == nil && ok {
				buffered++
			}
		}
	}
	if buffered > 0 {
		slog.Info("queued activities for a delayed reprocess", "count", buffered)
	}
	return queued, nil
}

// Run polls until ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	for {
		if n, err := p.Once(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("poll", "err", err)
		} else {
			slog.Info("checked", "new", n)
		}

		wait := 10 * time.Minute
		if p.Interval != nil {
			if d := p.Interval(); d > 0 {
				wait = d
			}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-p.Signal:
			t.Stop()
		case <-t.C:
		}
	}
}
