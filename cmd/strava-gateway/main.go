// Command strava-gateway serves one athlete's Strava data over a
// Strava-shaped API, collected through a signed-in browser session.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/MrCodeEU/glucava/internal/clientip"
	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/gateway/ui"
	"github.com/MrCodeEU/glucava/internal/secrets"
	"github.com/MrCodeEU/glucava/internal/strava"
)

const (
	cookiesKey = "strava_cookies"
	minToken   = 32
)

var buildID = "dev"

type app struct {
	dir    string
	store  *gateway.Store
	cipher *secrets.Cipher
}

func (a *app) open(*cobra.Command, []string) error {
	store, err := gateway.Open(a.dir)
	if err != nil {
		return err
	}
	key, err := secrets.LoadKey(a.dir)
	if err != nil {
		return err
	}
	a.store = store
	a.cipher, err = secrets.NewCipher(key)
	return err
}

func (a *app) loadCookies(ctx context.Context) ([]strava.Cookie, error) {
	sealed, ok, err := a.store.Get(ctx, cookiesKey)
	if err != nil || !ok {
		return nil, err
	}
	raw, err := a.cipher.Open(cookiesKey, sealed)
	if err != nil {
		return nil, err
	}
	return strava.DecodeCookies(raw)
}

// setupCodeFile holds the code that first-run setup asks for. It is a file, not
// a log line, because a secret never goes into the log.
const setupCodeFile = "setup-code"

// setupCode returns the code, creating it while no password has been chosen.
// It is empty when there is no setup to do.
func (a *app) setupCode(ctx context.Context) (string, error) {
	path := filepath.Join(a.dir, setupCodeFile)
	done, err := ui.HasPassword(ctx, a.store)
	if err != nil {
		return "", err
	}
	if done || os.Getenv("GATEWAY_ADMIN_PASSWORD") != "" {
		return "", removeSetupCode(a.dir)
	}
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		return strings.TrimSpace(string(b)), nil
	}
	code, err := gateway.Secret()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(code+"\n"), 0o600); err != nil {
		return "", err
	}
	slog.Info("first run: open the web page and enter the setup code", "file", path)
	return code, nil
}

func removeSetupCode(dir string) error {
	if err := os.Remove(filepath.Join(dir, setupCodeFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (a *app) saveCookies(ctx context.Context, c []strava.Cookie) error {
	enc, err := strava.EncodeCookies(c)
	if err != nil {
		return err
	}
	sealed, err := a.cipher.Seal(cookiesKey, enc)
	if err != nil {
		return err
	}
	return a.store.Set(ctx, cookiesKey, sealed)
}

// writer is the one browser everything goes through: sync, writes and sign-in
// take turns on it, so Strava sees a single session.
func (a *app) writer() (*strava.Writer, error) {
	sel, err := selectors(os.Getenv)
	if err != nil {
		return nil, err
	}
	return strava.NewWriter(strava.Config{
		Selectors:   sel,
		UserAgent:   os.Getenv("GATEWAY_USER_AGENT"), // empty means the built-in one
		BaseURL:     os.Getenv("GATEWAY_STRAVA_URL"), // empty means https://www.strava.com; set for tests
		NoSandbox:   os.Geteuid() == 0 || os.Getenv("GATEWAY_NO_SANDBOX") == "1",
		LoadCookies: func() ([]strava.Cookie, error) { return a.loadCookies(context.Background()) },
		SaveCookies: func(c []strava.Cookie) error { return a.saveCookies(context.Background(), c) },
		Pause:       func() { time.Sleep(time.Duration(400+rand.IntN(800)) * time.Millisecond) },
	}), nil
}

func (a *app) syncer(w *strava.Writer, details int) *gateway.Syncer {
	return &gateway.Syncer{Source: w, Store: a.store, Details: details, Pause: func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2*time.Second + rand.N(4*time.Second)):
			return nil
		}
	}}
}

