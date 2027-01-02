package ui

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"

	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/look"
	"github.com/MrCodeEU/glucava/internal/strava"
)

func stamp(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Format("2006-01-02 15:04")
}

// roughly renders a duration in the largest sensible unit.
func roughly(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return "about " + strconv.Itoa(int((d+12*time.Hour)/(24*time.Hour))) + " days"
	case d >= 2*time.Hour:
		return "about " + strconv.Itoa(int((d+30*time.Minute)/time.Hour)) + " hours"
	}
	return "about " + strconv.Itoa(int(d/time.Minute)) + " minutes"
}

// sessionState returns the stored cookies and whether they hold a session.
func (s *server) sessionState(ctx context.Context) (cookies []strava.Cookie, ok bool) {
	cookies, err := s.Cookies(ctx)
	if err != nil {
		slog.Error("ui: read cookies", "err", err)
	}
	return cookies, strava.HasSession(cookies)
}

func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	counts, err := s.Store.Counts(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	st := s.Syncer.Status()
	_, stored := s.sessionState(ctx)

	session, sub := "Not signed in", "Sign in on the Strava page"
	var problem g.Node
	switch {
	case errors.Is(st.Err, strava.ErrSessionExpired):
		session, sub = "Expired", "Sign in again"
		problem = notice("error", g.Text("The Strava session has expired or is missing. "), A(Href("/strava"), g.Text("Sign in")))
	case errors.Is(st.Err, strava.ErrRateLimited):
		session, sub = "Stored", "Strava is limiting requests"
		problem = notice("error", g.Text("Strava is limiting requests. Reading pauses until "+st.Next.Format("15:04")+"; nothing is lost."))
	case st.Err != nil:
		session, sub = "Stored", "The last sync failed"
		problem = notice("error", g.Text("The last sync failed: "+st.Err.Error()))
	case stored:
		session, sub = "Signed in", "Cookies are stored"
		if st.Last.IsZero() {
			sub = "Not checked yet"
		}
	}
	syncValue, syncSub := "Never", "Next "+stamp(st.Next)
	if !st.Last.IsZero() {
		syncValue, syncSub = st.Last.Format("15:04"), st.Last.Format("2006-01-02")+", next at "+st.Next.Format("15:04")
	}
	if st.Running {
		syncValue, syncSub = "Running", st.Step+", started "+st.Since.Format("15:04")
	}
	progress := 0
	if counts.Activities > 0 {
		progress = counts.Detailed * 100 / counts.Activities
	}
	_, per := s.Store.SyncSettings(ctx, s.Every, s.Details)
	left := counts.Activities - counts.Detailed - counts.Failed
	eta := "All activities are read."
	if left > 0 && per > 0 {
		every, _ := s.Store.SyncSettings(ctx, s.Every, s.Details)
		eta = strconv.Itoa(left) + " still to read, " + roughly(every*time.Duration((left+per-1)/per)) + " at the current rate."
	}

	link := look.Part{Name: "Strava", Word: "signed in", State: look.Working}
	switch {
	case session == "Expired":
		link.Word, link.State = "sign in again", look.Down
	case errors.Is(st.Err, strava.ErrRateLimited):
		link.Word, link.State = "limiting requests", look.Waiting
	case session != "Signed in" && session != "Stored":
		link.Word, link.State = "not signed in", look.Down
	}
	states, err := s.Store.Marks(ctx)
	if err != nil {
		fail(w, err)
		return
	}

	render(w, http.StatusOK, s.page("Latest", "/", flash(r),
		pageHead("Latest", "What the gateway has read from your Strava account.", post("/sync", "primary", "Sync now")),
		s.chain(ctx, link, st.Err != nil && link.State == look.Working, st.Running),
		problem,
		s.latestActivity(ctx),
		grid(
			tile("Strava session", session, sub),
			tile("Last sync", syncValue, syncSub),
			tile("Activities", strconv.Itoa(counts.Activities), "in the list"),
			tile("Read in detail", strconv.Itoa(progress)+"%", strconv.Itoa(counts.Detailed)+" with streams"),
		),
		card(H2(g.Text("Backfill")),
			marks(states),
			P(Class("muted"), g.Text(eta+" Change the rate under Settings.")),
			g.If(counts.Failed > 0, g.Group([]g.Node{
				notice("warning", g.Text(strconv.Itoa(counts.Failed)+" activities could not be read after several tries.")),
				post("/sync/retry", "", "Try them again"),
			})),
		),
		s.recentLines(ctx),
	))
}

func (s *server) syncNow(w http.ResponseWriter, r *http.Request) {
	s.Kick()
	redirect(w, r, "/", "syncing")
}

