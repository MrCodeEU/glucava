package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// The sign-in browser is a live browser on the server. Its frames and the input
// sent to it are never logged or stored.

// remoteTTL is how long a sign-in browser may stay open.
const remoteTTL = 8 * time.Minute

func (s *server) current() *strava.RemoteSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remote
}

func (s *server) browserStart(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remote != nil {
		select {
		case <-s.remote.Done():
		default:
			http.Error(w, "a sign-in browser is already open", http.StatusConflict)
			return
		}
	}
	sess, err := s.StartRemote(r.Context(), remoteTTL)
	if err != nil {
		slog.Error("sign-in browser did not start", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remote = sess
	slog.Info("sign-in browser opened", "closes_after", remoteTTL)
	go func() {
		<-sess.Done()
		cookies, err := sess.Result()
		if err == nil {
			err = s.SaveCookies(context.Background(), cookies)
		}
		if err != nil {
			slog.Error("sign-in ended without cookies", "err", err)
			return
		}
		slog.Info("sign-in stored cookies", "count", len(cookies))
		s.forgetCheck()
		s.Kick()
	}()
	w.WriteHeader(http.StatusNoContent)
}

// browserFrames streams the browser's picture as server-sent events.
func (s *server) browserFrames(w http.ResponseWriter, r *http.Request) {
	sess := s.current()
	fl, ok := w.(http.Flusher)
	if sess == nil || !ok {
		http.Error(w, "no sign-in browser is open", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	for {
		select {
		case <-r.Context().Done():
			return
		case f := <-sess.Frames():
			fmt.Fprintf(w, "data: %s\n\n", f)
			fl.Flush()
		case <-sess.Done():
			outcome := "ok"
			if _, err := sess.Result(); err != nil {
				outcome = "failed"
			}
			fmt.Fprintf(w, "event: done\ndata: %s\n\n", outcome)
			fl.Flush()
			return
		}
	}
}

func (s *server) browserInput(w http.ResponseWriter, r *http.Request) {
	sess := s.current()
	var ev strava.RemoteInput
	switch {
	case sess == nil:
		http.Error(w, "no sign-in browser is open", http.StatusNotFound)
	case json.NewDecoder(r.Body).Decode(&ev) != nil:
		http.Error(w, "bad input", http.StatusBadRequest)
	case sess.Dispatch(ev) != nil:
		http.Error(w, "browser closed", http.StatusGone)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) browserStop(w http.ResponseWriter, _ *http.Request) {
	if sess := s.current(); sess != nil {
		sess.Close()
	}
	w.WriteHeader(http.StatusNoContent)
}
