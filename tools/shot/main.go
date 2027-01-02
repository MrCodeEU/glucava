// Command shot logs in to a running glucava and saves full-page screenshots.
// Development tool: go run ./tools/shot -url http://127.0.0.1:8090 -out /tmp/shots
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// defaultPaths covers every page: dashboard, two activities, every Overview
// range (presets, compare, a custom range and a rejected one), and the
// settings/ops pages. {today-N} in a path is the date N days ago.
const defaultPaths = "/,/activities,/activity/140100,/activity/140098,/stats?range=7d,/stats?range=14d,/stats?range=30d,/stats?range=90d,/stats?range=all," +
	"/stats?range=30d&compare=prev,/stats?from={today-20}&to={today-6},/stats?from=2001-01-01&to=2000-01-01," +
	"/strava,/settings,/tokens,/events,/logs"

var (
	todayRe = regexp.MustCompile(`\{today-(\d+)\}`)
	nonName = regexp.MustCompile(`[^A-Za-z0-9]+`)
)

// problems collects browser console errors, uncaught exceptions and CSP
// violations, so a page that looks fine but is broken still fails the run.
type problems struct {
	mu     sync.Mutex
	where  string
	ignore *regexp.Regexp
	list   []string
}

func (p *problems) setWhere(w string) {
	p.mu.Lock()
	p.where = w
	p.mu.Unlock()
}

func (p *problems) add(kind, msg string) {
	if p.ignore != nil && p.ignore.MatchString(msg) {
		return
	}
	p.mu.Lock()
	p.list = append(p.list, fmt.Sprintf("%s: %s: %s", p.where, kind, strings.TrimSpace(msg)))
	p.mu.Unlock()
}

func (p *problems) listen(ctx context.Context) {
	if err := chromedp.Listen(ctx, func(ev any) {
		switch e := ev.(type) {
		case *runtime.EventConsoleAPICalled:
			if e.Type != runtime.ConsoleAPICalledTypeError {
				return
			}
			var parts []string
			for _, a := range e.Args {
				parts = append(parts, strings.Trim(string(a.Value), `"`)+a.Description)
			}
			p.add("console.error", strings.Join(parts, " "))
		case *runtime.EventExceptionThrown:
			msg := e.ExceptionDetails.Text
			if e.ExceptionDetails.Exception != nil {
				msg += " " + e.ExceptionDetails.Exception.Description
			}
			p.add("exception", msg)
		case *log.EventEntryAdded:
			// Chrome reports CSP violations and failed subresource loads here.
			if e.Entry.Level == log.EntryLevelError {
				p.add("browser log ("+string(e.Entry.Source)+")", e.Entry.Text+" "+e.Entry.URL)
			}
		}
	}); err != nil {
		slog.Error("listen for browser problems", "err", err)
		os.Exit(1)
	}
}