func (s *server) syncRetry(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RetryFailed(r.Context()); err != nil {
		fail(w, err)
		return
	}
	s.Kick()
	redirect(w, r, "/", "retry")
}

func (s *server) stravaPage(w http.ResponseWriter, r *http.Request) {
	cookies, ok := s.sessionState(r.Context())
	s.mu.Lock()
	checked, checkOK := s.checked, s.checkOK
	s.mu.Unlock()

	state := badge("", "Not signed in")
	switch {
	case !checked.IsZero() && checkOK:
		state = badge("ok", "Accepted at "+stamp(checked))
	case !checked.IsZero():
		state = badge("error", "Rejected at "+stamp(checked))
	case ok:
		state = badge("", "Stored, not tested")
	}
	sort.Slice(cookies, func(i, j int) bool { return cookies[i].Name < cookies[j].Name })
	rows := make([]g.Node, len(cookies))
	for i, c := range cookies {
		exp := "with the browser session"
		if !c.Expires.IsZero() {
			exp = stamp(c.Expires)
		}
		rows[i] = Tr(Td(Code(g.Text(c.Name))), Td(g.Text(exp)))
	}

	render(w, http.StatusOK, s.page("Strava", "/strava", flash(r),
		pageHead("Strava connection", "The gateway reads and writes through your own browser session. It does not use the Strava API.",
			post("/strava/test", "", "Test session")),
		card(H2(g.Text("Session")), P(state),
			g.If(len(rows) > 0, g.El("details", g.El("summary", g.Text("Stored cookies (names only)")), table([]string{"Cookie", "Expires"}, rows)))),
		card(H2(g.Text("Sign in")),
			P(g.Text("Opens a browser on the server and shows it here. Sign in to Strava as usual. Your password is not stored; only the session cookies are kept, encrypted. Passkeys do not work here.")),
			Div(append(comp("actions"),
				button("primary", "Open sign-in browser", Type("button"), ID("remote-open")),
				button("", "Close", Type("button"), ID("remote-close"), g.Attr("hidden", "")))...),
			P(ID("remote-status"), Class("muted"), g.Attr("aria-live", "polite")),
			Canvas(ID("remote-canvas"), Class("w-full rounded-md border"), g.Attr("hidden", ""), g.Attr("tabindex", "0"),
				g.Attr("width", "1280"), g.Attr("height", "800")),
			Script(Src("/static/signin.js?v="+s.Build), Defer())),
		card(H2(g.Text("Or import cookies")),
			P(Class("muted"), g.Text("Export the strava.com cookies from your own browser: a JSON export, a cookies.txt file or a Cookie header.")),
			Form(Method("post"), Action("/strava/cookies"),
				field("cookies", "Cookies", "Anyone who has these is signed in as you.",
					Textarea(ID("cookies"), Name("cookies"), g.Attr("rows", "4"), Required(), g.Attr("spellcheck", "false"), AutoComplete("off"))),
				button("", "Import", Type("submit")))),
		card(H2(g.Text("Good to know")),
			P(Class("muted"), g.Text("Automating Strava's website may breach their terms; use it at your own risk. When Strava ends the session, sign in again here."))),
	))
}

func (s *server) stravaTest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	err := s.CheckSession(ctx)
	if err != nil {
		slog.Warn("session test failed", "err", err)
	}
	s.mu.Lock()
	s.checked, s.checkOK = time.Now(), err == nil
	s.mu.Unlock()
	if err != nil {
		redirect(w, r, "/strava", "testfail")
		return
	}
	redirect(w, r, "/strava", "testok")
}

func (s *server) stravaCookies(w http.ResponseWriter, r *http.Request) {
	list, err := strava.ParseCookies(r.PostFormValue("cookies"))
	if err != nil || !strava.HasSession(list) {
		redirect(w, r, "/strava", "badcookies")
		return
	}
	if err := s.SaveCookies(r.Context(), list); err != nil {
		fail(w, err)
		return
	}
	s.forgetCheck()
	s.Kick()
	redirect(w, r, "/strava", "cookies")
}

func (s *server) forgetCheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checked = time.Time{}
}

