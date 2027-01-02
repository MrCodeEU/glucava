// Command gwshot saves screenshots of the gateway's web page, filled with
// made-up data. Nothing is read from Strava or from a real data directory.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/MrCodeEU/glucava/internal/clientip"
	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/gateway/ui"
	"github.com/MrCodeEU/glucava/internal/strava"
)

const password = "demo-password-only" //nolint:gosec // a throwaway instance

func main() {
	out := flag.String("out", "docs/img", "directory for the pictures")
	flag.Parse()
	if err := run(*out); err != nil {
		log.Fatal(err)
	}
}

type demo struct {
	name, sport     string
	km, climb, mins float64
}

var demos = []demo{
	{"Morning Run", "Run", 10.2, 84, 56}, {"Lunch Ride", "Ride", 34.6, 310, 82}, {"Easy Swim", "Swim", 1.8, 0, 38},
	{"Hill Repeats", "Run", 8.4, 260, 52}, {"Weekend Hike", "Hike", 14.1, 720, 245}, {"Commute", "Ride", 12.3, 60, 31},
	{"Long Run", "Run", 18.7, 190, 108}, {"Gravel Loop", "GravelRide", 52.9, 640, 148}, {"Recovery Run", "Run", 5.1, 22, 32},
}

func seed(ctx context.Context, store *gateway.Store) error {
	day := time.Date(2026, 6, 20, 7, 30, 0, 0, time.UTC)
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // demo data
	for i, d := range demos {
		id, start := int64(1000+i), day.AddDate(0, 0, -2*i)
		entry, err := json.Marshal(map[string]any{"id": id, "name": d.name, "sport_type": d.sport,
			"start_time": start.Format("2006-01-02T15:04:05-0700"), "start_date_local_raw": start.Unix(),
			"elapsed_time_raw": d.mins * 66, "moving_time_raw": d.mins * 60, "distance_raw": d.km * 1000, "elevation_gain_raw": d.climb})
		if err != nil {
			return err
		}
		if _, err := store.UpsertLog(ctx, id, start, entry); err != nil {
			return err
		}
		streams, err := streams(d, rng)
		if err != nil {
			return err
		}
		avg, peak, watts := 148.0, 176.0, 246.0
		detail := gateway.DetailData{Derived: gateway.Derived{AverageHeartrate: &avg, MaxHeartrate: &peak, AverageWatts: &watts}}
		if err := store.SaveDetail(ctx, id, detail, streams); err != nil {
			return err
		}
	}
	for _, name := range []string{"Home Assistant", "Backup script"} {
		if _, err := store.CreateToken(ctx, name, false); err != nil {
			return err
		}
	}
	return nil
}

// streams invents a loop with hills and a heart rate that follows them.
func streams(d demo, rng *rand.Rand) (map[string]json.RawMessage, error) {
	const n = 600
	var when []int
	var route [][2]float64
	var height, heart, speed []float64
	pace := d.km / d.mins * 60
	beat := 110.0
	for i := range n {
		p := float64(i) / n
		a := p * 2 * math.Pi
		r := 1 + 0.28*math.Sin(3*a) + 0.12*math.Cos(5*a)
		hill := d.climb / 4 * (math.Sin(a*2-1) + 0.4*math.Sin(a*5))
		beat += (148+14*math.Cos(a*2-1)-beat)*0.04 + rng.Float64()*3 - 1.5
		when = append(when, int(p*d.mins*60))
		route = append(route, [2]float64{47.07 + 0.011*r*math.Sin(a), 13.3 + 0.022*r*math.Cos(a)})
		height = append(height, 520+hill+rng.Float64())
		heart = append(heart, math.Round(beat))
		speed = append(speed, pace/3.6*(1-0.12*math.Cos(a*2-1)+rng.Float64()*0.1-0.05))
	}
	out := map[string]json.RawMessage{}
	for k, v := range map[string]any{"time": when, "latlng": route, "altitude": height, "heartrate": heart, "velocity_smooth": speed} {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out[k] = raw
	}
	return out, nil
}

func run(out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "gwshot")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	store, err := gateway.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if err := seed(ctx, store); err != nil {
		return err
	}
	proxies, err := clientip.Parse("")
	if err != nil {
		return err
	}
	handler, err := ui.New(ui.Config{Store: store, Syncer: &gateway.Syncer{Store: store}, Kick: func() {}, Proxies: proxies,
		Build: "demo", Every: 30 * time.Minute, Details: 10, Password: password,
		Cookies: func(context.Context) ([]strava.Cookie, error) { return nil, nil }})
	if err != nil {
		return err
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.NoSandbox)
	if p := os.Getenv("CHROME_PATH"); p != "" {
		opts = append(opts, chromedp.ExecPath(p))
	}
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	browser, closeBrowser := chromedp.NewContext(alloc)
	defer closeBrowser()

	step := func(_ any, e error) {
		if err == nil {
			err = e
		}
	}
	step(chromedp.Run(browser, chromedp.EmulateViewport(1100, 1180)))
	step(chromedp.Run(browser, chromedp.Navigate(srv.URL+"/login")))
	step(chromedp.Run(browser, chromedp.SendKeys("#password", password)))
	step(chromedp.Run(browser, chromedp.Submit("#password")))
	step(chromedp.Run(browser, chromedp.WaitVisible("nav")))
	for _, theme := range []string{"light", "dark"} {
		_, e := chromedp.Call(browser, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
			Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: theme}}})
		step(nil, e)
		for name, path := range map[string]string{"overview": "/", "activity": "/activities/1000", "activities": "/activities"} {
			height := int64(1180)
			if name == "activities" {
				height = 730
			}
			step(chromedp.Run(browser, chromedp.EmulateViewport(1100, height)))
			step(chromedp.Run(browser, chromedp.Navigate(srv.URL+path)))
			step(chromedp.Run(browser, chromedp.Sleep(300*time.Millisecond)))
			png, e := chromedp.Run(browser, chromedp.CaptureScreenshot())
			step(nil, e)
			if err != nil {
				return err
			}
			file := filepath.Join(out, fmt.Sprintf("gateway-%s-%s.png", name, theme))
			if err := os.WriteFile(file, png, 0o644); err != nil { //nolint:gosec // documentation pictures
				return err
			}
		}
	}
	return err
}
