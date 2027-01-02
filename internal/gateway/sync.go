package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// Source is where activities come from; *strava.Writer satisfies it.
type Source interface {
	LogPage(ctx context.Context, page, perPage int) ([]json.RawMessage, int, error)
	Detail(ctx context.Context, id string) (*strava.Detail, error)
}

const (
	pageSize = 20
	// maxPages stops a runaway loop should Strava ever ignore the page number.
	maxPages      = 500
	keyBackfilled = "backfilled"
)

// Syncer copies activities into the store. It is deliberately slow: every read
// is a page load on the athlete's own account.
type Syncer struct {
	Source  Source
	Store   *Store
	Details int // activity pages read per cycle
	Pause   func(context.Context) error

	mu     sync.Mutex
	status Status
}

// Status is what the background sync last did.
type Status struct {
	Running bool
	Since   time.Time // start of the run in progress
	Step    string    // what it is doing right now
	Last    time.Time // end of the last run; zero before the first
	Next    time.Time
	Err     error // of the last run
}

// Status returns the current state of the background sync.
func (s *Syncer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Syncer) setStatus(change func(*Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.status)
}

// Cycle reads the training log, then the detail of a few activities. The first
// run walks the whole log; later runs stop at the first page with nothing new.
func (s *Syncer) Cycle(ctx context.Context) error {
	s.step("Reading the activity list")
	if err := s.log(ctx); err != nil {
		return fmt.Errorf("activity list: %w", err)
	}
	_, per := s.Store.SyncSettings(ctx, 0, s.Details)
	ids, err := s.Store.PendingDetails(ctx, per)
	if err != nil {
		return err
	}
	read, failed := 0, 0
	for i, id := range ids {
		s.step(fmt.Sprintf("Reading activity %d of %d", i+1, len(ids)))
		if err := s.Pause(ctx); err != nil {
			return err
		}
		start := time.Now()
		err := s.Activity(ctx, id)
		// Neither says anything about this activity, so it keeps its tries.
		if errors.Is(err, strava.ErrSessionExpired) || errors.Is(err, strava.ErrRateLimited) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			slog.Warn("could not read activity", "activity", id, "took", since(start), "err", err)
			failed++
			if err := s.Store.Fail(ctx, id); err != nil {
				return err
			}
			continue
		}
		read++
		slog.Info("activity read", "activity", id, "took", since(start))
	}
	slog.Info("activity pages done", "read", read, "failed", failed)
	return nil
}

func (s *Syncer) step(what string) { s.setStatus(func(st *Status) { st.Step = what }) }

func since(t time.Time) time.Duration { return time.Since(t).Round(time.Millisecond) }

// Activity reads one activity's page and streams and stores them.
func (s *Syncer) Activity(ctx context.Context, id int64) error {
	d, err := s.Source.Detail(ctx, strconv.FormatInt(id, 10))
	if err != nil {
		return err
	}
	return s.Store.SaveDetail(ctx, id, DetailData{Detail: *d, Derived: derive(d.Streams)}, d.Streams)
}

// Refresh picks up new activities. Before the first full run has finished it
// reads only the newest page, so that a caller is not kept waiting.
func (s *Syncer) Refresh(ctx context.Context) error {
	_, backfilled, err := s.Store.Get(ctx, keyBackfilled)
	if err != nil {
		return err
	}
	if backfilled {
		return s.log(ctx)
	}
	models, _, err := s.Source.LogPage(ctx, 1, pageSize)
	if err != nil {
		return err
	}
	_, err = s.upsert(ctx, models)
	return err
}

// upsert stores log entries and returns how many are new.
func (s *Syncer) upsert(ctx context.Context, models []json.RawMessage) (fresh int, err error) {
	for _, m := range models {
		a, ok := parseLog(m)
		if !ok {
			continue
		}
		isNew, err := s.Store.UpsertLog(ctx, a.id, a.Start, m)
		if err != nil {
			return fresh, err
		}
		if isNew {
			fresh++
		}
	}
	return fresh, nil
}

func (s *Syncer) log(ctx context.Context) error {
	_, backfilled, err := s.Store.Get(ctx, keyBackfilled)
	if err != nil {
		return err
	}
	seen, added := 0, 0
	defer func() { slog.Info("activity list read", "entries", seen, "new", added, "full", !backfilled) }()
	for page := 1; page <= maxPages; page++ {
		if page > 1 {
			if err := s.Pause(ctx); err != nil {
				return err
			}
		}
		models, total, err := s.Source.LogPage(ctx, page, pageSize)
		if err != nil {
			return err
		}
		fresh, err := s.upsert(ctx, models)
		if err != nil {
			return err
		}
		seen += len(models)
		added += fresh
		if len(models) == 0 || (total > 0 && seen >= total) {
			break
		}
		if backfilled && fresh == 0 {
			return nil
		}
	}
	return s.Store.Set(ctx, keyBackfilled, time.Now().UTC().Format(time.RFC3339))
}

// Run cycles until ctx ends; a value on kick starts the next cycle at once.
// every is the default interval, which the stored settings override.
func (s *Syncer) Run(ctx context.Context, every time.Duration, kick <-chan struct{}) {
	limited := 0 // runs in a row that Strava refused with 429
	reason := "start"
	for {
		start := time.Now()
		s.setStatus(func(st *Status) { st.Running, st.Since = true, start })
		slog.Info("sync started", "reason", reason)
		err := s.Cycle(ctx)
		if errors.Is(err, strava.ErrSessionExpired) {
			slog.Error("sync: the Strava session expired; sign in again")
		} else if err != nil && ctx.Err() == nil {
			slog.Error("sync", "err", err)
		}
		wait, _ := s.Store.SyncSettings(ctx, every, s.Details)
		if errors.Is(err, strava.ErrRateLimited) {
			limited++
			wait = backoff(wait, limited)
		} else {
			limited = 0
		}
		s.setStatus(func(st *Status) {
			st.Running, st.Step, st.Last, st.Next, st.Err = false, "", time.Now(), time.Now().Add(wait), err
		})
		slog.Info("sync finished", "took", since(start), "ok", err == nil,
			"next", time.Now().Add(wait).Format("2006-01-02 15:04"))
		select {
		case <-ctx.Done():
			return
		case <-kick:
			reason = "requested"
		case <-time.After(wait):
			reason = "timer"
		}
	}
}

// backoff is how long to wait after the nth refused run in a row: an hour or
// the interval, whichever is longer, doubling up to a day.
func backoff(every time.Duration, n int) time.Duration {
	wait := max(every, time.Hour)
	for ; n > 1 && wait < 24*time.Hour; n-- {
		wait *= 2
	}
	return min(wait, 24*time.Hour)
}
