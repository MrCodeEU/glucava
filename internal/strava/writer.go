// Package strava updates Strava activity descriptions through a headless browser
// logged in with the user's own session cookies. Strava's API is not used.
package strava

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// ErrSessionExpired means Strava redirected to the login page.
var ErrSessionExpired = errors.New("strava: session expired")

// ErrRateLimited means Strava answered 429: stop asking for a while.
var ErrRateLimited = errors.New("strava: too many requests (429)")

// ErrActivityNotFound means the edit page redirected away from the activity
// instead of showing it.
var ErrActivityNotFound = errors.New("strava: activity not found (it may have been deleted)")

// SelectorError means an element could not be found with any known selector.
// The LLM repair step keys off this type.
type SelectorError struct {
	Key   string   // "description" or "save"
	Tried []string // selectors that matched nothing
	URL   string
}

// Permanent tells the job queue that retrying will not help.
func (e *SelectorError) Permanent() bool { return true }

func (e *SelectorError) Error() string {
	return fmt.Sprintf("strava: no %s element on %s (tried %s)", e.Key, e.URL, strings.Join(e.Tried, ", "))
}

// Selectors lists CSS candidates in priority order. The first match wins.
// These are unverified guesses at Strava's edit page; adjust them after checking
// the real page, and prefer stable attributes such as name and aria-label.
type Selectors struct {
	Description []string
	Photo       []string // the file input that takes a picture
	Save        []string // used when the description field has no form with a submit button
}

// DefaultSelectors are the built-in candidates.
var DefaultSelectors = Selectors{
	Description: []string{
		`textarea[name="activity[description]"]`,
		`#activity_description`,
		`textarea[name*="description" i]`,
		`textarea[aria-label*="escription" i]`,
		// Strava's edit page (checked 2026-09) renders the description
		// textarea with no id or name at all, and its aria-label is
		// localized (e.g. German "Wie ist es gelaufen?"), so none of the
		// selectors above match on a non-English account. The one other
		// textarea on the page is the private note, which does keep a
		// stable id; picking "the textarea that isn't that one" works
		// regardless of locale, as long as the page has exactly these two.
		`textarea:not(#activity_private_note)`,
	},
	// The edit page's uploader (checked 2026-09) is a dropzone with a hidden
	// <input type=file multiple>; its class names carry a build hash, so match
	// only the stable prefix. "strava-gateway check <id>" lists the file inputs.
	Photo: []string{
		`[class*="MediaUploader--dropzone"] input[type="file"]`,
		`[class*="MediaUploader"] input[type="file"]`,
		`input[type="file"][accept*="image"]`,
		`input[type="file"]`,
	},
	Save: []string{
		`form button[type="submit"]`,
		`form input[type="submit"]`,
	},
}

// Config configures a Writer.
type Config struct {
	BaseURL    string // default https://www.strava.com
	ChromePath string // default: CHROME_PATH, then chromium/chrome on PATH
	NoSandbox  bool   // needed when Chrome runs as root, e.g. in Docker
	UserAgent  string
	Location   *time.Location // zone of times Strava reports without one; default time.Local

	// LoadCookies returns the stored session cookies.
	LoadCookies func() ([]Cookie, error)
	// SaveCookies, if set, receives the browser's cookies after a successful run,
	// so a session that Strava rotates stays valid.
	SaveCookies func([]Cookie) error

	Selectors     Selectors
	Pause         func()        // called between steps to look less robotic; nil means no pause
	Timeout       time.Duration // whole run; default 2 minutes
	LocateTimeout time.Duration // wait for an element; default 15 seconds
	ProbeWait     time.Duration // how long the photo probe watches the page per method; default 8 seconds
	UploadWait    time.Duration // longest wait for the chosen photo to show up in the uploader; default 30 seconds
	SaveTimeout   time.Duration // wait for the page to leave /edit after saving; default 15 seconds
	StartTimeout  time.Duration // wait for Chrome to come up; default 60 seconds (chromedp's own 20 is too short on a busy or slow host)
}

// Writer reads and writes Strava through a signed-in browser (chromedp).
type Writer struct {
	cfg  Config
	busy chan struct{} // holds one token while a browser runs: Strava sees a single session
}

// ErrBusy means the browser was in use for longer than a caller should wait.
var ErrBusy = errors.New("strava: the browser has been busy for too long")

const (
	closeTimeout = 10 * time.Second // for Chrome to shut down
	lockTimeout  = 10 * time.Minute // for the browser to become free
	slowLock     = 30 * time.Second // worth a log line
)

