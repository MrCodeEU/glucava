package ui

import (
	"log/slog"
	"net/http"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"
)

// logLines is how many lines the page shows.
const logLines = 500

func (s *server) logPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	level, filter := slog.LevelDebug, "all"
	switch q.Get("level") {
	case "warn":
		level, filter = slog.LevelWarn, "warn"
	case "error":
		level, filter = slog.LevelError, "error"
	}
	lines, err := s.Store.Logs(r.Context(), level, logLines)
	if err != nil {
		fail(w, err)
		return
	}
	live := q.Get("live") == "1"
	if live {
		w.Header().Set("Refresh", "5")
	}
	link := func(label, level string, live, current bool) g.Node {
		href := "/log?level=" + level
		if live {
			href += "&live=1"
		}
		return A(Href(href), Class(navClass), g.Text(label), g.If(current, g.Attr("aria-current", "page")))
	}
	rows := make([]g.Node, len(lines))
	for i, e := range lines {
		variant := ""
		switch {
		case e.Level >= slog.LevelError:
			variant = "error"
		case e.Level >= slog.LevelWarn:
			variant = "warning"
		}
		rows[i] = Tr(
			Td(Class("whitespace-nowrap align-top"), g.Text(e.Time.Format("01-02 15:04:05"))),
			Td(Class("align-top"), badge(variant, e.Level.String())),
			Td(Class("align-top"), g.Text(e.Message), Div(Class("muted break-all font-mono text-xs"), g.Text(e.Attrs))),
		)
	}
	body := P(Class("muted"), g.Text("Nothing logged yet."))
	if len(rows) > 0 {
		body = table([]string{"Time", "Level", "Message"}, rows)
	}
	liveLabel := "Follow"
	if live {
		liveLabel = "Stop following"
	}
	render(w, http.StatusOK, s.page("Log", "/log", "",
		pageHead("Log", "What the gateway has been doing, newest first."),
		Div(Class("mb-3 flex flex-wrap gap-1"),
			link("All", "all", live, filter == "all"), link("Warnings", "warn", live, filter == "warn"),
			link("Errors", "error", live, filter == "error"), Span(Class("flex-1")), link(liveLabel, filter, !live, false)),
		card(body),
	))
}