func command() *cobra.Command {
	a := &app{}
	root := &cobra.Command{Use: "strava-gateway", Short: "Serve your Strava data over a Strava-shaped API",
		SilenceUsage: true, PersistentPreRunE: a.open}
	root.PersistentFlags().StringVar(&a.dir, "dir", "gateway_data", "data directory")

	var addr string
	var every time.Duration
	var details int
	serve := &cobra.Command{Use: "serve", Short: "Sync in the background and serve the API", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if every < time.Minute {
				return errors.New("--interval must be at least 1m")
			}
			ctx := cmd.Context()
			level := slog.LevelInfo
			if v := os.Getenv("GATEWAY_LOG_LEVEL"); v != "" {
				if err := level.UnmarshalText([]byte(v)); err != nil {
					return fmt.Errorf("GATEWAY_LOG_LEVEL: %w", err)
				}
			}
			logs := gateway.NewLogHandler(a.store, slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
			defer logs.Close()
			slog.SetDefault(slog.New(logs))
			slog.Info("starting", "version", buildID, "interval", every, "details", details)
			w, err := a.writer()
			if err != nil {
				return err
			}
			syncer := a.syncer(w, details)
			writeToken := os.Getenv("GATEWAY_WRITE_TOKEN")
			if writeToken != "" && len(writeToken) < minToken {
				return fmt.Errorf("GATEWAY_WRITE_TOKEN needs at least %d characters", minToken)
			}
			kick := make(chan struct{}, 1)
			kickSync := func() {
				select {
				case kick <- struct{}{}:
				default:
				}
			}
			password := os.Getenv("GATEWAY_ADMIN_PASSWORD")
			if password != "" && (len(password) < ui.MinPassword || len(password) > ui.MaxPassword) {
				return fmt.Errorf("GATEWAY_ADMIN_PASSWORD needs %d to %d characters", ui.MinPassword, ui.MaxPassword)
			}
			proxies, err := clientip.Parse(os.Getenv("GATEWAY_TRUSTED_PROXIES"))
			if err != nil {
				return fmt.Errorf("GATEWAY_TRUSTED_PROXIES: %w", err)
			}
			code, err := a.setupCode(ctx)
			if err != nil {
				return err
			}
			api := gateway.Handler(a.store, gateway.Options{Writer: w, Syncer: syncer, WriteToken: writeToken})
			mux := http.NewServeMux()
			mux.Handle("/api/v3/", api)
			mux.Handle("/health", api)
			web, err := ui.New(ui.Config{
				Store: a.store, Syncer: syncer, Kick: kickSync, Proxies: proxies, Build: buildID,
				Every: every, Details: details,
				Password: password, SetupCode: code, SharedToken: writeToken != "",
				SetupDone: func() {
					if err := removeSetupCode(a.dir); err != nil {
						slog.Warn("remove setup code", "err", err)
					}
				},
				CheckSession: w.CheckSession, StartRemote: w.StartRemote,
				Cookies: a.loadCookies, SaveCookies: a.saveCookies,
			})
			if err != nil {
				return err
			}
			mux.Handle("/", web)
			srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
			go syncer.Run(ctx, every, kick)
			go func() {
				<-ctx.Done()
				stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = srv.Shutdown(stop)
			}()
			slog.Info("listening", "addr", addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}}
	serve.Flags().StringVar(&addr, "http", "127.0.0.1:8091", "listen address")
	serve.Flags().DurationVar(&every, "interval", 30*time.Minute, "time between syncs")
	serve.Flags().IntVar(&details, "details", 10, "activity pages read per sync")

	var once int
	sync := &cobra.Command{Use: "sync", Short: "Run one sync now", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := a.writer()
			if err != nil {
				return err
			}
			return a.syncer(w, once).Cycle(cmd.Context())
		}}
	sync.Flags().IntVar(&once, "details", 10, "activity pages to read")

	cookies := &cobra.Command{Use: "cookies [file]", Short: "Store Strava session cookies from a file or stdin",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var raw []byte
			var err error
			if len(args) == 1 {
				raw, err = os.ReadFile(args[0])
			} else {
				raw, err = io.ReadAll(cmd.InOrStdin())
			}
			if err != nil {
				return err
			}
			list, err := strava.ParseCookies(string(raw))
			if err != nil {
				return err
			}
			if !strava.HasSession(list) {
				return errors.New("no _strava4_session cookie found")
			}
			if err := a.saveCookies(cmd.Context(), list); err != nil {
				return err
			}
			fmt.Printf("stored %d cookies\n", len(list))
			return nil
		}}

	var write bool
	var name string
	token := &cobra.Command{Use: "token", Short: "Create a new API token", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if name == "" {
				name = "cli " + time.Now().Format("2006-01-02 15:04:05")
			}
			t, err := a.store.CreateToken(cmd.Context(), name, write)
			if err != nil {
				return err
			}
			fmt.Println(t)
			return nil
		}}
	token.Flags().BoolVar(&write, "write", false, "allow changing activities (for Glucava; not needed to read)")
	token.Flags().StringVar(&name, "name", "", "name shown on the tokens page")

	var healthURL string
	health := &cobra.Command{Use: "healthcheck", Short: "Check that a running server answers", Args: cobra.NoArgs,
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil }, // needs no database
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
			if err != nil {
				return err
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusOK {
				return fmt.Errorf("health answered %d", res.StatusCode)
			}
			return nil
		}}
	health.Flags().StringVar(&healthURL, "url", "http://127.0.0.1:8091/health", "health address")

	root.AddCommand(serve, sync, cookies, token, health, a.checkCommand(), a.listCommand(), a.probeCommand(), a.statusCommand())
	return root
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := command().ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