func (s *server) tokensView(w http.ResponseWriter, r *http.Request, n, created string) {
	list, err := s.Store.Tokens(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	rows := make([]g.Node, len(list))
	for i, t := range list {
		access := badge("", "Read")
		if t.Write {
			access = badge("error", "Read and write")
		}
		rows[i] = Tr(Td(g.Text(t.Name)), Td(access), Td(g.Text(stamp(t.Created))), Td(g.Text(stamp(t.Used))),
			Td(post("/tokens/"+strconv.FormatInt(t.ID, 10)+"/revoke", "danger", "Revoke")))
	}
	listing := Div(append(comp("empty"), g.Text("No tokens yet. Create one below to use the API."))...)
	if len(rows) > 0 {
		listing = table([]string{"Name", "Access", "Created", "Last used", ""}, rows)
	}
	render(w, http.StatusOK, s.page("Tokens", "/tokens", n,
		pageHead("API tokens", "Each client gets its own token, so you can revoke one without touching the others."),
		g.If(created != "", Div(append(comp("secretbox"),
			P(Strong(g.Text("Copy this token now. It is not shown again."))), Pre(g.Text(created)))...)),
		g.If(s.SharedToken, notice("warning", g.Text("A write token is also set through GATEWAY_WRITE_TOKEN. It is not listed and is revoked by changing that variable."))),
		card(H2(g.Text("Tokens")), listing),
		card(H2(g.Text("New token")),
			Form(Method("post"), Action("/tokens"),
				field("name", "Name", "For example: Home Assistant.", Input(ID("name"), Name("name"), Required(), g.Attr("maxlength", "40"), AutoComplete("off"))),
				Label(Class("mb-3.5 flex items-center gap-2 font-semibold"), Input(Type("checkbox"), Name("write"), Value("1")),
					g.Text("Allow changing activities (description and photo). Leave off if the client only reads.")),
				button("primary", "Create token", Type("submit")))),
	))
}

func (s *server) tokensPage(w http.ResponseWriter, r *http.Request) { s.tokensView(w, r, flash(r), "") }

// tokenCreate answers with the page itself, so the token never is in a URL.
func (s *server) tokenCreate(w http.ResponseWriter, r *http.Request) {
	t, err := s.Store.CreateToken(r.Context(), r.PostFormValue("name"), r.PostFormValue("write") == "1")
	if errors.Is(err, gateway.ErrTokenName) {
		redirect(w, r, "/tokens", "tokenname")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	s.tokensView(w, r, "", t)
}

func (s *server) tokenRevoke(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.RevokeToken(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	redirect(w, r, "/tokens", "revoked")
}

type endpoint struct{ method, path, access, note string }

var endpoints = []endpoint{
	{"GET", "/api/v3/athlete", "read", "Id, name and avatar."},
	{"GET", "/api/v3/athlete/activities", "read", "before, after, page, per_page (up to 200)."},
	{"GET", "/api/v3/activities/{id}", "read", "Detail, with values computed from the streams."},
	{"GET", "/api/v3/activities/{id}/streams", "read", "keys, key_by_type."},
	{"GET", "/api/v3/athletes/{id}/stats", "read", "Computed from the synced activities."},
	{"GET", "/api/v3/activities/{id}/description", "write", "Live from Strava. Not in Strava's API."},
	{"PUT", "/api/v3/activities/{id}", "write", "JSON with description and expected_description; 409 if it changed."},
	{"POST", "/api/v3/activities/{id}/photos", "write", "A PNG as the body. Not in Strava's API."},
	{"GET", "/api/v3/activities/{id}/check", "write", "Dry run on the edit page. Not in Strava's API."},
	{"POST", "/api/v3/activities/{id}/refresh", "write", "Read page and streams now. Not in Strava's API."},
	{"POST", "/api/v3/sync", "write", "Look for new activities now. Not in Strava's API."},
	{"GET", "/api/v3/session", "write", "503 when the session expired. Not in Strava's API."},
	{"GET", "/api/v3/status", "read", "How the last sync went: ok, signin, limited or failed. Not in Strava's API."},
	{"GET", "/health", "none", "Liveness."},
}

func (s *server) apiPage(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if s.Proxies.Secure(r) {
		scheme = "https"
	}
	// The host is what this browser used, which is what a client would use too.
	base := scheme + "://" + r.Host
	rows := make([]g.Node, len(endpoints))
	for i, e := range endpoints {
		rows[i] = Tr(Td(Code(g.Text(e.method))), Td(Code(g.Text(e.path))), Td(g.Text(e.access)), Td(g.Text(e.note)))
	}
	example := func(path string) g.Node {
		return Pre(g.Text(strings.Join([]string{`curl -H "Authorization: Bearer $TOKEN"`, `"` + base + path + `"`}, " ")))
	}
	render(w, http.StatusOK, s.page("API", "/api", flash(r),
		pageHead("API", "Shaped like Strava's v3, for your own data only."),
		card(H2(g.Text("Try it")), P(g.Text("Create a token on the "), A(Href("/tokens"), g.Text("Tokens page")), g.Text(", then:")),
			example("/api/v3/athlete/activities?per_page=5"), example("/api/v3/activities/ID/streams?keys=heartrate,time&key_by_type=true")),
		card(H2(g.Text("Endpoints")), table([]string{"Method", "Path", "Token", "Note"}, rows)),
		card(H2(g.Text("Differences from Strava")),
			Ul(Class("list-disc pl-5"),
				Li(g.Text("A bearer token instead of OAuth, so libraries that insist on OAuth do not work unchanged.")),
				Li(g.Text("Fields Strava's website does not show are left out. Averages and maxima are computed from the streams and may differ slightly.")),
				Li(g.Text("No laps, segments, zones, gear details, or comment and kudos lists. No webhooks, uploads or rate-limit headers.")),
				Li(g.Text("Data is as fresh as the last sync.")))),
	))
}

func (s *server) settingsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	every, per := s.Store.SyncSettings(ctx, s.Every, s.Details)
	password := P(Class("muted"), g.Text("The password is set through GATEWAY_ADMIN_PASSWORD."))
	if s.Password == "" {
		password = Form(Method("post"), Action("/settings/password"),
			field("current", "Current password", "", passwordInput("current", "current-password")),
			field("password", "New password", "At least 12 characters.", passwordInput("password", "new-password")),
			button("", "Change password", Type("submit")))
	}
	render(w, http.StatusOK, s.page("Settings", "/settings", flash(r),
		pageHead("Settings", ""),
		card(H2(g.Text("Sync")),
			P(Class("muted"), g.Text("Every page read is a visit to Strava with your account. A slow, steady rate is the safe choice.")),
			Form(Method("post"), Action("/settings/sync"),
				field("minutes", "Minutes between syncs", "5 to 1440. Takes effect after the next run.",
					Input(ID("minutes"), Name("minutes"), Type("number"), g.Attr("min", "5"), g.Attr("max", "1440"), Value(strconv.Itoa(int(every/time.Minute))), Required())),
				field("details", "Activities read in detail per sync", "0 to 100.",
					Input(ID("details"), Name("details"), Type("number"), g.Attr("min", "0"), g.Attr("max", "100"), Value(strconv.Itoa(per)), Required())),
				button("primary", "Save", Type("submit")))),
		card(H2(g.Text("Map background")),
			P(Class("muted"), g.Text("Routes are drawn without a map by default. With the background on, your browser loads map tiles from OpenStreetMap, whose servers then see roughly where you train and the address of this gateway.")),
			Form(Method("post"), Action("/settings/map"),
				Label(Class("mb-3.5 flex items-center gap-2 font-semibold"), Input(Type("checkbox"), Name("tiles"), Value("1"), g.If(s.tiles(ctx), Checked())),
					g.Text("Show OpenStreetMap background")),
				button("", "Save", Type("submit")))),
		card(H2(g.Text("Password")), password),
	))
}

func (s *server) settingsSync(w http.ResponseWriter, r *http.Request) {
	minutes, err1 := strconv.Atoi(r.PostFormValue("minutes"))
	details, err2 := strconv.Atoi(r.PostFormValue("details"))
	if err1 != nil || err2 != nil || s.Store.SetSyncSettings(r.Context(), minutes, details) != nil {
		redirect(w, r, "/settings", "range")
		return
	}
	redirect(w, r, "/settings", "saved")
}

const keyTiles = "map_tiles"

func (s *server) tiles(ctx context.Context) bool {
	v, ok, err := s.Store.Get(ctx, keyTiles)
	return err == nil && ok && v == "1"
}

func (s *server) settingsMap(w http.ResponseWriter, r *http.Request) {
	v := "0"
	if r.PostFormValue("tiles") == "1" {
		v = "1"
	}
	if err := s.Store.Set(r.Context(), keyTiles, v); err != nil {
		fail(w, err)
		return
	}
	redirect(w, r, "/settings", "saved")
}

func (s *server) settingsPassword(w http.ResponseWriter, r *http.Request) {
	if s.Password != "" {
		http.NotFound(w, r)
		return
	}
	current, password := r.PostFormValue("current"), r.PostFormValue("password") // before the lock, see setup
	ok, blocked, err := s.attempt(s.Proxies.IP(r), func() (bool, error) {
		return s.passwordMatches(r.Context(), current)
	})
	switch {
	case err != nil:
		fail(w, err)
	case blocked:
		redirect(w, r, "/settings", "blocked")
	case !ok:
		redirect(w, r, "/settings", "badpassword")
	case len(password) < MinPassword || len(password) > MaxPassword:
		redirect(w, r, "/settings", "short")
	default:
		if err := s.setPassword(r.Context(), password); err != nil {
			fail(w, err)
			return
		}
		if err := s.Store.EndSessions(r.Context(), ""); err != nil {
			fail(w, err)
			return
		}
		v, err := s.Store.NewSession(r.Context(), sessionTTL)
		if err != nil {
			fail(w, err)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", MaxAge: int(sessionTTL / time.Second),
			HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.Proxies.Secure(r)})
		redirect(w, r, "/settings", "changed")
	}
}
