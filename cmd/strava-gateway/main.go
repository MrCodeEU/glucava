// Command strava-gateway serves one athlete's Strava data over a read-only,
// Strava-shaped API, collected through a signed-in browser session.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/secrets"
	"github.com/MrCodeEU/glucava/internal/strava"
)

const cookiesKey = "strava_cookies"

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

func (a *app) syncer(details int) *gateway.Syncer {
	w := strava.NewWriter(strava.Config{
		BaseURL:   os.Getenv("GATEWAY_STRAVA_URL"), // empty means https://www.strava.com; set for tests
		NoSandbox: os.Geteuid() == 0 || os.Getenv("GATEWAY_NO_SANDBOX") == "1",
		LoadCookies: func() ([]strava.Cookie, error) {
			sealed, ok, err := a.store.Get(context.Background(), cookiesKey)
			if err != nil || !ok {
				return nil, err
			}
			raw, err := a.cipher.Open(cookiesKey, sealed)
			if err != nil {
				return nil, err
			}
			return strava.DecodeCookies(raw)
		},
		SaveCookies: func(c []strava.Cookie) error { return a.saveCookies(context.Background(), c) },
	})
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
			srv := &http.Server{Addr: addr, Handler: gateway.Handler(a.store), ReadHeaderTimeout: 10 * time.Second}
			go a.syncer(details).Run(ctx, every)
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
		RunE: func(cmd *cobra.Command, _ []string) error { return a.syncer(once).Cycle(cmd.Context()) }}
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

	token := &cobra.Command{Use: "token", Short: "Create a new API token, replacing the old one", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			t, err := a.store.NewToken(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Println(t)
			return nil
		}}

	root.AddCommand(serve, sync, cookies, token)
	return root
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := command().ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
