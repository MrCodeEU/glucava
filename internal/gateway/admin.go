package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/MrCodeEU/glucava/internal/clientip"
	"github.com/MrCodeEU/glucava/internal/strava"
)

// remoteTTL is how long a sign-in browser may stay open.
const remoteTTL = 8 * time.Minute

// Wrong passwords allowed per failureWindow, from one address and in total.
// The total is what holds against guesses spread over many addresses; it does
// not apply to an address that signed in within knownFor, so that strangers
// cannot lock the owner out.
const (
	clientFailures = 5
	totalFailures  = 30
	failureWindow  = 15 * time.Minute
	knownFor       = 24 * time.Hour
)

//go:embed static/signin.js
var signinJS []byte

const signinHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Strava gateway: sign in</title></head>
<body>
<h1>Sign in to Strava</h1>
<p>Opens a browser on the server. Only the Strava cookies are stored.</p>
<p><button id="remote-open">Open sign-in browser</button> <button id="remote-close" style="display:none">Close</button></p>
<p id="remote-status"></p>
<canvas id="remote-canvas" tabindex="0" width="1280" height="800" style="display:none;width:100%;border:1px solid #888;outline:none"></canvas>
<script src="/admin/signin.js"></script>
</body></html>`

type admin struct {
	password [32]byte
	start    func(context.Context, time.Duration) (*strava.RemoteSession, error)
	save     func(context.Context, []strava.Cookie) error

	limit   sync.Mutex // guards failed and since, and makes check-then-count atomic
	failed  map[string]int
	since   time.Time
	known   map[string]time.Time // last successful sign-in per address
	proxies *clientip.Resolver
	mu      sync.Mutex
	session *strava.RemoteSession
}

// Admin serves the sign-in page under /admin/, behind HTTP basic auth (any
// user name). It drives a live browser on the server, so none of its frames or
// input are ever logged or stored.
func Admin(password string, proxies *clientip.Resolver,
	start func(context.Context, time.Duration) (*strava.RemoteSession, error),
	save func(context.Context, []strava.Cookie) error,
) http.Handler {
	a := &admin{password: sha256.Sum256([]byte(password)), proxies: proxies, start: start, save: save}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, signinHTML)
	})
	mux.HandleFunc("GET /admin/signin.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(signinJS)
	})
	mux.HandleFunc("POST /admin/remote/start", a.open)
	mux.HandleFunc("GET /admin/remote/frames", a.frames)
	mux.HandleFunc("POST /admin/remote/input", a.input)
	mux.HandleFunc("POST /admin/remote/stop", a.stop)
	// Basic auth is sent by the browser on its own, so other sites must not be
	// able to make it post here.
	return a.auth(http.NewCrossOriginProtection().Handler(mux))
}

// check compares a password, unless too many wrong ones have been tried: then
// it is not looked at, so further guesses learn nothing.
func (a *admin) check(client, password string) (ok, blocked bool) {
	a.limit.Lock()
	defer a.limit.Unlock()
	if time.Since(a.since) > failureWindow {
		a.failed, a.since = map[string]int{}, time.Now()
	}
	total := 0
	for _, n := range a.failed {
		total += n
	}
	last, seen := a.known[client]
	known := seen && time.Since(last) < knownFor
	if a.failed[client] >= clientFailures || (total >= totalFailures && !known) {
		return false, true
	}
	sum := sha256.Sum256([]byte(password))
	if subtle.ConstantTimeCompare(sum[:], a.password[:]) != 1 {
		a.failed[client]++
		return false, false
	}
	if a.known == nil {
		a.known = map[string]time.Time{}
	}
	a.known[client] = time.Now()
	return true, false
}

func (a *admin) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pw, sent := r.BasicAuth()
		ok, blocked := false, false
		if sent {
			ok, blocked = a.check(a.proxies.IP(r), pw)
		}
		if blocked {
			http.Error(w, "too many wrong passwords; try again later", http.StatusTooManyRequests)
			return
		}
		if !ok {
			if sent {
				slog.Warn("admin: wrong password")
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="strava-gateway"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src data:; style-src 'unsafe-inline'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (a *admin) current() *strava.RemoteSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.session
}

func (a *admin) open(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.session != nil {
		select {
		case <-a.session.Done():
		default:
			http.Error(w, "a sign-in browser is already open", http.StatusConflict)
			return
		}
	}
	sess, err := a.start(r.Context(), remoteTTL)
	if err != nil {
		slog.Error("sign-in browser did not start", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.session = sess
	go func() {
		<-sess.Done()
		cookies, err := sess.Result()
		if err == nil {
			err = a.save(context.Background(), cookies)
		}
		if err != nil {
			slog.Error("sign-in ended without cookies", "err", err)
			return
		}
		slog.Info("sign-in stored cookies", "count", len(cookies))
	}()
	w.WriteHeader(http.StatusNoContent)
}

// frames streams the browser's picture as server-sent events.
func (a *admin) frames(w http.ResponseWriter, r *http.Request) {
	sess := a.current()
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

func (a *admin) input(w http.ResponseWriter, r *http.Request) {
	sess := a.current()
	var ev strava.RemoteInput
	switch {
	case sess == nil:
		http.Error(w, "no sign-in browser is open", http.StatusNotFound)
	case json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&ev) != nil:
		http.Error(w, "bad input", http.StatusBadRequest)
	case sess.Dispatch(ev) != nil:
		http.Error(w, "browser closed", http.StatusGone)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *admin) stop(w http.ResponseWriter, _ *http.Request) {
	if sess := a.current(); sess != nil {
		sess.Close()
	}
	w.WriteHeader(http.StatusNoContent)
}
