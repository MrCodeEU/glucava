// Package ui is the gateway's web interface: setup and sign-in, the Strava
// connection, API tokens, the synced activities and settings. It is plain
// server-rendered HTML with forms; scripts only add the sign-in browser, chart
// readouts and the theme switch.
package ui

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/MrCodeEU/glucava/internal/clientip"
	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/look"
	"github.com/MrCodeEU/glucava/internal/strava"
)

//go:embed static
var staticFS embed.FS

// Config is what the UI needs from the program around it.
type Config struct {
	Store   *gateway.Store
	Syncer  *gateway.Syncer
	Kick    func() // start a sync now
	Proxies *clientip.Resolver
	Build   string

	Every   time.Duration // default sync interval
	Details int           // default activity pages per run

	// Password, when set, is the admin password and cannot be changed in the UI.
	Password string
	// SetupCode must be entered to choose a password on first run, so that
	// whoever reaches a new instance first cannot claim it.
	SetupCode string
	// SetupDone is called once a password has been chosen.
	SetupDone func()
	// SharedToken says that a write token is configured from outside.
	SharedToken bool

	CheckSession func(context.Context) error
	StartRemote  func(context.Context, time.Duration) (*strava.RemoteSession, error)
	Cookies      func(context.Context) ([]strava.Cookie, error)
	SaveCookies  func(context.Context, []strava.Cookie) error
}

const (
	// MinPassword and MaxPassword bound the admin password, in bytes. bcrypt
	// takes no more than 72.
	MinPassword = 12
	MaxPassword = 72
	sessionTTL  = 3 * 24 * time.Hour
	cookieName  = "gateway_session"
	keyPassword = "admin_password_bcrypt"
	maxBody     = 256 << 10
	bodyTimeout = 30 * time.Second
)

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

type server struct {
	Config

	limit  sync.Mutex // guards the fields below, and makes check-then-count atomic
	failed map[string]int
	since  time.Time
	known  map[string]time.Time // last successful sign-in per address

	mu      sync.Mutex
	remote  *strava.RemoteSession
	checked time.Time
	checkOK bool
}

// New returns the UI's handler. It fails rather than serve with sessions it
// could not check.
func New(c Config) (http.Handler, error) {
	s := &server{Config: c}
	// Without this check, sessions from an old password would stay valid.
	if err := s.bindSessions(context.Background()); err != nil {
		return nil, fmt.Errorf("check the admin password against the sessions: %w", err)
	}
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.Handle("GET /static/fonts/", look.Fonts())
	mux.HandleFunc("GET /setup", s.setupPage)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)

	for pattern, h := range map[string]http.HandlerFunc{
		"POST /logout":                s.logout,
		"GET /{$}":                    s.overview,
		"POST /sync":                  s.syncNow,
		"POST /sync/retry":            s.syncRetry,
		"GET /strava":                 s.stravaPage,
		"POST /strava/test":           s.stravaTest,
		"POST /strava/cookies":        s.stravaCookies,
		"POST /strava/browser/start":  s.browserStart,
		"GET /strava/browser/frames":  s.browserFrames,
		"POST /strava/browser/input":  s.browserInput,
		"POST /strava/browser/stop":   s.browserStop,
		"GET /tokens":                 s.tokensPage,
		"POST /tokens":                s.tokenCreate,
		"POST /tokens/{id}/revoke":    s.tokenRevoke,
		"GET /activities":             s.activities,
		"GET /activities/{id}":        s.activity,
		"POST /activities/{id}/fetch": s.activityFetch,
		"GET /log":                    s.logPage,
		"GET /api":                    s.apiPage,
		"GET /settings":               s.settingsPage,
		"POST /settings/sync":         s.settingsSync,
		"POST /settings/map":          s.settingsMap,
		"POST /settings/password":     s.settingsPassword,
	} {
		mux.Handle(pattern, s.signedIn(h))
	}
	// Refuse other sites' requests; the cookie is SameSite=Strict as well.
	return s.headers(http.NewCrossOriginProtection().Handler(mux)), nil
}