func main() {
	base := flag.String("url", "http://127.0.0.1:8090", "server URL")
	out := flag.String("out", "shots", "output directory")
	email := flag.String("email", "demo@example.test", "login email")
	pass := flag.String("password", "demo-password-123", "login password")
	mode := flag.String("mode", "light", "light or dark")
	width := flag.Int("width", 1280, "viewport width")
	flow := flag.Bool("flow", false, "click through the main actions instead of visiting pages")
	matrix := flag.Bool("matrix", false, "every page at 1280 and 390 px, light and dark (ignores -mode and -width)")
	ignore := flag.String("ignore", "", "regexp of console messages to tolerate, e.g. a script that is not deployed yet")
	lang := flag.String("lang", "", "browser language, e.g. de (glucava follows it while Settings > Language is automatic)")
	paths := flag.String("paths", defaultPaths, "comma-separated paths")
	flag.Parse()

	if err := os.MkdirAll(*out, 0o755); err != nil {
		slog.Error("mkdir out dir", "err", err)
		os.Exit(1)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(os.Getenv("CHROME_PATH")), chromedp.Flag("no-sandbox", true), chromedp.WindowSize(*width, 900))
	if *lang != "" {
		opts = append(opts, chromedp.Flag("lang", *lang))
	}
	actx, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancel()
	ctx, cancel := chromedp.NewContext(actx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()

	probs := &problems{}
	if *ignore != "" {
		re, err := regexp.Compile(*ignore)
		if err != nil {
			slog.Error("bad -ignore", "err", err)
			os.Exit(2)
		}
		probs.ignore = re
	}
	probs.listen(ctx)
	// finish reports collected browser problems; any of them is a failure.
	finish := func() {
		if len(probs.list) == 0 {
			return
		}
		fmt.Fprintf(os.Stderr, "\n%d browser problem(s):\n", len(probs.list))
		for _, l := range probs.list {
			fmt.Fprintln(os.Stderr, "  "+l)
		}
		os.Exit(1)
	}

	curMode, curWidth := *mode, *width
	suffix := func() string {
		if *matrix {
			return fmt.Sprintf("-%d-%s", curWidth, curMode)
		}
		return "-" + curMode
	}
	metrics := func(w int, h int64) error {
		_, err := chromedp.Call(ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
			Width: int64(w), Height: h, DeviceScaleFactor: 1, Mobile: w < 600})
		return err
	}
	shot := func(name string) {
		// Grow the viewport to the page first, so fixed elements (the phone tab
		// bar, toasts) sit at the bottom of the shot, as they would when scrolled there.
		if h, err := chromedp.Run(ctx, chromedp.Evaluate[int64](`Math.ceil(document.documentElement.scrollHeight)`)); err == nil && h > 0 {
			_ = metrics(curWidth, h)
			defer func() { _ = metrics(curWidth, 900) }()
		}
		buf, err := chromedp.Run(ctx, chromedp.FullScreenshot(90))
		if err != nil {
			slog.Error("screenshot", "err", err)
			os.Exit(1)
		}
		f := filepath.Join(*out, name+suffix()+".png")
		if err := os.WriteFile(f, buf, 0o644); err != nil {
			slog.Error("write screenshot", "err", err)
			os.Exit(1)
		}
		fmt.Println(f)
	}
	setMode := chromedp.Action[chromedp.Void](func(c context.Context, t *chromedp.Target) (chromedp.Void, error) {
		return chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.documentElement.dataset.mode=%q`, curMode))(c, t)
	})
	setViewport := func(w int) error {
		curWidth = w
		return metrics(w, 900)
	}

	if err := chromedp.Do(ctx, chromedp.Navigate(*base+"/login"), setMode, chromedp.Sleep(400*time.Millisecond)); err != nil {
		slog.Error("navigate to login", "err", err)
		os.Exit(1)
	}
	if *matrix {
		for _, w := range []int{1280, 390} {
			_ = setViewport(w)
			for _, m := range []string{"light", "dark"} {
				curMode = m
				probs.setWhere(fmt.Sprintf("/login (%dpx, %s)", w, m))
				if err := chromedp.Do(ctx, chromedp.Navigate(*base+"/login"), setMode, chromedp.Sleep(300*time.Millisecond)); err != nil {
					slog.Error("navigate to login", "err", err)
					os.Exit(1)
				}
				shot("login")
			}
		}
		_ = setViewport(1280)
		curMode = "light"
	} else {
		probs.setWhere("/login")
		shot("login")
	}
	probs.setWhere("login form")
	err := chromedp.Do(ctx,
		chromedp.SendKeys("#email", *email), chromedp.SendKeys("#password", *pass),
		chromedp.Click(`form[action="/login"] button[type="submit"]`),
		chromedp.WaitVisible("main"),
	)
	if err != nil {
		slog.Error("login", "err", err)
		os.Exit(1)
	}
	if *flow {
		runFlow(ctx, *base, shot, setMode)
		finish()
		return
	}

	visit := func(p string) {
		name := strings.Trim(nonName.ReplaceAllString(strings.NewReplacer("?range=", "-", "&compare=prev", "-compare", "?from=", "-custom-").Replace(todayRe.ReplaceAllString(p, "d$1")), "-"), "-")
		if name == "" {
			name = "dashboard"
		}
		p = todayRe.ReplaceAllStringFunc(p, func(m string) string {
			n, _ := strconv.Atoi(todayRe.FindStringSubmatch(m)[1])
			return time.Now().AddDate(0, 0, -n).Format("2006-01-02")
		})
		probs.setWhere(fmt.Sprintf("%s (%dpx, %s)", p, curWidth, curMode))
		if err := chromedp.Do(ctx, chromedp.Navigate(*base+p), setMode, chromedp.Sleep(900*time.Millisecond)); err != nil {
			slog.Error("navigate", "path", p, "err", err)
			os.Exit(1)
		}
		// "/settings#tab=notify" opens that Settings tab before the shot.
		if _, tab, ok := strings.Cut(p, "#tab="); ok {
			if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(fmt.Sprintf(`button[data-on\:click="$settingsTab = \"%s\""]`, tab))), chromedp.Sleep(300*time.Millisecond)); err != nil {
				slog.Error("open settings tab", "tab", tab, "err", err)
				os.Exit(1)
			}
		}
		shot(name)
	}
	list := strings.Split(*paths, ",")
	if !*matrix {
		for _, p := range list {
			visit(p)
		}
		finish()
		return
	}
	for _, w := range []int{1280, 390} {
		if err := setViewport(w); err != nil {
			slog.Error("viewport", "err", err)
			os.Exit(1)
		}
		for _, m := range []string{"light", "dark"} {
			curMode = m
			for _, p := range list {
				visit(p)
			}
		}
	}
	finish()
}

func runFlow(ctx context.Context, base string, shot func(string), setMode chromedp.Action[chromedp.Void]) {
	must := func(err error) {
		if err != nil {
			slog.Error("flow step failed", "err", err)
			os.Exit(1)
		}
	}
	text := func(sel string) string {
		s, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS(sel)))
		must(err)
		return s
	}

	// 1. "Check Strava now" should make a new activity appear live, without a reload.
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/"), setMode, chromedp.Sleep(800*time.Millisecond),
		chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/poll"]`)), chromedp.Sleep(7*time.Second)))
	shot("flow1-dashboard-after-poll")
	fmt.Println("dashboard mentions new run:", strings.Contains(text("#live"), "Lunch Run"))

	// 2. Reprocess the failed activity.
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/activity/140098"), setMode, chromedp.Sleep(800*time.Millisecond),
		chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/reprocess"]`)), chromedp.Sleep(5*time.Second)))
	shot("flow2-reprocess")
	fmt.Println("failed activity now done:", strings.Contains(text("#activity-body"), "Done"))

	// 2b. A live patch must not rebuild the activity chart: the same element
	// stays in the page, keeps its rendered SVG, and keeps the zoom.
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/activity/140100"), setMode, chromedp.Sleep(1500*time.Millisecond)))
	kept, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
			const el = document.querySelector('#activity-chart');
			if (!el) return false;
			window.__chartEl = el;
			const ch = el._chart || null;
			window.__zoomBefore = ch ? JSON.stringify(ch.getOption().dataZoom.map(z => [z.start, z.end])) : '';
			return true;
		})()`))
	must(err)
	must(chromedp.Do(ctx, chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/reprocess"]`)), chromedp.Sleep(6*time.Second)))
	same, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
		const el = document.querySelector('#activity-chart');
		return !!el && el === window.__chartEl && !!el.shadowRoot && !!el.shadowRoot.querySelector('svg');
	})()`))
	must(err)
	shot("flow2b-activity-chart-after-patch")
	fmt.Println("activity chart present before patch:", kept, "· same element with rendered SVG after patch:", same)

	// 3. Create a token.
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/tokens"), setMode, chromedp.Sleep(800*time.Millisecond),
		chromedp.SendKeys("#tokenName", "phone"),
		chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/tokens/create"]`)), chromedp.Sleep(1500*time.Millisecond)))
	shot("flow3-token")
	fmt.Println("token shown:", strings.Contains(text("#token-reveal"), "gst_"))

	// 4. Save settings with a changed value, then reload and read it back.
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/settings"), setMode, chromedp.Sleep(800*time.Millisecond),
		chromedp.SetValue(chromedp.CSS("#rangeLow"), "75"),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('#rangeLow').dispatchEvent(new Event('input',{bubbles:true}))`),
		chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/settings"]`)), chromedp.Sleep(1500*time.Millisecond)))
	shot("flow4-settings-saved")
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/settings"), chromedp.Sleep(800*time.Millisecond)))
	low, err := chromedp.Run(ctx, chromedp.Value(chromedp.CSS("#rangeLow")))
	must(err)
	fmt.Println("range low after reload:", low)

	// 5. Test the Strava session.
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/strava"), setMode, chromedp.Sleep(800*time.Millisecond),
		chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/strava/test"]`)), chromedp.Sleep(2500*time.Millisecond)))
	shot("flow5-session-test")
	fmt.Println("session shows Valid:", strings.Contains(text("#strava-status"), "Valid"))

	// 6. Overview layout: hide a card and move another down in the settings,
	// save, reload, and read both back (this exercises the nested signals
	// overviewOn.<id> and the reorder buttons for real).
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/settings"), setMode, chromedp.Sleep(800*time.Millisecond),
		chromedp.Click(chromedp.CSS(`button[data-on\:click="$settingsTab = \"customize\""]`)), chromedp.Sleep(300*time.Millisecond),
		chromedp.Click(chromedp.CSS(`#overviewOn_kpis`)),
		chromedp.Click(chromedp.CSS(`#overview-move-tir-down`)),
		chromedp.SetValue(chromedp.CSS("#overviewOpt_heatmap_metric"), "tir"),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('#overviewOpt_heatmap_metric').dispatchEvent(new Event('change',{bubbles:true}))`),
		chromedp.Click(chromedp.CSS(`button[data-on\:click*="/actions/settings"]`)), chromedp.Sleep(1500*time.Millisecond)))
	shot("flow6-overview-layout-saved")
	must(chromedp.Do(ctx, chromedp.Navigate(base+"/settings"), chromedp.Sleep(800*time.Millisecond)))
	kpisOn, err := chromedp.Run(ctx, chromedp.Evaluate[string](`String(document.querySelector('#overviewOn_kpis').checked)`))
	must(err)
	order, err := chromedp.Run(ctx, chromedp.Evaluate[string](`Array.from(document.querySelectorAll('[id^="overviewOn_"]')).sort((a,b)=>a.parentElement.style.order-b.parentElement.style.order).map(e=>e.id.slice(10)).join(',')`))
	must(err)
	fmt.Println("kpis card enabled after reload (want false):", kpisOn)
	fmt.Println("card order after reload (want agp before tir):", order)
}
