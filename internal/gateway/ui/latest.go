package ui

import (
	"context"
	"log/slog"
	"math"
	"strconv"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"

	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/look"
)

const (
	sceneHeight = 260
	latestLines = 5
	scenePoints = 200
)

// latestActivity draws the newest activity whose streams have been read:
// heart rate over the elevation. Nil when there is none.
func (s *server) latestActivity(ctx context.Context) g.Node {
	list, _, err := s.Store.Summaries(ctx, "", perPage, 0)
	if err != nil {
		slog.Error("latest activity", "err", err)
		return nil
	}
	var a gateway.Summary
	found := false
	for _, x := range list {
		if x.Detail != nil {
			a, found = x, true
			break
		}
	}
	if !found {
		return nil
	}
	streams, err := s.Store.Streams(ctx, a.ID)
	if err != nil {
		slog.Error("latest activity streams", "err", err)
	}
	heart := thin(values(streams["heartrate"], 1), scenePoints)
	var ele []float64
	for _, v := range thin(values(streams["altitude"], 1), scenePoints) {
		if !math.IsNaN(v) {
			ele = append(ele, v)
		}
	}
	var pts []look.Point
	for i, v := range heart {
		if !math.IsNaN(v) && v > 0 {
			pts = append(pts, look.Point{At: float64(i) / float64(max(len(heart)-1, 1)), V: v})
		}
	}
	lo, hi, _ := bounds(heart)
	label := a.Name
	if len(pts) > 0 {
		label += ": heart rate from " + round(lo) + " to " + round(hi) + " bpm over the elevation"
	}
	sc := look.Scene{ID: "latest", Hour: a.Local.Hour(), Height: sceneHeight, Series: pts, Elevation: ele,
		Min: lo - 10, Max: hi + 10, Label: label}

	number := func(v, unit string) g.Node {
		return Div(Div(Class("font-display text-5xl sm:text-6xl font-extrabold leading-none"), g.Text(v)),
			Div(Class("text-xs text-ink-2"), g.Text(unit)))
	}
	numbers := []g.Node{}
	if a.Distance > 0 {
		numbers = append(numbers, number(strconv.FormatFloat(a.Distance/1000, 'f', 1, 64), "kilometres"))
	}
	numbers = append(numbers, number(clock(a.Moving), "moving"))
	if hr := a.Detail.Derived.AverageHeartrate; hr != nil {
		numbers = append(numbers, number(strconv.Itoa(int(*hr+0.5)), "average bpm"))
	}
	var note g.Node
	if len(pts) > 0 {
		note = look.Note(0, 8, "heart rate "+round(math.Round(lo))+" to "+round(math.Round(hi))+" bpm", look.Paper)
	}
	return Div(Class("mb-5"),
		H2(A(Href("/activities/"+strconv.FormatInt(a.ID, 10)), Class("text-ink"), g.Text(a.Name))),
		P(Class("muted"), g.Text(a.Sport+" · "+a.Local.Format("2006-01-02 15:04"))),
		Div(Class("scene"), sc.SVG(), note),
		Div(Class("mt-3 flex flex-wrap gap-x-8 gap-y-3"), g.Group(numbers)))
}

// recentLines is the end of the log.
func (s *server) recentLines(ctx context.Context) g.Node {
	lines, err := s.Store.Logs(ctx, slog.LevelInfo, latestLines)
	if err != nil {
		slog.Error("latest log lines", "err", err)
	}
	if len(lines) == 0 {
		return nil
	}
	items := make([]g.Node, len(lines))
	for i, e := range lines {
		text, class := e.Message, "py-1"
		switch {
		case e.Level >= slog.LevelError:
			text, class = "Error: "+text, "py-1 text-bad"
		case e.Level >= slog.LevelWarn:
			text, class = "Warning: "+text, "py-1 text-warn"
		}
		items[i] = Li(Class(class), Span(Class("mr-3 text-ink-2"), g.Text(e.Time.Format("15:04"))), g.Text(text))
	}
	return card(H2(g.Text("Just now")), Ul(Class("m-0 list-none p-0 text-sm"), g.Group(items)),
		P(Class("mt-2 mb-0"), A(Href("/log"), g.Text("The whole log"))))
}

// marks draws one mark per activity, newest first.
func marks(states []gateway.Mark) g.Node {
	out := make([]g.Node, len(states))
	for i, m := range states {
		state := "waiting"
		switch m {
		case gateway.MarkRead:
			state = "read"
		case gateway.MarkFailed:
			state = "failed"
		}
		out[i] = I(g.Attr("data-state", state))
	}
	return Div(Class("marks"), g.Attr("aria-hidden", "true"), g.Group(out))
}

// chain says how the way from Strava to the clients is doing.
func (s *server) chain(ctx context.Context, session look.Part, syncErr, running bool) g.Node {
	gw := look.Part{Name: "Gateway", Word: "working", State: look.Working}
	switch {
	case syncErr:
		gw.Word, gw.State = "last sync failed", look.Waiting
	case running:
		gw.Word = "reading"
	}
	tokens, err := s.Store.Tokens(ctx)
	if err != nil {
		slog.Error("list tokens", "err", err)
	}
	n := len(tokens)
	if s.SharedToken {
		n++
	}
	clients := look.Part{Name: "Clients", Word: strconv.Itoa(n) + " with a token", State: look.Working}
	if n == 0 {
		clients.Word, clients.State = "none yet", look.Waiting
	}
	return look.Chain("Connections", session, gw, clients)
}