const (
	csp = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	// tileHost serves the map background, when that is switched on.
	tileHost = "https://tile.openstreetmap.org"
)

func (s *server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		if r.Method == http.MethodPost {
			// A form arrives at once or not at all. Not every ResponseWriter
			// can set this, and the size limit holds regardless.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		}
		next.ServeHTTP(w, r)
	})
}

// HasPassword reports whether a password was chosen in the UI.
func HasPassword(ctx context.Context, store *gateway.Store) (bool, error) {
	_, ok, err := store.Get(ctx, keyPassword)
	return ok, err
}

// hasPassword reports whether first-run setup is done.
func (s *server) hasPassword(ctx context.Context) (bool, error) {
	if s.Password != "" {
		return true, nil
	}
	return HasPassword(ctx, s.Store)
}

// keySessionPassword remembers, hashed, the configured password that sessions
// were made under. Empty means the password chosen in the UI.
const keySessionPassword = "session_password_bcrypt"

// bindSessions signs everyone out when GATEWAY_ADMIN_PASSWORD was changed, set
// or removed since the last start, so that changing it locks out whoever knew
// the old one.
func (s *server) bindSessions(ctx context.Context) error {
	old, _, err := s.Store.Get(ctx, keySessionPassword)
	if err != nil {
		return err
	}
	configured := []byte(s.Password)
	if s.Password == "" && old == "" || s.Password != "" && bcrypt.CompareHashAndPassword([]byte(old), configured) == nil {
		return nil
	}
	var next []byte
	if s.Password != "" {
		if next, err = bcrypt.GenerateFromPassword(configured, bcrypt.DefaultCost); err != nil {
			return err
		}
	}
	if err := s.Store.EndSessions(ctx, ""); err != nil {
		return err
	}
	return s.Store.Set(ctx, keySessionPassword, string(next))
}

