package strava

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Viewport of the remote browser. The client scales its pointer coordinates
// to this size, so it is also the size of every streamed frame.
const (
	RemoteWidth  = 1280
	RemoteHeight = 800
)

// remoteLockWait is how long StartRemote waits for a running poll or write.
var remoteLockWait = 30 * time.Second

// ErrRemoteBusy is returned when a remote browser is already open.
var ErrRemoteBusy = errors.New("strava: a remote browser session is already open")

// RemoteInput is one input event from the user's browser. Type is one of
// "move", "down", "up", "wheel", "keydown", "keyup", "text".
type RemoteInput struct {
	Type      string  `json:"type"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Button    string  `json:"button"` // "left", "middle", "right"
	DeltaX    float64 `json:"dx"`
	DeltaY    float64 `json:"dy"`
	Key       string  `json:"key"`
	Code      string  `json:"code"`
	Text      string  `json:"text"`
	Modifiers int64   `json:"mod"` // CDP bitmask: 1 alt, 2 ctrl, 4 meta, 8 shift
}

// RemoteSession is a live Chrome the user drives from the Glucava UI to sign
// in to Strava by hand. Nothing typed into it is stored or logged; only the
// resulting cookies are kept, through the same path as a cookie import.
//
// Frames are delivered latest-wins: a slow client skips frames instead of
// making Chrome queue them.
type RemoteSession struct {
	w      *Writer
	ctx    context.Context
	cancel context.CancelFunc
	close  func()

	mainFrame cdp.FrameID // the top-level frame; set before the first navigation
	frames    chan []byte
	done      chan struct{}
	once      sync.Once

	mu      sync.Mutex
	cookies []Cookie
	err     error
}

// StartRemote opens a remote browser on Strava's login page. It lives for at
// most ttl or until Close. Only one session exists at a time, and it holds the
// Writer's lock so no description write runs while the user is signing in.
func (w *Writer) StartRemote(ctx context.Context, ttl time.Duration) (*RemoteSession, error) {
	// A poll or write holds the lock for the length of its run; wait a
	// little for it instead of failing the click.
	for deadline := time.Now().Add(remoteLockWait); !w.mu.TryLock(); {
		if time.Now().After(deadline) {
			return nil, ErrRemoteBusy
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	// The session outlives the request that opened it, so it takes ctx's
	// values only, not its cancellation.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ttl)
	unlock := func() { w.mu.Unlock() }

	bctx, closeBrowser, err := w.launch(rctx, remoteOptions())
	if err != nil {
		cancel()
		unlock()
		return nil, err
	}
	s := &RemoteSession{
		w: w, ctx: bctx, cancel: cancel,
		frames: make(chan []byte, 1),
		done:   make(chan struct{}),
	}
	s.close = func() {
		s.once.Do(func() {
			cancel()
			closeBrowser()
			close(s.done)
			unlock()
		})
	}

	if err := s.setup(); err != nil {
		s.close()
		return nil, err
	}
	go s.watch()
	return s, nil
}

// remoteOptions makes the browser look like an ordinary desktop Chrome
// rather than an automation harness: no automation infobar flag and no
// AutomationControlled blink feature. The user signs in by hand with their
// own account; this only avoids needless bot challenges.
func remoteOptions() []chromedp.ExecAllocatorOption {
	return []chromedp.ExecAllocatorOption{
		chromedp.Flag("enable-automation", false),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.WindowSize(RemoteWidth, RemoteHeight),
	}
}

// ssoSites are the sign-in providers Strava offers, plus the captcha hosts
// they embed. Page loads anywhere else are refused, so the remote browser
// cannot be used to browse the web from the server.
var ssoSites = []string{
	"google.com", "gstatic.com", "recaptcha.net", "googleusercontent.com",
	"youtube.com", // accounts.youtube.com: Google's sign-in hops through it to set the session
	"apple.com", "facebook.com", "fbcdn.net",
}

// googleSite matches Google's sign-in hosts on any of its country domains
// (accounts.google.at, accounts.google.co.uk, accounts.google.com.br, ...):
// Google redirects to the one for the user's country.
var googleSite = regexp.MustCompile(`^([a-z0-9-]+\.)*google\.(com|[a-z]{2}|(co|com)\.[a-z]{2})$`)

// allowedPage reports whether the remote browser may load a page from host.
func (s *RemoteSession) allowedPage(host string) bool {
	base, err := url.Parse(s.w.cfg.BaseURL)
	if err == nil && sameSite(host, base.Hostname()) {
		return true
	}
	if googleSite.MatchString(host) {
		return true
	}
	for _, site := range ssoSites {
		if host == site || strings.HasSuffix(host, "."+site) {
			return true
		}
	}
	return false
}

func (s *RemoteSession) setup() error {
	// Listen fails only for a context without a browser; StartRemote always
	// passes one, and the Do below reports such a context anyway.
	_ = chromedp.Listen(s.ctx, func(ev any) {
		if rp, ok := ev.(*fetch.EventRequestPaused); ok {
			go s.gate(rp)
			return
		}
		f, ok := ev.(*page.EventScreencastFrame)
		if !ok {
			return
		}
		// cdproto decodes the frame to JPEG bytes; the client takes base64 text.
		data := []byte(base64.StdEncoding.EncodeToString(f.Data))
		// Ack off the event goroutine: a listener must not run a command.
		go func() {
			_, _ = chromedp.Call(s.ctx, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: f.SessionID})
		}()
		select { // latest wins
		case <-s.frames:
		default:
		}
		select {
		case s.frames <- data:
		default:
		}
	})
	err := chromedp.Do(s.ctx,
		s.maskAutomation(),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			tree, err := cdp.Call(ctx, t, page.GetFrameTree, cdp.Empty{})
			if err == nil {
				s.mainFrame = tree.FrameTree.Frame.ID
			}
			return err
		}),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			_, err := cdp.Call(ctx, t, fetch.Enable, fetch.EnableParams{
				Patterns: []*fetch.RequestPattern{{ResourceType: network.ResourceTypeDocument}},
			})
			return err
		}),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			_, err := cdp.Call(ctx, t, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
				Width: RemoteWidth, Height: RemoteHeight, DeviceScaleFactor: 1,
			})
			return err
		}),
		chromedp.Navigate(s.w.cfg.BaseURL+"/login"),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			_, err := cdp.Call(ctx, t, page.StartScreencast, page.StartScreencastParams{
				Format: page.StartScreencastFormatJpeg, Quality: new(int64(60)),
				MaxWidth: RemoteWidth, MaxHeight: RemoteHeight, EveryNthFrame: 1,
			})
			return err
		}),
	)
	if err != nil {
		return fmt.Errorf("strava: open remote browser: %w", err)
	}
	return nil
}

// frameSites are hosts that sign-in pages may embed as frames on top of the
// page allowlist: Google's cookie-sync frames and the usual captcha providers.
var frameSites = []string{"youtube.com", "hcaptcha.com", "cloudflare.com", "arkoselabs.com"}

// allowedFrame reports whether a sub-frame may load from host.
func (s *RemoteSession) allowedFrame(host string) bool {
	if s.allowedPage(host) {
		return true
	}
	for _, site := range frameSites {
		if host == site || strings.HasSuffix(host, "."+site) {
			return true
		}
	}
	return false
}

// privateHost reports whether host is a loopback, private or link-local
// address or a local name. The server's own network is never reachable
// from the remote browser, except the configured Strava base (tests).
func (s *RemoteSession) privateHost(host string) bool {
	if base, err := url.Parse(s.w.cfg.BaseURL); err == nil && host == base.Hostname() {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified())
}

// gate lets a page load through or refuses it: top-level navigations must be
// on the page allowlist, frames on the page or frame allowlist, and nothing
// may reach a private address. It fails closed if the main frame is unknown.
// Only the URL host is looked at; nothing from the request is logged.
func (s *RemoteSession) gate(rp *fetch.EventRequestPaused) {
	u, err := url.Parse(rp.Request.URL)
	allow := err == nil && s.mainFrame != ""
	if allow && u.Scheme != "about" && u.Scheme != "data" {
		host := u.Hostname()
		switch {
		case s.privateHost(host):
			allow = false
		case rp.FrameID == s.mainFrame:
			allow = s.allowedPage(host)
		default:
			allow = s.allowedFrame(host)
		}
	}
	if allow {
		_, _ = chromedp.Call(s.ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: rp.RequestID})
		return
	}
	_, _ = chromedp.Call(s.ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: rp.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
}

// Frames yields base64-encoded JPEG frames, latest only.
func (s *RemoteSession) Frames() <-chan []byte { return s.frames }

// Done is closed when the session has ended: signed in, timed out or closed.
func (s *RemoteSession) Done() <-chan struct{} { return s.done }

// Result returns the cookies captured at sign-in, or the reason the session
// ended without any. Valid after Done is closed.
func (s *RemoteSession) Result() ([]Cookie, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cookies, s.err
}

// Close ends the session and deletes the browser profile.
func (s *RemoteSession) Close() { s.close() }

// watch polls for a completed sign-in: off the login pages, on Strava, with
// the session cookie set. It then keeps the Strava cookies and closes.
func (s *RemoteSession) watch() {
	defer s.close()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			s.finish(nil, errors.New("strava: the sign-in browser timed out or was closed"))
			return
		case <-t.C:
		}
		cookies, ok := s.signedIn()
		if ok {
			s.finish(cookies, nil)
			return
		}
	}
}

func (s *RemoteSession) finish(c []Cookie, err error) {
	s.mu.Lock()
	s.cookies, s.err = c, err
	s.mu.Unlock()
}

func (s *RemoteSession) signedIn() ([]Cookie, bool) {
	loc, err := chromedp.Run(s.ctx, chromedp.Location())
	if err != nil {
		return nil, false
	}
	u, err := url.Parse(loc)
	base, berr := url.Parse(s.w.cfg.BaseURL)
	if err != nil || berr != nil || !sameSite(u.Hostname(), base.Hostname()) || isLoginURL(loc) {
		return nil, false
	}
	var out []Cookie
	got, err := chromedp.Call(s.ctx, network.GetCookies, network.GetCookiesParams{URLs: []string{s.w.cfg.BaseURL}})
	if err == nil {
		for _, c := range got.Cookies {
			ck := Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly}
			if c.Expires > 0 {
				ck.Expires = time.Unix(int64(c.Expires), 0).UTC()
			}
			out = append(out, ck)
		}
	}
	if err != nil || !HasSession(out) {
		return nil, false
	}
	return out, true
}

// sameSite reports whether host is the base host (with or without www) or one
// of its subdomains.
func sameSite(host, base string) bool {
	base = strings.TrimPrefix(base, "www.")
	return host == base || host == "www."+base || strings.HasSuffix(host, "."+base)
}

// Dispatch forwards one user input event to the page.
func (s *RemoteSession) Dispatch(ev RemoteInput) error {
	select {
	case <-s.done:
		return errors.New("strava: remote browser closed")
	default:
	}
	var err error
	switch ev.Type {
	case "move":
		_, err = chromedp.Call(s.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: input.DispatchMouseEventTypeMouseMoved, X: ev.X, Y: ev.Y, Modifiers: ev.Modifiers})
	case "down", "up":
		t := input.DispatchMouseEventTypeMousePressed
		if ev.Type == "up" {
			t = input.DispatchMouseEventTypeMouseReleased
		}
		_, err = chromedp.Call(s.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: t, X: ev.X, Y: ev.Y, Button: mouseButton(ev.Button), ClickCount: 1, Modifiers: ev.Modifiers})
	case "wheel":
		_, err = chromedp.Call(s.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: input.DispatchMouseEventTypeMouseWheel, X: ev.X, Y: ev.Y, DeltaX: ev.DeltaX, DeltaY: ev.DeltaY})
	case "keydown", "keyup":
		_, err = chromedp.Call(s.ctx, input.DispatchKeyEvent, keyEvent(ev))
	case "text":
		_, err = chromedp.Call(s.ctx, input.InsertText, input.InsertTextParams{Text: ev.Text})
	default:
		return fmt.Errorf("strava: unknown input type %q", ev.Type)
	}
	return err
}

// CDP modifier bits, as in RemoteInput.Modifiers.
const (
	modAlt int64 = 1 << iota
	modCtrl
	modMeta
)

// keyCodes are the Windows virtual key codes of the keys that do something
// without typing a character. Chrome ignores them when the code is missing.
var keyCodes = map[string]int64{
	"Backspace": 8, "Tab": 9, "Enter": 13, "Escape": 27, "PageUp": 33, "PageDown": 34, "End": 35, "Home": 36,
	"ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Delete": 46,
}

// keyEvent translates a key press from the sign-in page.
func keyEvent(ev RemoteInput) input.DispatchKeyEventParams {
	p := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyDown, Key: ev.Key, Code: ev.Code, Modifiers: ev.Modifiers}
	printable := len([]rune(ev.Key)) == 1
	p.WindowsVirtualKeyCode = keyCodes[ev.Key]
	// Letters and digits need a code too, for shortcuts such as Ctrl+A.
	if printable {
		if c := strings.ToUpper(ev.Key)[0]; c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			p.WindowsVirtualKeyCode = int64(c)
		}
	}
	// Ctrl+Alt is how Windows reports AltGr, which types @ and friends. Chrome
	// inserts nothing while the two are set, so they are dropped.
	if printable && ev.Modifiers&(modCtrl|modAlt) == modCtrl|modAlt {
		p.Modifiers &^= modCtrl | modAlt
	}
	// Ctrl or Meta make a shortcut, which types nothing.
	shortcut := p.Modifiers&(modCtrl|modMeta) != 0
	switch {
	case ev.Type == "keyup":
		p.Type = input.DispatchKeyEventTypeKeyUp
	case printable && !shortcut:
		p.Text = ev.Key // a printable key also needs its text, or nothing is typed
	case ev.Key == "Enter":
		p.Text = "\r" // without it a form is not submitted
	default:
		p.Type = input.DispatchKeyEventTypeRawKeyDown
	}
	return p
}

func mouseButton(b string) input.MouseButton {
	switch b {
	case "right":
		return input.MouseButtonRight
	case "middle":
		return input.MouseButtonMiddle
	}
	return input.MouseButtonLeft
}

// stealthJS runs before any page script. It hides the automation markers a
// login page such as Google's looks at, and removes WebAuthn: passkey prompts
// open a native dialog on the server's Chrome, which the user can neither see
// nor answer, and with the API gone Google offers password sign-in instead.
const stealthJS = `
Object.defineProperty(navigator, 'webdriver', {get: () => undefined});
Object.defineProperty(navigator, 'languages', {get: () => ['en-US', 'en']});
if (!window.chrome) { window.chrome = {runtime: {}, app: {}}; }
try { delete window.PublicKeyCredential; } catch (e) {}
try { Object.defineProperty(window, 'PublicKeyCredential', {value: undefined, configurable: true}); } catch (e) {}
try { if (navigator.credentials) { navigator.credentials.get = () => Promise.reject(new DOMException('', 'NotAllowedError')); } } catch (e) {}
`

// maskAutomation presents the browser as the ordinary desktop Chrome it is:
// no "Headless" in the user agent or client hints, matching the real version.
func (s *RemoteSession) maskAutomation() chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		if _, err := cdp.Call(ctx, t, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: stealthJS}); err != nil {
			return err
		}
		ver, err := chromedp.CallBrowser(ctx, browser.GetVersion, cdp.Empty{})
		if err != nil {
			return nil // keep the configured user agent
		}
		product, ua := ver.Product, strings.ReplaceAll(ver.UserAgent, "HeadlessChrome", "Chrome")
		full := strings.TrimPrefix(strings.TrimPrefix(product, "HeadlessChrome/"), "Chrome/")
		major, _, _ := strings.Cut(full, ".")
		_, err = cdp.Call(ctx, t, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{
			UserAgent:      ua,
			AcceptLanguage: "en-US,en",
			Platform:       "Linux x86_64",
			UserAgentMetadata: &emulation.UserAgentMetadata{
				Brands: []*emulation.UserAgentBrandVersion{
					{Brand: "Not.A/Brand", Version: "24"},
					{Brand: "Chromium", Version: major},
					{Brand: "Google Chrome", Version: major},
				},
				FullVersionList: []*emulation.UserAgentBrandVersion{{Brand: "Chromium", Version: full}, {Brand: "Google Chrome", Version: full}}, Platform: "Linux", PlatformVersion: "6.0.0",
				Architecture: "x86", Model: "", Mobile: false,
			},
		})
		return err
	})
}
