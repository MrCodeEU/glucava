package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MrCodeEU/glucava/internal/clientip"
	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/strava"
)

const password = "correct horse battery"

type site struct {
	t     *testing.T
	url   string
	store *gateway.Store
	c     *http.Client
}

func newSite(t *testing.T, change func(*Config)) *site {
	t.Helper()
	store, err := gateway.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	proxies, err := clientip.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	c := Config{Store: store, Syncer: &gateway.Syncer{Store: store}, Kick: func() {}, Proxies: proxies, Build: "test",
		Every: 30 * time.Minute, Details: 10, SetupCode: "the-code",
		Cookies:      func(context.Context) ([]strava.Cookie, error) { return nil, nil },
		SaveCookies:  func(context.Context, []strava.Cookie) error { return nil },
		CheckSession: func(context.Context) error { return nil },
	}
	if change != nil {
		change(&c)
	}
	handler, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &site{t: t, url: srv.URL, store: store, c: &http.Client{Jar: jar}}
}

func (s *site) do(method, path string, form url.Values, header ...string) (int, string, string) {
	s.t.Helper()
	req, err := http.NewRequest(method, s.url+path, strings.NewReader(form.Encode()))
	if err != nil {
		s.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := s.c.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return res.StatusCode, res.Request.URL.RequestURI(), string(body)
}

func (s *site) setup() {
	s.t.Helper()
	if _, at, _ := s.do("POST", "/setup", url.Values{"code": {"the-code"}, "password": {password}}); at != "/" {
		s.t.Fatalf("setup ended at %s", at)
	}
}

func TestFirstRun(t *testing.T) {
	done := false
	s := newSite(t, func(c *Config) { c.SetupDone = func() { done = true } })
	for _, path := range []string{"/", "/tokens", "/strava", "/activities", "/settings", "/api", "/log", "/login"} {
		if _, at, _ := s.do("GET", path, nil); at != "/setup" {
			t.Errorf("GET %s before setup ended at %s", path, at)
		}
	}
	if _, at, _ := s.do("POST", "/setup", url.Values{"code": {"guess"}, "password": {password}}); at != "/setup?n=badcode" {
		t.Errorf("wrong code: %s", at)
	}
	if _, at, _ := s.do("POST", "/setup", url.Values{"code": {"the-code"}, "password": {"short"}}); at != "/setup?n=short" {
		t.Errorf("short password: %s", at)
	}
	s.setup()
	if !done {
		t.Error("SetupDone was not called")
	}
	// The code cannot be used to take over afterwards.
	s.do("POST", "/logout", url.Values{})
	if _, at, _ := s.do("POST", "/setup", url.Values{"code": {"the-code"}, "password": {"another password"}}); at != "/login" {
		t.Errorf("second setup: %s", at)
	}
	if _, at, _ := s.do("POST", "/login", url.Values{"password": {password}}); at != "/" {
		t.Errorf("login: %s", at)
	}
}

func TestSessionsOriginAndGuessing(t *testing.T) {
	s := newSite(t, func(c *Config) { c.Password = password })
	if _, at, _ := s.do("GET", "/", nil); at != "/login" {
		t.Fatalf("signed out: %s", at)
	}
	if code, _, _ := s.do("POST", "/login", url.Values{"password": {password}}, "Sec-Fetch-Site", "cross-site"); code != http.StatusForbidden {
		t.Errorf("cross-site login: %d", code)
	}
	s.do("POST", "/login", url.Values{"password": {password}})
	if _, at, _ := s.do("GET", "/settings", nil); at != "/settings" {
		t.Fatalf("signed in: %s", at)
	}
	s.do("POST", "/logout", url.Values{})
	if _, at, _ := s.do("GET", "/settings", nil); at != "/login" {
		t.Errorf("after logout: %s", at)
	}
	for range clientFailures {
		s.do("POST", "/login", url.Values{"password": {"wrong"}})
	}
	// Once blocked, even the right password is not looked at.
	if _, at, _ := s.do("POST", "/login", url.Values{"password": {password}}); at != "/login?n=blocked" {
		t.Errorf("after %d failures: %s", clientFailures, at)
	}
}

func TestTokens(t *testing.T) {
	s := newSite(t, nil)
	s.setup()
	_, _, body := s.do("POST", "/tokens", url.Values{"name": {"Home <Assistant>"}})
	m := regexp.MustCompile(`<pre>([^<]+)</pre>`).FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, "Home &lt;Assistant&gt;") {
		t.Fatalf("no token shown, or name not escaped: %s", body)
	}
	list, err := s.store.Tokens(context.Background())
	if err != nil || len(list) != 1 || list[0].Write {
		t.Fatalf("tokens = %+v, %v", list, err)
	}
	if _, _, again := s.do("GET", "/tokens", nil); strings.Contains(again, m[1]) {
		t.Error("the token is shown again")
	}
	if _, at, _ := s.do("POST", "/tokens", url.Values{"name": {"Home <Assistant>"}}); at != "/tokens?n=tokenname" {
		t.Errorf("duplicate name: %s", at)
	}
	s.do("POST", "/tokens/1/revoke", url.Values{})
	if list, _ := s.store.Tokens(context.Background()); len(list) != 0 {
		t.Error("token not revoked")
	}
}