// waitClosed asks Chrome to exit and gives up after closeTimeout: the caller
// holds the browser lock, which nothing may keep forever.
func waitClosed(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		_ = chromedp.Cancel(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeTimeout):
		slog.Warn("the browser did not shut down in time; abandoning it", "after", closeTimeout)
	}
}

// lock takes the browser, waiting at most limit. The returned func frees it.
func (w *Writer) lock(ctx context.Context, limit time.Duration) (func(), error) {
	free := func() { <-w.busy }
	select {
	case w.busy <- struct{}{}:
		return free, nil
	default:
	}
	start := time.Now()
	slow := time.NewTimer(slowLock)
	defer slow.Stop()
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	for {
		select {
		case w.busy <- struct{}{}:
			return free, nil
		case <-slow.C:
			slog.Warn("still waiting for the browser", "waited", time.Since(start).Round(time.Second))
		case <-deadline.C:
			return nil, ErrBusy
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// NewWriter returns a Writer with defaults applied.
func NewWriter(cfg Config) *Writer {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://www.strava.com"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2 * time.Minute
	}
	if cfg.LocateTimeout <= 0 {
		cfg.LocateTimeout = 15 * time.Second
	}
	if cfg.SaveTimeout <= 0 {
		cfg.SaveTimeout = 15 * time.Second
	}
	if cfg.ProbeWait <= 0 {
		cfg.ProbeWait = 8 * time.Second
	}
	if cfg.UploadWait <= 0 {
		cfg.UploadWait = 30 * time.Second
	}
	if cfg.StartTimeout <= 0 {
		cfg.StartTimeout = 60 * time.Second
	}
	if len(cfg.Selectors.Description) == 0 {
		cfg.Selectors.Description = DefaultSelectors.Description
	}
	if len(cfg.Selectors.Photo) == 0 {
		cfg.Selectors.Photo = DefaultSelectors.Photo
	}
	if len(cfg.Selectors.Save) == 0 {
		cfg.Selectors.Save = DefaultSelectors.Save
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"
	}
	return &Writer{cfg: cfg, busy: make(chan struct{}, 1)}
}

var idRe = regexp.MustCompile(`^\d+$`)

// UpdateDescription reads the current description, applies merge, saves, then reloads the page to confirm the text was stored.
func (w *Writer) UpdateDescription(ctx context.Context, stravaID string, merge func(string) string) error {
	if !idRe.MatchString(stravaID) {
		return fmt.Errorf("strava: invalid activity id %q", stravaID)
	}
	editURL := w.cfg.BaseURL + "/activities/" + stravaID + "/edit"

	return w.withBrowser(ctx, func(ctx context.Context) error {
		sel, err := w.openEdit(ctx, editURL)
		if err != nil {
			return err
		}
		existing, err := evalString(ctx, `document.querySelector(`+jsStr(sel)+`).value`)
		if err != nil {
			return err
		}
		if existing == "" {
			// The page may fill the field after load. Read again before treating it as empty.
			w.pause()
			if existing, err = evalString(ctx, `document.querySelector(`+jsStr(sel)+`).value`); err != nil {
				return err
			}
		}
		want := merge(existing)
		if normalize(want) == normalize(existing) {
			return nil // already up to date
		}

		w.pause()
		if err := w.replaceText(ctx, sel, want); err != nil {
			return err
		}
		w.pause()
		if err := w.save(ctx, sel, editURL); err != nil {
			return err
		}

		// Confirm the server stored the text.
		sel, err = w.openEdit(ctx, editURL)
		if err != nil {
			return err
		}
		got, err := evalString(ctx, `document.querySelector(`+jsStr(sel)+`).value`)
		if err != nil {
			return err
		}
		if normalize(got) != normalize(want) {
			slog.Warn("description read back differs from what was written", "activity", stravaID, "before_save_equals_read_back", normalize(existing) == normalize(got), "field_matched_before_save", true, "diff", describeMismatch(want, got))
			return errors.New("strava: verification failed: saved description differs from the intended text")
		}
		return w.exportCookies(ctx)
	})
}

// Description returns the activity's current description, read from the edit
// page the same way a write reads it. Nothing is saved.
func (w *Writer) Description(ctx context.Context, stravaID string) (string, error) {
	var got string
	err := w.UpdateDescription(ctx, stravaID, func(existing string) string {
		got = existing
		return existing
	})
	return got, err
}

// SameText reports whether two descriptions differ only in ways Strava
// introduces itself, such as line endings.
func SameText(a, b string) bool { return normalize(a) == normalize(b) }

// replaceText makes the description field hold exactly want, then checks that
// it does. Strava's edit page has been seen saving the new text with the old
// text still behind it (every reprocess stacked one more block), so the field
// is replaced the way a paste over a selection would: select everything, then
// insert through the browser's own input path, which the page's editor
// handles like typing. Setting the value from script is the fallback. If the
// field still does not hold want, nothing is saved.
func (w *Writer) replaceText(ctx context.Context, sel, want string) error {
	selectAll := `(function(sel){const el=document.querySelector(sel);el.focus();el.select();return 'ok'})(` + jsStr(sel) + `)`
	read := `document.querySelector(` + jsStr(sel) + `).value`
	methods := []struct {
		name string
		run  func() error
	}{
		{"insert", func() error {
			if _, err := evalString(ctx, selectAll); err != nil {
				return err
			}
			_, err := chromedp.Call(ctx, input.InsertText, input.InsertTextParams{Text: want})
			return err
		}},
		{"set", func() error {
			_, err := evalString(ctx, setValueJS(sel, want))
			return err
		}},
	}
	for _, m := range methods {
		if err := m.run(); err != nil {
			slog.Warn("description field: entering the text failed", "method", m.name, "err", err)
			continue
		}
		w.pause()
		got, err := evalString(ctx, read)
		if err != nil {
			return err
		}
		if normalize(got) == normalize(want) {
			return nil
		}
		slog.Warn("description field does not hold the new text", "method", m.name, "diff", describeMismatch(want, got))
	}
	return errors.New("strava: the description field did not take the new text; nothing was saved")
}

// UploadPhoto hands png to the edit page's media uploader the way a chosen file arrives (see photoInjectJS), waits for
// the uploader to send it to Strava's storage, saves the form, and checks that
// the reopened edit page lists one more photo. Anything short of that is an
// error, and none of those errors is retried: the photo may have arrived.
func (w *Writer) UploadPhoto(ctx context.Context, stravaID, name string, png []byte) error {
	if !idRe.MatchString(stravaID) {
		return fmt.Errorf("strava: invalid activity id %q", stravaID)
	}
	editURL := w.cfg.BaseURL + "/activities/" + stravaID + "/edit"

	return w.withBrowser(ctx, func(ctx context.Context) error {
		descSel, err := w.openEdit(ctx, editURL)
		if err != nil {
			return err
		}
		photoSel, err := w.locate(ctx, "photo", editURL, w.cfg.Selectors.Photo)
		if err != nil {
			return err
		}
		before, err := mediaOnPage(ctx)
		if err != nil {
			return permanentErr{err}
		}
		net := watchRequests(ctx)

		w.pause()
		if res, err := evalString(ctx, photoInjectJS("input-change-event", photoSel, png)); err != nil || res != "ok" {
			return permanentErr{fmt.Errorf("strava: hand the photo to the uploader: %v %s", err, res)}
		}
		// The uploader sends the file to storage as soon as it has it. Saving
		// before that finishes would drop it.
		if err := w.waitUploaded(ctx, net, w.cfg.UploadWait); err != nil {
			slog.Error("photo upload did not finish", "requests", net.filtered(), "page", photoState(ctx))
			return permanentErr{fmt.Errorf("strava: the uploader did not send the photo within %s (nothing was saved; the page's uploader may have changed)", w.cfg.UploadWait)}
		}

		w.pause()
		if err := w.save(ctx, descSel, editURL); err != nil {
			return err
		}

		// Confirm: the reopened edit page lists the photo among the activity's media.
		deadline := time.Now().Add(w.cfg.LocateTimeout)
		for {
			if _, err := w.openEdit(ctx, editURL); err != nil {
				return err
			}
			if n, err := mediaOnPage(ctx); err == nil && n > before {
				break
			}
			if time.Now().After(deadline) {
				slog.Error("photo not visible after saving", "requests", net.filtered(), "page", photoState(ctx))
				return permanentErr{errors.New("strava: saved, but the reopened edit page lists no new photo; check the activity on Strava before trying again, or a second copy may be added")}
			}
			if err := sleep(ctx, 2*time.Second); err != nil {
				return err
			}
		}
		return w.exportCookies(ctx)
	})
}

// mediaOnPage returns how many photos and videos the edit page lists for the
// activity, read from the props of its React media uploader.
func mediaOnPage(ctx context.Context) (int, error) {
	s, err := evalString(ctx, `(function(){
	  const el=document.querySelector('[data-react-class="MediaUploader"]');
	  if(!el)return 'no uploader';
	  try{const m=JSON.parse(el.getAttribute('data-react-props')).media;
	      return Array.isArray(m)?String(m.length):'no media list'}catch(e){return 'bad props'}})()`)
	if err != nil {
		return 0, err
	}
	n, cerr := strconv.Atoi(s)
	if cerr != nil {
		return 0, fmt.Errorf("strava: cannot read the activity's media from the edit page (%s)", s)
	}
	return n, nil
}

// waitUploaded polls until the uploader has registered the photo and sent it
// to storage.
func (w *Writer) waitUploaded(ctx context.Context, net *requestLog, max time.Duration) error {
	deadline := time.Now().Add(max)
	for !net.uploaded() {
		if time.Now().After(deadline) {
			return errors.New("no upload")
		}
		if err := sleep(ctx, 300*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// uploaded reports whether two PUTs succeeded, one of them to /photos/metadata:
// the uploader registering the photo, then sending its bytes to storage.
func (l *requestLog) uploaded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	ok, meta := 0, false
	for _, line := range l.lines {
		if strings.HasPrefix(line, "PUT ") && strings.HasSuffix(line, "-> 200") {
			ok++
			meta = meta || strings.Contains(line, "/photos/metadata")
		}
	}
	return ok >= 2 && meta
}

// permanentErr marks a failure that the job queue must not retry: an upload
// that may or may not have arrived is not safe to repeat blindly.
type permanentErr struct{ error }

func (permanentErr) Permanent() bool { return true }
func (e permanentErr) Unwrap() error { return e.error }

// photoStateJS describes the uploader area for diagnosing a photo that does not
// arrive: its markup, dialogs, visible buttons and the first images.
const photoStateJS = `JSON.stringify((function(){
  const cut=(s,n)=>(s||'').replace(/\s+/g,' ').trim().slice(0,n);
  const up=document.querySelector('[class*="MediaUploader"]');
  const box=up&&(up.parentElement&&up.parentElement.parentElement||up.parentElement||up);
  const vis=e=>!!(e.offsetWidth||e.offsetHeight||e.getClientRects().length);
  return {url:location.pathname,
    uploader:box?cut(box.outerHTML,2500):'(no MediaUploader element)',
    dialogs:[...document.querySelectorAll('[role=dialog],dialog')].filter(vis).map(e=>cut(e.innerText,300)),
    buttons:[...document.querySelectorAll('button')].filter(vis).map(e=>cut(e.innerText||e.getAttribute('aria-label'),40)).filter(Boolean).slice(0,30),
    images:[...document.querySelectorAll('img')].slice(0,12).map(e=>cut(e.currentSrc||e.src,90))}
})())`

func photoState(ctx context.Context) string {
	s, err := evalString(ctx, photoStateJS)
	if err != nil {
		return "(could not read the page: " + err.Error() + ")"
	}
	return s
}

// PhotoTry is what the page did after one way of handing it the file.
type PhotoTry struct {
	Method     string
	Requests   string // uploads the page made, without analytics and error reporting
	Blobs      int    // preview images/videos made from the chosen file
	Dialogs    string
	State      string
	Screenshot []byte
}

// noiseHosts are trackers the edit page talks to all the time.
var noiseHosts = []string{"snowplowanalytics", "google-analytics", "googlesyndication", "sentry.io", "doubleclick", "googletagmanager"}

func (l *requestLog) filtered() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var keep []string
	for _, line := range l.lines {
		noise := false
		for _, h := range noiseHosts {
			if strings.Contains(line, h) {
				noise = true
			}
		}
		if !noise {
			keep = append(keep, line)
		}
	}
	if len(keep) == 0 {
		return "none"
	}
	return strings.Join(keep, "; ")
}

// photoMethods are the ways to hand a file to a page's uploader. The real
// one depends on how the page's script listens for it.
var photoMethods = []string{"cdp-set-files", "input-change-event", "drop-event"}

// photoInjectJS gives the uploader the file without a real click: it builds a
// File in the page and either sets it on the input and fires change, or drops
// it on the dropzone like a drag and drop would.
func photoInjectJS(method, sel string, png []byte) string {
	return `(function(sel,b64,mode){
	  const bin=atob(b64), u=new Uint8Array(bin.length);
	  for(let i=0;i<bin.length;i++)u[i]=bin.charCodeAt(i);
	  const f=new File([u],'glucava.png',{type:'image/png'});
	  const dt=new DataTransfer(); dt.items.add(f);
	  const el=document.querySelector(sel); if(!el)return 'no input';
	  if(mode==='input-change-event'){
	    el.files=dt.files;
	    el.dispatchEvent(new Event('input',{bubbles:true}));
	    el.dispatchEvent(new Event('change',{bubbles:true}));
	    return 'ok';
	  }
	  const zone=el.closest('[role=presentation]')||el.parentElement;
	  for(const t of ['dragenter','dragover','drop']){
	    zone.dispatchEvent(new DragEvent(t,{bubbles:true,cancelable:true,dataTransfer:dt}));
	  }
	  return 'ok'})(` + jsStr(sel) + `,` + jsStr(base64.StdEncoding.EncodeToString(png)) + `,` + jsStr(method) + `)`
}

// ProbePhoto is a dry run of the photo upload. For each way of handing the
// page a file it loads the edit page fresh, hands over png, waits, and reports
// what the page did. It never saves the form. The uploader itself may already
// send the file to Strava.
func (w *Writer) ProbePhoto(ctx context.Context, stravaID string, png []byte) ([]PhotoTry, error) {
	if !idRe.MatchString(stravaID) {
		return nil, fmt.Errorf("strava: invalid activity id %q", stravaID)
	}
	editURL := w.cfg.BaseURL + "/activities/" + stravaID + "/edit"
	dir, err := os.MkdirTemp("", "glucava-photo-")
	if err != nil {
		return nil, err
	}
	defer removeDir(dir)
	file := filepath.Join(dir, "probe.png")
	if err := os.WriteFile(file, png, 0o600); err != nil {
		return nil, err
	}
	var out []PhotoTry
	err = w.withBrowser(ctx, func(ctx context.Context) error {
		net := watchRequests(ctx)
		for _, method := range photoMethods {
			if _, err := w.openEdit(ctx, editURL); err != nil {
				return err
			}
			sel, err := w.locate(ctx, "photo", editURL, w.cfg.Selectors.Photo)
			if err != nil {
				return err
			}
			if err := sleep(ctx, w.cfg.ProbeWait/4); err != nil { // let the page finish loading
				return err
			}
			net.reset()
			if method == "cdp-set-files" {
				if err := chromedp.Do(ctx, chromedp.SetUploadFiles(chromedp.CSS(sel), []string{file})); err != nil {
					return err
				}
			} else if res, err := evalString(ctx, photoInjectJS(method, sel, png)); err != nil || res != "ok" {
				return fmt.Errorf("strava: %s: %v %s", method, err, res)
			}
			if err := sleep(ctx, w.cfg.ProbeWait); err != nil {
				return err
			}
			t := PhotoTry{Method: method, Requests: net.filtered(), State: photoState(ctx)}
			blobs, _ := evalString(ctx, `String(document.querySelectorAll('img[src^="blob:"],video[src^="blob:"],img[src^="data:image"]').length)`)
			t.Blobs, _ = strconv.Atoi(blobs)
			t.Dialogs, _ = evalString(ctx, `JSON.stringify([...document.querySelectorAll('[role=dialog],dialog,[class*="odal"]')].filter(e=>e.offsetWidth||e.offsetHeight).map(e=>(e.innerText||'').replace(/\s+/g,' ').trim().slice(0,300)))`)
			t.Screenshot, _ = chromedp.Run(ctx, chromedp.FullScreenshot(80))
			out = append(out, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (l *requestLog) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = nil
	l.byID = map[network.RequestID]int{}
}

// requestLog remembers the uploads the page makes, for diagnosing a photo that
// does not arrive.
type requestLog struct {
	mu    sync.Mutex
	lines []string
	byID  map[network.RequestID]int
}

func watchRequests(ctx context.Context) *requestLog {
	l := &requestLog{byID: map[network.RequestID]int{}}
	_, _ = chromedp.Call(ctx, network.Enable, network.EnableParams{})
	// Listen returns an error only for a context without a browser, which
	// the callers never pass; the log then stays empty.
	_ = chromedp.Listen(ctx, func(ev any) {
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if e.Request.Method == "GET" || e.Request.Method == "OPTIONS" || e.Request.Method == "HEAD" {
				return
			}
			u := e.Request.URL
			if i := strings.IndexAny(u, "?#"); i >= 0 {
				u = u[:i]
			}
			l.mu.Lock()
			l.byID[e.RequestID] = len(l.lines)
			l.lines = append(l.lines, e.Request.Method+" "+u)
			l.mu.Unlock()
		case *network.EventResponseReceived:
			l.mu.Lock()
			if i, ok := l.byID[e.RequestID]; ok {
				l.lines[i] += " -> " + strconv.Itoa(int(e.Response.Status))
			}
			l.mu.Unlock()
		}
	})
	return l
}

func (l *requestLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.lines) == 0 {
		return "none"
	}
	return strings.Join(l.lines, "; ")
}

// CheckSession reports ErrSessionExpired when the stored cookies no longer log in.
func (w *Writer) CheckSession(ctx context.Context) error {
	return w.withBrowser(ctx, func(ctx context.Context) error {
		loc, err := w.navigate(ctx, w.cfg.BaseURL+"/dashboard")
		if err != nil {
			return err
		}
		if isLoginURL(loc) {
			return ErrSessionExpired
		}
		return w.exportCookies(ctx)
	})
}

// openEdit loads the edit page, checks the login, and returns the matching description selector.
func (w *Writer) openEdit(ctx context.Context, editURL string) (string, error) {
	loc, err := w.navigate(ctx, editURL)
	if err != nil {
		return "", err
	}
	if isLoginURL(loc) {
		return "", ErrSessionExpired
	}
	if redirectedAway(editURL, loc) {
		return "", permanentErr{ErrActivityNotFound}
	}
	return w.locate(ctx, "description", loc, w.cfg.Selectors.Description)
}

// redirectedAway reports whether the browser ended up somewhere other than
// the edit page it was sent to (a different path, ignoring query string).
// Strava has been observed (checked 2026-09-27, one real deleted activity)
// to send a browser navigating to a deleted activity's edit page somewhere
// else entirely rather than rendering that page with an error; this catches
// that case before it is mistaken for a broken selector on a page that is
// otherwise the right one.
func redirectedAway(requestedURL, finalURL string) bool {
	req, err1 := url.Parse(requestedURL)
	fin, err2 := url.Parse(finalURL)
	if err1 != nil || err2 != nil || fin.Path == "" {
		return false // can't tell; let the selector check run rather than guess
	}
	return strings.TrimRight(req.Path, "/") != strings.TrimRight(fin.Path, "/")
}

func (w *Writer) navigate(ctx context.Context, u string) (string, error) {
	if err := chromedp.Do(ctx, chromedp.Navigate(u)); err != nil {
		return "", fmt.Errorf("strava: open %s: %w", u, err)
	}
	loc, err := chromedp.Run(ctx, chromedp.Location())
	if err != nil {
		return "", fmt.Errorf("strava: open %s: %w", u, err)
	}
	return loc, nil
}

// locate polls until one of the candidates matches, then returns it.
func (w *Writer) locate(ctx context.Context, key, pageURL string, candidates []string) (string, error) {
	js := `(function(c){for(const s of c){try{if(document.querySelector(s))return s}catch(e){}}return ""})(` + jsJSON(candidates) + `)`
	deadline := time.Now().Add(w.cfg.LocateTimeout)
	for {
		found, err := evalString(ctx, js)
		if err != nil {
			return "", err
		}
		if found != "" {
			return found, nil
		}
		if time.Now().After(deadline) {
			return "", &SelectorError{Key: key, Tried: candidates, URL: pageURL}
		}
		if err := sleep(ctx, 200*time.Millisecond); err != nil {
			return "", err
		}
	}
}

// save clicks the submit button of the description's form and waits for the page to move on.
func (w *Writer) save(ctx context.Context, descSel, editURL string) error {
	js := `(function(sel,cands){
	  const el=document.querySelector(sel); const f=el.form||el.closest('form'); let b=null;
	  if(f){b=f.querySelector('button[type=submit],input[type=submit]')}
	  if(!b){for(const s of cands){b=document.querySelector(s);if(b)break}}
	  if(b){setTimeout(()=>b.click(),0);return 'click'}
	  if(f){setTimeout(()=>f.requestSubmit(),0);return 'submit'}
	  return ''})(` + jsStr(descSel) + `,` + jsJSON(w.cfg.Selectors.Save) + `)`
	how, err := evalString(ctx, js)
	if err != nil {
		return err
	}
	if how == "" {
		return &SelectorError{Key: "save", Tried: w.cfg.Selectors.Save, URL: editURL}
	}

	// Wait for the page to leave the edit URL. If it does not, the verification
	// step reports what went wrong.
	deadline := time.Now().Add(w.cfg.SaveTimeout)
	for time.Now().Before(deadline) {
		if err := sleep(ctx, 200*time.Millisecond); err != nil {
			return err
		}
		loc, err := chromedp.Run(ctx, chromedp.Location())
		if err != nil {
			continue // the page is navigating
		}
		if !strings.HasSuffix(strings.TrimRight(strings.SplitN(loc, "?", 2)[0], "/"), "/edit") {
			return nil
		}
	}
	return nil
}

// withBrowser starts Chrome, sets the stored cookies, and runs fn.
func (w *Writer) withBrowser(ctx context.Context, fn func(context.Context) error) error {
	unlock, err := w.lock(ctx, lockTimeout)
	if err != nil {
		return err
	}
	defer unlock()

	cookies, err := w.cfg.LoadCookies()
	if err != nil {
		return err
	}
	if len(cookies) == 0 {
		return ErrSessionExpired
	}
	return w.withFreshBrowser(ctx, func(ctx context.Context) error {
		if err := chromedp.Do(ctx, w.setCookies(cookies)); err != nil {
			return fmt.Errorf("strava: set cookies: %w", err)
		}
		return fn(ctx)
	})
}

// withFreshBrowser starts Chrome with no cookies of its own and runs fn.
// Callers that need the stored session use withBrowser instead.
func (w *Writer) withFreshBrowser(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, w.cfg.Timeout)
	defer cancel()
	start := time.Now()
	bctx, closeBrowser, err := w.launch(ctx, nil)
	if err != nil {
		return err
	}
	defer closeBrowser()
	err = fn(bctx)
	slog.Debug("browser run", "took", time.Since(start).Round(time.Millisecond), "ok", err == nil)
	return err
}

// launch starts Chrome with an empty profile in a private directory and
// returns its context plus a close func that stops Chrome and deletes the
// profile. extra options are appended after the defaults.
func (w *Writer) launch(ctx context.Context, extra []chromedp.ExecAllocatorOption) (context.Context, func(), error) {
	path, err := w.chromePath()
	if err != nil {
		return nil, nil, err
	}

	// The profile holds cookies while Chrome runs. Keep it in a private
	// directory of our own and delete it afterwards.
	profile, err := os.MkdirTemp("", "glucava-chrome-*")
	if err != nil {
		return nil, nil, fmt.Errorf("strava: create browser profile: %w", err)
	}

	opts := append([]chromedp.ExecAllocatorOption(nil), chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.ExecPath(path), chromedp.UserAgent(w.cfg.UserAgent), chromedp.UserDataDir(profile),
		chromedp.StartTimeout(w.cfg.StartTimeout))
	if w.cfg.NoSandbox {
		opts = append(opts, chromedp.Flag("no-sandbox", true), chromedp.Flag("disable-dev-shm-usage", true))
	}
	opts = append(opts, extra...)
	chromeOut := &limitedWriter{max: 4096}
	opts = append(opts, chromedp.ModifyCmdFunc(func(c *exec.Cmd) { c.Stderr, c.WaitDelay = chromeOut, closeTimeout }))
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	bctx, cancelBrowser := chromedp.NewContext(allocCtx, chromedp.WithErrorf(quietErrorf))
	// Chrome may leave children holding its output open; do not wait on them.
	closeBrowser := func() {
		cancelBrowser()
		// Waits for Chrome to exit before the profile is deleted. Only for a
		// browser that came up: otherwise chromedp.Cancel never returns.
		if c := chromedp.FromContext(bctx); c != nil && c.Browser != nil {
			waitClosed(bctx)
		}
		cancelAlloc()
		removeDir(profile)
	}

	if err := chromedp.Do(bctx, chromedp.Navigate("about:blank")); err != nil {
		closeBrowser()
		if out := strings.TrimSpace(chromeOut.String()); out != "" {
			err = fmt.Errorf("%w (chrome: %s)", err, out)
		}
		if strings.Contains(err.Error(), "Resource temporarily unavailable") || strings.Contains(err.Error(), "Cannot fork") {
			err = fmt.Errorf("%w; the container is out of processes: leftover Chrome processes are probably not being reaped (run with an init, e.g. --init) or pids_limit is too low", err)
		}
		return nil, nil, fmt.Errorf("strava: start browser: %w", err)
	}
	return bctx, closeBrowser, nil
}

func (w *Writer) setCookies(cookies []Cookie) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		for _, c := range cookies {
			p := network.SetCookieParams{Name: c.Name, Value: c.Value, Path: pathOr(c.Path),
				Secure: new(c.Secure), HTTPOnly: new(c.HTTPOnly)}
			if c.Domain != "" {
				p.Domain = c.Domain
			} else {
				p.URL = w.cfg.BaseURL
			}
			if !c.Expires.IsZero() {
				p.Expires = cdp.TimeSinceEpoch(float64(c.Expires.UnixNano()) / 1e9)
			}
			if _, err := cdp.Call(ctx, t, network.SetCookie, p); err != nil {
				return fmt.Errorf("set cookie %s: %w", c.Name, err)
			}
		}
		return nil
	})
}

// exportCookies hands the browser's current cookies to SaveCookies.
func (w *Writer) exportCookies(ctx context.Context) error {
	if w.cfg.SaveCookies == nil {
		return nil
	}
	var out []Cookie
	err := func() error {
		got, err := chromedp.Call(ctx, network.GetCookies, network.GetCookiesParams{URLs: []string{w.cfg.BaseURL}})
		if err != nil {
			return err
		}
		for _, c := range got.Cookies {
			ck := Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly}
			if c.Expires > 0 {
				ck.Expires = time.Unix(int64(c.Expires), 0).UTC()
			}
			out = append(out, ck)
		}
		return nil
	}()
	if err != nil {
		return fmt.Errorf("strava: read cookies: %w", err)
	}
	return w.cfg.SaveCookies(out)
}

