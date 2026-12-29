package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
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
}

// Cycle reads the training log, then the detail of a few activities. The first
// run walks the whole log; later runs stop at the first page with nothing new.
func (s *Syncer) Cycle(ctx context.Context) error {
	if err := s.log(ctx); err != nil {
		return fmt.Errorf("activity list: %w", err)
	}
	ids, err := s.Store.PendingDetails(ctx, s.Details)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.Pause(ctx); err != nil {
			return err
		}
		d, err := s.Source.Detail(ctx, strconv.FormatInt(id, 10))
		if errors.Is(err, strava.ErrSessionExpired) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			slog.Warn("read activity", "activity", id, "err", err)
			if err := s.Store.Fail(ctx, id); err != nil {
				return err
			}
			continue
		}
		if err := s.Store.SaveDetail(ctx, id, DetailData{Detail: *d, Derived: derive(d.Streams)}, d.Streams); err != nil {
			return err
		}
	}
	return nil
}

func (s *Syncer) log(ctx context.Context) error {
	_, backfilled, err := s.Store.Get(ctx, keyBackfilled)
	if err != nil {
		return err
	}
	seen := 0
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
		fresh := 0
		for _, m := range models {
			a, ok := parseLog(m)
			if !ok {
				continue
			}
			isNew, err := s.Store.UpsertLog(ctx, a.id, a.Start, m)
			if err != nil {
				return err
			}
			if isNew {
				fresh++
			}
		}
		seen += len(models)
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
func (s *Syncer) Run(ctx context.Context, every time.Duration, kick <-chan struct{}) {
	for {
		if err := s.Cycle(ctx); errors.Is(err, strava.ErrSessionExpired) {
			slog.Error("sync: the Strava session expired; import new cookies")
		} else if err != nil && ctx.Err() == nil {
			slog.Error("sync", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-kick:
		case <-time.After(every):
		}
	}
}
