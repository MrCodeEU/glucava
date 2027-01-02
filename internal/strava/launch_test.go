package strava

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A Chrome that cannot even be started must not leave launch, and with it the browser
// lock, stuck forever.
func TestLaunchAbandoned(t *testing.T) {
	stuck := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(stuck, []byte("#!/nonexistent\n"), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	w := NewWriter(Config{ChromePath: stuck})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := w.launch(ctx, nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("launch succeeded")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("launch never returned")
	}
}

// A caller gives up on a busy browser, and gets it once it is free.
func TestLock(t *testing.T) {
	w := NewWriter(Config{})
	unlock, err := w.lock(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.lock(context.Background(), 10*time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.lock(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	unlock()
	if unlock, err = w.lock(context.Background(), time.Second); err != nil {
		t.Fatal(err)
	}
	unlock()
}
