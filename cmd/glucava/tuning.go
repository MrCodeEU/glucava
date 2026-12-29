package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/MrCodeEU/glucava/internal/jobs"
)

// tuning holds the operational knobs that are not user settings: timings. They come from the environment, are read once at
// start, and every one has the default that used to be hardcoded. A bad value
// stops the server with a clear message instead of being silently ignored.
type tuning struct {
	CanaryInterval time.Duration // 0 disables the canary
	PollLookback   time.Duration // how old an activity may be and still be picked up by polling
	RetryBackoff   []time.Duration
	NotifyCooldown time.Duration // one notification per event type and activity per period
	NotifyMaxAge   time.Duration // undeliverable events older than this are dropped
}

// loadTuning reads the environment through getenv (os.Getenv in production).
//
//	GLUCAVA_CANARY_INTERVAL     duration, or "off"                 (default 24h)
//	GLUCAVA_POLL_LOOKBACK       duration                           (default 24h)
//	GLUCAVA_RETRY_BACKOFF       comma-separated durations          (default 1m,3m,10m)
//	GLUCAVA_NOTIFY_COOLDOWN     duration                           (default 6h)
//	GLUCAVA_NOTIFY_MAX_AGE      duration                           (default 24h)
func loadTuning(getenv func(string) string) (tuning, error) {
	t := tuning{
		CanaryInterval: 24 * time.Hour,
		PollLookback:   24 * time.Hour,
		RetryBackoff:   jobs.DefaultBackoff,
		NotifyCooldown: 6 * time.Hour,
		NotifyMaxAge:   24 * time.Hour,
	}

	for _, d := range []struct {
		name string
		dst  *time.Duration
		off  bool // "off" is allowed and means 0
	}{
		{"GLUCAVA_CANARY_INTERVAL", &t.CanaryInterval, true},
		{"GLUCAVA_POLL_LOOKBACK", &t.PollLookback, false},
		{"GLUCAVA_NOTIFY_COOLDOWN", &t.NotifyCooldown, false},
		{"GLUCAVA_NOTIFY_MAX_AGE", &t.NotifyMaxAge, false},
	} {
		raw := strings.TrimSpace(getenv(d.name))
		if raw == "" {
			continue
		}
		if d.off && strings.EqualFold(raw, "off") {
			*d.dst = 0
			continue
		}
		v, err := time.ParseDuration(raw)
		if err != nil || v <= 0 {
			return t, fmt.Errorf("%s must be a positive duration like 90m or 24h, got %q", d.name, raw)
		}
		*d.dst = v
	}

	if raw := strings.TrimSpace(getenv("GLUCAVA_RETRY_BACKOFF")); raw != "" {
		var out []time.Duration
		for _, part := range strings.Split(raw, ",") {
			v, err := time.ParseDuration(strings.TrimSpace(part))
			if err != nil || v <= 0 {
				return t, fmt.Errorf("GLUCAVA_RETRY_BACKOFF must be comma-separated positive durations like 1m,3m,10m, got %q", raw)
			}
			out = append(out, v)
		}
		t.RetryBackoff = out
	}

	return t, nil
}
