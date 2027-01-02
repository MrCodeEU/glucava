package gateway

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"
)

// Nobody can grow the log with a long line.
func TestLogClip(t *testing.T) {
	if got := clip(strings.Repeat("ä", maxLogText)); len(got) > maxLogText+len("…") || !utf8.ValidString(got) {
		t.Errorf("clipped to %d bytes", len(got))
	}
}

func TestLogHandler(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := NewLogHandler(store, slog.NewTextHandler(io.Discard, nil))
	log := slog.New(h).With("job", "sync")
	log.Debug("hidden")
	log.Info("read", "activity", 42)
	log.Warn("failed", "err", "no such thing")
	h.Close()
	log.Info("after close")

	all, err := store.Logs(context.Background(), slog.LevelDebug, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Attrs != `job=sync err="no such thing"` || all[1].Attrs != "job=sync activity=42" {
		t.Errorf("logs = %+v", all)
	}
	warns, err := store.Logs(context.Background(), slog.LevelWarn, 10)
	if err != nil || len(warns) != 1 || warns[0].Message != "failed" {
		t.Errorf("warnings = %+v, %v", warns, err)
	}
}