func (s *server) passwordMatches(ctx context.Context, password string) (bool, error) {
	if s.Password != "" {
		return subtle.ConstantTimeCompare([]byte(password), []byte(s.Password)) == 1, nil
	}
	hash, ok, err := s.Store.Get(ctx, keyPassword)
	if err != nil || !ok {
		return false, err
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil, nil
}

func (s *server) setPassword(ctx context.Context, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.Store.Set(ctx, keyPassword, string(hash))
}

// attempt runs match, unless too many wrong guesses have been made: then the
// guess is not looked at, so further ones learn nothing.
func (s *server) attempt(client string, match func() (bool, error)) (ok, blocked bool, err error) {
	s.limit.Lock()
	defer s.limit.Unlock()
	if time.Since(s.since) > failureWindow {
		s.failed, s.since = map[string]int{}, time.Now()
	}
	total := 0
	for _, n := range s.failed {
		total += n
	}
	last, seen := s.known[client]
	if s.failed[client] >= clientFailures || (total >= totalFailures && (!seen || time.Since(last) >= knownFor)) {
		return false, true, nil
	}
	if ok, err = match(); err != nil {
		return false, false, err
	}
	if !ok {
		s.failed[client]++
		return false, false, nil
	}
	if s.known == nil {
		s.known = map[string]time.Time{}
	}
	s.known[client] = time.Now()
	return true, false, nil
}

func (s *server) signedIn(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		done, err := s.hasPassword(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		if !done {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		ok := false
		if c, cerr := r.Cookie(cookieName); cerr == nil {
			if ok, err = s.Store.Session(r.Context(), c.Value); err != nil {
				fail(w, err)
				return
			}
		}
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	})
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.NewSession(r.Context(), sessionTTL)
	if err != nil {
		fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", MaxAge: int(sessionTTL / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.Proxies.Secure(r)})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) setupPage(w http.ResponseWriter, r *http.Request) {
	if done, err := s.hasPassword(r.Context()); err != nil {
		fail(w, err)
	} else if done {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	} else {
		render(w, http.StatusOK, s.setupView(flash(r)))
	}
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	done, err := s.hasPassword(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	if done {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	// The body is read before attempt takes its lock, which a slow sender would
	// otherwise hold.
	code, password := r.PostFormValue("code"), r.PostFormValue("password")
	ok, blocked, err := s.attempt(s.Proxies.IP(r), func() (bool, error) {
		return s.SetupCode != "" && subtle.ConstantTimeCompare([]byte(code), []byte(s.SetupCode)) == 1, nil
	})
	switch {
	case err != nil:
		fail(w, err)
	case blocked:
		redirect(w, r, "/setup", "blocked")
	case !ok:
		redirect(w, r, "/setup", "badcode")
	case len(password) < MinPassword || len(password) > MaxPassword:
		redirect(w, r, "/setup", "short")
	default:
		if err := s.setPassword(r.Context(), password); err != nil {
			fail(w, err)
			return
		}
		slog.Info("admin password set")
		if s.SetupDone != nil {
			s.SetupDone()
		}
		s.startSession(w, r)
	}
}

func (s *server) loginPage(w http.ResponseWriter, r *http.Request) {
	if done, err := s.hasPassword(r.Context()); err != nil {
		fail(w, err)
	} else if !done {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
	} else {
		render(w, http.StatusOK, s.loginView(flash(r)))
	}
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	password := r.PostFormValue("password") // before the lock, see setup
	ok, blocked, err := s.attempt(s.Proxies.IP(r), func() (bool, error) {
		return s.passwordMatches(r.Context(), password)
	})
	switch {
	case err != nil:
		fail(w, err)
	case blocked:
		redirect(w, r, "/login", "blocked")
	case !ok:
		slog.Warn("wrong admin password")
		redirect(w, r, "/login", "badpassword")
	default:
		s.startSession(w, r)
	}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if err := s.Store.EndSessions(r.Context(), c.Value); err != nil {
			fail(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.Proxies.Secure(r)})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func fail(w http.ResponseWriter, err error) {
	if !errors.Is(err, context.Canceled) {
		slog.Error("ui", "err", err)
	}
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// notices are the only messages a redirect can show, so that a link cannot put
// its own text on a page.
var notices = map[string]struct{ variant, text string }{
	"blocked":     {"error", "Too many wrong attempts. Try again in a few minutes."},
	"badcode":     {"error", "That setup code is not right. It is in the file setup-code in the data directory."},
	"short":       {"error", "The password needs 12 to 72 characters."},
	"badpassword": {"error", "Wrong password."},
	"syncing":     {"ok", "Sync started. Reload in a moment to see progress."},
	"retry":       {"ok", "Failed activities will be read again."},
	"testok":      {"ok", "Strava accepts the session."},
	"testfail":    {"error", "Strava does not accept the session. Sign in again."},
	"cookies":     {"ok", "Cookies stored. Sync started."},
	"badcookies":  {"error", "No Strava session cookie found in that text."},
	"revoked":     {"ok", "Token revoked."},
	"tokenname":   {"error", "The token name must be unused and 1 to 40 characters."},
	"fetched":     {"ok", "Activity read from Strava."},
	"fetchfail":   {"error", "Could not read the activity. See the gateway's log."},
	"saved":       {"ok", "Saved."},
	"range":       {"error", "The interval must be 5 to 1440 minutes and the pages per run 0 to 100."},
	"changed":     {"ok", "Password changed. Other sessions are signed out."},
}

func redirect(w http.ResponseWriter, r *http.Request, path, notice string) {
	http.Redirect(w, r, path+"?n="+notice, http.StatusSeeOther)
}

func flash(r *http.Request) string { return r.URL.Query().Get("n") }