func (w *Writer) chromePath() (string, error) {
	if w.cfg.ChromePath != "" {
		return w.cfg.ChromePath, nil
	}
	if p := os.Getenv("CHROME_PATH"); p != "" {
		return p, nil
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("strava: no Chrome or Chromium found; set CHROME_PATH")
}

func (w *Writer) pause() {
	if w.cfg.Pause != nil {
		w.cfg.Pause()
	}
}

// isLoginURL reports whether loc is a Strava login or session page.
func isLoginURL(loc string) bool {
	u, err := url.Parse(loc)
	if err != nil {
		return false
	}
	p := u.Path
	return strings.HasPrefix(p, "/login") || strings.HasPrefix(p, "/session")
}

// describeMismatch says how got differs from want without logging the text
// itself (a description is the user's own words): lengths in runes, line
// counts, how often the invisible block markers occur, and the code points
// around the first difference.
func describeMismatch(want, got string) string {
	w, g := []rune(normalize(want)), []rune(normalize(got))
	i := 0
	for i < len(w) && i < len(g) && w[i] == g[i] {
		i++
	}
	cps := func(r []rune) string {
		lo, hi := max(i-4, 0), min(i+8, len(r))
		parts := make([]string, 0, hi-lo)
		for _, c := range r[lo:hi] {
			if c < 0x80 && c > 0x20 {
				parts = append(parts, "ascii")
				continue
			}
			parts = append(parts, fmt.Sprintf("U+%04X", c))
		}
		return strings.Join(parts, " ")
	}
	count := func(s, sub string) int { return strings.Count(s, sub) }
	return fmt.Sprintf("runes want=%d got=%d, lines want=%d got=%d, first difference at rune %d; "+
		"want start/end sentinels %d/%d, got %d/%d; want[%s] got[%s]",
		len(w), len(g), strings.Count(normalize(want), "\n")+1, strings.Count(normalize(got), "\n")+1, i,
		count(want, "\u200b\u2060"), count(want, "\u2062\u2064"), count(got, "\u200b\u2060"), count(got, "\u2062\u2064"),
		cps(w), cps(g))
}

func normalize(s string) string {
	// A line break right after a block's end marker is not told apart: Strava
	// has been seen dropping it when the next block starts there.
	s = strings.ReplaceAll(s, "\xe2\x81\xa2\xe2\x81\xa4\n", "\xe2\x81\xa2\xe2\x81\xa4")
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func pathOr(p string) string {
	if p == "" {
		return "/"
	}
	return p
}

// evalString evaluates into *string so a JavaScript null still gives "" and
// no error, as chromedp before v0.19 did (Evaluate[string] now returns
// ErrJSNull for it).
func evalString(ctx context.Context, expr string) (string, error) {
	out, err := chromedp.Run(ctx, chromedp.Evaluate[*string](expr))
	if err != nil {
		return "", fmt.Errorf("strava: page script: %w", err)
	}
	if out == nil {
		return "", nil
	}
	return *out, nil
}

func setValueJS(sel, val string) string {
	return `(function(sel,val){
	  const el=document.querySelector(sel);
	  const set=Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el),'value').set;
	  el.focus(); set.call(el,val);
	  el.dispatchEvent(new Event('input',{bubbles:true}));
	  el.dispatchEvent(new Event('change',{bubbles:true}));
	  return el.value})(` + jsStr(sel) + `,` + jsStr(val) + `)`
}

func jsStr(s string) string { return jsJSON(s) }

func jsJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// limitedWriter keeps the first max bytes of Chrome's stderr for error messages.
type limitedWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.max - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (l *limitedWriter) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// removeDir deletes dir. Chrome helper processes can still write for a moment
// after the main process exits, so it retries until the directory is gone.
func removeDir(dir string) {
	for range 20 {
		_ = os.RemoveAll(dir)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// quietErrorf is chromedp's error logger without its "unhandled node event"
// lines, which report harmless DOM events it has no use for.
func quietErrorf(format string, args ...any) {
	if strings.Contains(format, "unhandled node event") {
		return
	}
	slog.Error(fmt.Sprintf(format, args...))
}