func TestActivityPages(t *testing.T) {
	s := newSite(t, nil)
	s.setup()
	ctx := context.Background()
	log := json.RawMessage(`{"id":7,"name":"Ride <b>","sport_type":"Ride","start_time":"2026-12-01T10:00:00+0000","elapsed_time_raw":3600,"distance_raw":20000}`)
	if _, err := s.store.UpsertLog(ctx, 7, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), log); err != nil {
		t.Fatal(err)
	}
	_, _, body := s.do("GET", "/activities", nil)
	if !strings.Contains(body, "Ride &lt;b&gt;") || !strings.Contains(body, "20.00 km") {
		t.Fatalf("list: %s", body)
	}
	if _, _, body = s.do("GET", "/activities/7", nil); !strings.Contains(body, "Only the list entry") {
		t.Error("unread activity has no hint")
	}
	err := s.store.SaveDetail(ctx, 7, gateway.DetailData{}, map[string]json.RawMessage{
		"time": []byte(`[0,1,2]`), "heartrate": []byte(`[100,null,140]`), "latlng": []byte(`[[48.1,14.2],[48.2,14.3]]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, body = s.do("GET", "/activities/7", nil)
	for _, want := range []string{"Heart rate (bpm)", "Lowest 100, highest 140", `class="route-line"`, "Values as a table"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail page lacks %q", want)
		}
	}
	// No request leaves the browser for a map unless it is switched on.
	if strings.Contains(body, "openstreetmap") {
		t.Error("map tiles without consent")
	}
	s.do("POST", "/settings/map", url.Values{"tiles": {"1"}})
	if _, _, body = s.do("GET", "/activities/7", nil); !strings.Contains(body, tileHost+"/") {
		t.Error("no tiles after switching them on")
	}
	if code, _, _ := s.do("GET", "/activities/nope", nil); code != http.StatusNotFound {
		t.Errorf("bad id: %d", code)
	}
}

func TestSettingsAndPasswordChange(t *testing.T) {
	s := newSite(t, nil)
	s.setup()
	if _, at, _ := s.do("POST", "/settings/sync", url.Values{"minutes": {"1"}, "details": {"5"}}); at != "/settings?n=range" {
		t.Errorf("too short interval: %s", at)
	}
	s.do("POST", "/settings/sync", url.Values{"minutes": {"60"}, "details": {"5"}})
	if every, per := s.store.SyncSettings(context.Background(), time.Minute, 1); every != time.Hour || per != 5 {
		t.Errorf("settings = %v, %d", every, per)
	}
	_, at, _ := s.do("POST", "/settings/password", url.Values{"current": {password}, "password": {"a new long password"}})
	if at != "/settings?n=changed" {
		t.Fatalf("change: %s", at)
	}
	s.do("POST", "/logout", url.Values{})
	if _, at, _ := s.do("POST", "/login", url.Values{"password": {"a new long password"}}); at != "/" {
		t.Errorf("new password: %s", at)
	}
}

func TestPagesRender(t *testing.T) {
	s := newSite(t, nil)
	s.setup()
	double := regexp.MustCompile(`<[a-z]+[^>]*\sclass="[^"]*"[^>]*\sclass="`)
	for _, path := range []string{"/", "/activities", "/strava", "/tokens", "/api", "/log", "/settings"} {
		code, at, body := s.do("GET", path, nil)
		if code != http.StatusOK || at != path {
			t.Errorf("GET %s: %d at %s", path, code, at)
		}
		if m := double.FindString(body); m != "" {
			t.Errorf("%s: element with two class attributes: %s", path, m)
		}
	}
	for _, path := range []string{"/static/app.css", "/static/ui.js", "/static/signin.js", "/static/favicon.svg"} {
		if code, _, _ := s.do("GET", path, nil); code != http.StatusOK {
			t.Errorf("GET %s: %d", path, code)
		}
	}
}

func TestChangingTheConfiguredPasswordSignsOut(t *testing.T) {
	store, err := gateway.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	start := func(pw string) {
		t.Helper()
		if _, err := New(Config{Store: store, Password: pw}); err != nil {
			t.Fatal(err)
		}
	}
	long := strings.Repeat("x", MaxPassword)
	for _, step := range []struct {
		from, to string
		keep     bool
	}{
		{password, password, true}, {password, "another password", false}, {password, "", false},
		{"", password, false}, {"", "", true}, {long, long, true}, {long, long[1:] + "y", false},
	} {
		start(step.from)
		session, err := store.NewSession(ctx, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		start(step.to)
		if ok, err := store.Session(ctx, session); err != nil || ok != step.keep {
			t.Errorf("%.10q to %.10q: signed in = %v, %v; want %v", step.from, step.to, ok, err, step.keep)
		}
	}
}

// A sender that stalls in the middle of a form must not stop others signing in.
func TestSlowFormDoesNotBlockSignIn(t *testing.T) {
	s := newSite(t, func(c *Config) { c.Password = password })
	body, slow := io.Pipe()
	req, err := http.NewRequest("POST", s.url+"/login", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if res, err := http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
		}
	}()
	defer func() { _ = slow.Close(); <-done }()
	if _, err := slow.Write([]byte("password=")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	s.c.Timeout = 5 * time.Second
	if _, at, _ := s.do("POST", "/login", url.Values{"password": {password}}); at != "/" {
		t.Errorf("sign-in while another form hangs ended at %s", at)
	}
}

func TestNoStartWhenSessionsCannotBeChecked(t *testing.T) {
	store, err := gateway.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	if h, err := New(Config{Store: store, Password: password}); err == nil || h != nil {
		t.Errorf("New on a broken store = %v, %v", h, err)
	}
}
