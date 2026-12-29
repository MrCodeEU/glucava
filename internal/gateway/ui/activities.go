package ui

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"

	"github.com/MrCodeEU/glucava/internal/gateway"
)

const perPage = 30

func km(m float64) string {
	if m <= 0 {
		return "-"
	}
	return strconv.FormatFloat(m/1000, 'f', 2, 64) + " km"
}

func meters(m float64) string { return strconv.Itoa(int(m+0.5)) + " m" }

// clock renders a duration as h:mm:ss, or m:ss under an hour.
func clock(d time.Duration) string {
	s := int(d / time.Second)
	two := func(n int) string {
		if n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	if s < 3600 {
		return strconv.Itoa(s/60) + ":" + two(s%60)
	}
	return strconv.Itoa(s/3600) + ":" + two(s/60%60) + ":" + two(s%60)
}

func (s *server) activities(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sport := r.URL.Query().Get("sport")
	// The upper bound keeps the offset from overflowing.
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = min(max(page, 1), 1_000_000)
	list, total, err := s.Store.Summaries(ctx, sport, perPage, (page-1)*perPage)
	if err != nil {
		fail(w, err)
		return
	}
	sports, err := s.Store.Sports(ctx)
	if err != nil {
		fail(w, err)
		return
	}

	options := []g.Node{Option(Value(""), g.Text("All sports"))}
	for _, v := range sports {
		options = append(options, Option(Value(v), g.Text(v), g.If(v == sport, Selected())))
	}
	rows := make([]g.Node, len(list))
	for i, a := range list {
		state := badge("", "List only")
		if a.Detail != nil {
			state = badge("ok", "Read")
		}
		id := strconv.FormatInt(a.ID, 10)
		rows[i] = Tr(Td(g.Text(a.Local.Format("2006-01-02 15:04"))), Td(A(Href("/activities/"+id), g.Text(a.Name))), Td(g.Text(a.Sport)),
			Td(g.Text(km(a.Distance))), Td(g.Text(clock(a.Moving))), Td(g.Text(meters(a.Elevation))), Td(state))
	}
	link := func(p int, label string) g.Node {
		q := url.Values{"page": {strconv.Itoa(p)}}
		if sport != "" {
			q.Set("sport", sport)
		}
		return A(append(comp("button"), Href("/activities?"+q.Encode()), g.Text(label))...)
	}
	listing := Div(append(comp("empty"), g.Text("No activities yet. Sign in on the Strava page; the first sync fills this list."))...)
	if len(rows) > 0 {
		listing = card(table([]string{"Date", "Name", "Sport", "Distance", "Moving", "Climb", "Detail"}, rows))
	}
	pages := max((total+perPage-1)/perPage, 1)

	render(w, http.StatusOK, s.page("Activities", "/activities", flash(r),
		pageHead("Activities", strconv.Itoa(total)+" activities",
			Form(Method("get"), Action("/activities"), Class("flex items-center gap-2"),
				Select(Name("sport"), g.Attr("aria-label", "Sport"), g.Group(options)),
				button("", "Filter", Type("submit")))),
		listing,
		g.If(pages > 1, Div(Class("flex items-center justify-between gap-2"),
			g.If(page > 1, link(page-1, "Newer")), Span(Class("muted"), g.Text("Page "+strconv.Itoa(page)+" of "+strconv.Itoa(pages))),
			g.If(page < pages, link(page+1, "Older")))),
	))
}

func (s *server) summary(w http.ResponseWriter, r *http.Request) (gateway.Summary, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return gateway.Summary{}, false
	}
	a, ok, err := s.Store.Summary(r.Context(), id)
	if err != nil {
		fail(w, err)
		return a, false
	}
	if !ok {
		http.NotFound(w, r)
	}
	return a, ok
}

func (s *server) activity(w http.ResponseWriter, r *http.Request) {
	a, ok := s.summary(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	streams, err := s.Store.Streams(ctx, a.ID)
	if err != nil {
		fail(w, err)
		return
	}
	id := strconv.FormatInt(a.ID, 10)

	tiles := []g.Node{
		tile("Distance", km(a.Distance), ""),
		tile("Moving time", clock(a.Moving), "elapsed "+clock(a.Elapsed)),
		tile("Climb", meters(a.Elevation), ""),
	}
	var description g.Node
	if d := a.Detail; d != nil {
		number := func(label string, v *float64, unit string) {
			if v != nil {
				tiles = append(tiles, tile(label, strconv.Itoa(int(*v+0.5))+" "+unit, ""))
			}
		}
		number("Average heart rate", d.Derived.AverageHeartrate, "bpm")
		number("Maximum heart rate", d.Derived.MaxHeartrate, "bpm")
		number("Average power", d.Derived.AverageWatts, "W")
	}
	if a.Description != "" {
		description = card(H2(g.Text("Description")), P(Class("whitespace-pre-wrap"), g.Text(a.Description)))
	}

	var data []g.Node
	if a.Detail == nil {
		data = append(data, card(Div(append(comp("empty"), g.Text("Only the list entry has been read. The sync gets to it in time, or fetch it now."))...)))
	} else {
		if route := routePoints(streams); len(route) > 1 {
			tiles := s.tiles(ctx)
			if tiles {
				// The tile server requires a referrer; it learns the origin only.
				w.Header().Set("Content-Security-Policy", strings.Replace(csp, "img-src 'self' data:", "img-src 'self' data: "+tileHost, 1))
				w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
			}
			data = append(data, card(H2(g.Text("Route")), routeMap(route, tiles)))
		}
		data = append(data, charts(streams)...)
	}

	render(w, http.StatusOK, s.page(a.Name, "/activities", flash(r),
		pageHead(a.Name, a.Sport+" · "+a.Local.Format("2006-01-02 15:04"),
			post("/activities/"+id+"/fetch", "", "Fetch from Strava"),
			A(append(comp("button"), Href("https://www.strava.com/activities/"+id), Rel("noopener noreferrer"), g.Text("Open on Strava"))...)),
		grid(tiles...), description, g.Group(data),
	))
}

func (s *server) activityFetch(w http.ResponseWriter, r *http.Request) {
	a, ok := s.summary(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	path := "/activities/" + strconv.FormatInt(a.ID, 10)
	if err := s.Syncer.Activity(ctx, a.ID); err != nil {
		slog.Warn("fetch activity", "id", a.ID, "err", err)
		redirect(w, r, path, "fetchfail")
		return
	}
	redirect(w, r, path, "fetched")
}
