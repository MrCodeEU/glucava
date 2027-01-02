package web

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"

	"github.com/MrCodeEU/glucava/internal/i18n"
	"github.com/MrCodeEU/glucava/internal/jobs"
	"github.com/MrCodeEU/glucava/internal/look"
	"github.com/MrCodeEU/glucava/internal/stats"
)

// The home page: the workout just processed, drawn as the place it happened,
// then how the workouts and the days before it went.

// Workout is one activity with the readings taken during it.
type Workout struct {
	Act     jobs.Activity
	Samples []stats.Sample // inside the activity, oldest first
}

// Day is one calendar day of readings and the workouts in it.
type Day struct {
	Start   time.Time
	Samples []stats.Sample
	Acts    []jobs.Activity
}

const (
	recentWorkouts = 5
	shownDays      = 7
	insightDays    = 60
)

// latestData fills the parts of d the home page draws. A failure leaves the
// part empty rather than the page broken.
func (s *Server) latestData(ctx context.Context, d *DashData) {
	load := func(from, to time.Time) []stats.Sample {
		out, err := s.Store.LoadSamplesFast(ctx, from, to)
		if err != nil {
			slog.Error("load readings", "err", err)
		}
		return out
	}
	// ListActivities is newest first.
	for _, a := range d.Acts {
		samples := load(a.Start, a.End())
		if d.Hero == nil && a.Status == jobs.StatusDone && len(samples) > 1 {
			d.Hero = &Workout{Act: a, Samples: samples}
			continue
		}
		if len(d.Recent) < recentWorkouts && len(samples) > 1 {
			d.Recent = append(d.Recent, Workout{Act: a, Samples: samples})
		}
		if len(d.Recent) == recentWorkouts && d.Hero != nil {
			break
		}
	}
	y, m, day := d.Now.In(d.Loc).Date()
	first := time.Date(y, m, day-(shownDays-1), 0, 0, 0, 0, d.Loc)
	week := load(first, d.Now)
	for i := shownDays - 1; i >= 0; i-- {
		from := first.AddDate(0, 0, i)
		to := from.AddDate(0, 0, 1)
		dd := Day{Start: from}
		for _, sm := range week {
			if !sm.Time.Before(from) && sm.Time.Before(to) {
				dd.Samples = append(dd.Samples, sm)
			}
		}
		for _, a := range d.Acts {
			if !a.Start.Before(from) && a.Start.Before(to) {
				dd.Acts = append(dd.Acts, a)
			}
		}
		d.Days = append(d.Days, dd)
	}
}

// ---------------------------------------------------------------- drawing

// scale is the value range drawn for samples, in mg/dL.
func scale(samples []stats.Sample) (lo, hi float64) {
	lo, hi = 40, 220
	for _, s := range samples {
		hi = math.Max(hi, s.Value)
	}
	return lo, hi
}

func workoutScene(w Workout, d DashData, id string, height int, thin bool, label string) look.Scene {
	a := w.Act
	dur := math.Max(a.Duration.Seconds(), 1)
	pts := make([]look.Point, len(w.Samples))
	for i, s := range w.Samples {
		pts[i] = look.Point{At: math.Max(0, math.Min(1, s.Time.Sub(a.Start).Seconds()/dur)), V: s.Value}
	}
	ele := make([]float64, len(a.Elevation))
	for i, e := range a.Elevation {
		ele[i] = e.Meters
	}
	lo, hi := scale(w.Samples)
	return look.Scene{ID: id, Hour: a.Start.In(d.Loc).Hour(), Height: height, Series: pts, Elevation: ele,
		Min: lo, Max: hi, Low: d.Thr.Low, High: d.Thr.High, Thin: thin, Label: label}
}

// summary is the numbers of a workout's own readings.
func (d DashData) summary(w Workout) (stats.Summary, bool) {
	return stats.Summarize(w.Samples, stats.Range{Low: d.Thr.Low, High: d.Thr.High})
}

func activityName(tr *i18n.Translator, a jobs.Activity) string {
	if a.Name == "" {
		return tr.T("dash.activity.untitled", "id", a.StravaID)
	}
	return a.Name
}

// minutesBelow estimates the time under low from the share of readings there.
func minutesBelow(w Workout, low float64) int {
	n := 0
	for _, s := range w.Samples {
		if s.Value < low {
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return max(1, int(math.Round(w.Act.Duration.Minutes()*float64(n)/float64(len(w.Samples)))))
}

const heroHeight = 320

func heroSection(tr *i18n.Translator, d DashData) g.Node {
	if d.Hero == nil {
		return Div(ID("hero"), Card(EmptyState("activity", tr.T("dash.empty.title"), tr.T("latest.empty"))))
	}
	w := *d.Hero
	a := w.Act
	sum, _ := d.summary(w)
	val := func(v float64) string { return valueT(tr, v, d.Unit) }
	label := tr.T("latest.scene.aria", "name", activityName(tr, a), "tir", fmt.Sprintf("%.0f", sum.TIR), "min", val(sum.Min), "max", val(sum.Max))
	sc := workoutScene(w, d, "hero", heroHeight, false, label)

	first, last := w.Samples[0], w.Samples[len(w.Samples)-1]
	lowest := first
	for _, s := range w.Samples {
		if s.Value < lowest.Value {
			lowest = s
		}
	}
	at := func(t time.Time) float64 {
		return math.Max(0, math.Min(100, t.Sub(a.Start).Seconds()/math.Max(a.Duration.Seconds(), 1)*100))
	}
	const muted = "#a9beb0"
	// The low limit's label keeps away from the lowest reading's.
	lowAt := 30.0
	if math.Abs(at(lowest.Time)-lowAt) < 22 {
		lowAt = 68
	}
	notes := []g.Node{
		look.Note(68, sc.Y(d.Thr.High)-22, tr.T("latest.limit.high", "v", val(d.Thr.High)), muted),
		look.Note(lowAt, sc.Y(d.Thr.Low)+4, tr.T("latest.limit.low", "v", val(d.Thr.Low)), muted),
		look.Note(0, sc.Y(first.Value)-28, tr.T("latest.start", "v", val(first.Value)), look.Paper),
		look.Note(100, sc.Y(last.Value)-28, tr.T("latest.end", "v", val(last.Value)), look.Paper),
	}
	if mins := minutesBelow(w, d.Thr.Low); mins > 0 {
		notes = append(notes, look.Note(at(lowest.Time), sc.Y(lowest.Value)+12,
			"▼ "+tr.T("latest.lowest_low", "v", val(lowest.Value), "min", fmt.Sprint(mins)), look.Low))
	} else {
		notes = append(notes, look.Note(at(lowest.Time), sc.Y(lowest.Value)+12, tr.T("latest.lowest", "v", val(lowest.Value)), look.Paper))
	}
	for i, t := range []time.Time{a.Start, a.Start.Add(a.Duration / 2), a.End()} {
		notes = append(notes, look.Note(float64(i)*50, heroHeight-24, tr.Time(t.In(d.Loc)), look.Paper))
	}

	meta := fmtWhenT(tr, a.Start, d.Loc, d.Now) + " · " + fmtDurationT(tr, a.Duration)
	if a.Distance > 0 {
		meta += " · " + tr.T("dash.distance", "km", tr.Num(a.Distance/1000, 1))
	}
	number := func(v, name string) g.Node {
		return Div(Div(Class("font-display text-4xl font-extrabold leading-none"), g.Text(v)),
			Div(Class("text-xs text-ink-2"), g.Text(name)))
	}
	href := "/activity/" + a.StravaID
	return Div(ID("hero"), Class("mb-6"),
		Div(Class("mb-2"),
			H1(A(Href(href), Class("text-ink"), g.Text(activityName(tr, a)))),
			Div(Class("text-sm text-ink-2"), g.Text(meta))),
		Div(Class("scene"), sc.SVG(), g.Group(notes)),
		Div(Class("mt-3 flex flex-wrap items-end gap-x-6 gap-y-3"),
			Div(
				Div(Class("font-display text-8xl font-extrabold leading-none"), g.Text(fmt.Sprintf("%.0f%%", sum.TIR))),
				Div(Class("text-sm text-ink-2"), g.Text(tr.T("latest.tir")))),
			Div(Class("flex gap-5 pb-1"),
				number(val(sum.Min), tr.T("latest.min")),
				number(val(sum.Max), tr.T("latest.max")),
				number(val(sum.Avg), tr.T("latest.avg", "unit", string(d.Unit)))),
		),
	)
}

func workoutRow(tr *i18n.Translator, d DashData, w Workout, i int) g.Node {
	a := w.Act
	sum, _ := d.summary(w)
	name := activityName(tr, a)
	sc := workoutScene(w, d, fmt.Sprintf("w%d", i), 64, true, name)
	below := sum.Below > 0
	class, note := "text-ok", tr.T("latest.in_range")
	if below {
		class, note = "text-bad", "▼ "+tr.T("latest.went_low")
	}
	return A(Href("/activity/"+a.StravaID), Class("flex items-center gap-3 text-ink no-underline hover:no-underline"),
		Div(Class("scene w-28 shrink-0"), sc.SVG()),
		Div(Class("min-w-0 flex-1"),
			Div(Class("truncate font-display text-xl font-bold leading-tight"), g.Text(name)),
			Div(Class("text-xs text-ink-2"), g.Text(fmtWhenT(tr, a.Start, d.Loc, d.Now)))),
		Div(Class("text-right"),
			Div(Class("font-display text-3xl font-extrabold leading-none"), Span(Class(class), g.Textf("%.0f%%", sum.TIR))),
			Div(Class("text-xs text-ink-2"), g.Text(note))),
	)
}

// dayStrip is one day of readings as a thin line, with its workouts as bars.
func dayStrip(tr *i18n.Translator, d DashData, day Day) g.Node {
	name := tr.Weekday(day.Start.Weekday(), false) + " " + fmt.Sprint(day.Start.Day())
	row := func(mid g.Node, right ...g.Node) g.Node {
		return Div(Class("grid grid-cols-[4.5rem_1fr_4rem] items-center gap-2"),
			Span(Class("text-xs text-ink-2"), g.Text(name)), mid,
			Span(Class("text-right font-display text-xl font-bold leading-none"), g.Group(right)))
	}
	sum, ok := stats.Summarize(day.Samples, stats.Range{Low: d.Thr.Low, High: d.Thr.High})
	if !ok {
		return row(Span(Class("text-xs text-ink-2"), g.Text(tr.T("latest.no_readings"))))
	}
	at := func(t time.Time) float64 { return math.Max(0, math.Min(1, t.Sub(day.Start).Hours()/24)) * 1000 }
	lo, hi := scale(day.Samples)
	y := func(v float64) float64 { return 36 - (v-lo)/(hi-lo)*34 }
	svg := ""
	for _, a := range day.Acts {
		svg += fmt.Sprintf(`<rect x="%.0f" y="0" width="%.0f" height="38" fill="currentColor" opacity="0.18"/>`, at(a.Start), math.Max(8, at(a.End())-at(a.Start)))
	}
	path, prev := "", time.Time{}
	for _, s := range day.Samples {
		cmd := "L"
		// A gap in the readings is a gap in the line.
		if s.Time.Sub(prev) > 20*time.Minute {
			cmd = "M"
		}
		path += fmt.Sprintf("%s%.1f %.1f", cmd, at(s.Time), y(s.Value))
		prev = s.Time
	}
	svg += fmt.Sprintf(`<line x1="0" x2="1000" y1="%.1f" y2="%.1f" stroke="var(--below)" stroke-dasharray="3 5" stroke-width="1" vector-effect="non-scaling-stroke"/>`, y(d.Thr.Low), y(d.Thr.Low))
	svg += `<path d="` + path + `" fill="none" stroke="currentColor" stroke-width="1.6" vector-effect="non-scaling-stroke"/>`
	marks := []g.Node{g.Textf("%.0f%%", sum.TIR)}
	if sum.Below > 0 {
		marks = append(marks, Span(Class("ml-0.5 text-xs text-bad"), g.Attr("title", tr.T("latest.went_low")), g.Text("▼")))
	}
	if sum.Above > 0 {
		marks = append(marks, Span(Class("ml-0.5 text-xs text-warn"), g.Attr("title", tr.T("latest.went_high")), g.Text("▲")))
	}
	return row(g.Raw(`<svg viewBox="0 0 1000 38" width="100%" height="38" preserveAspectRatio="none" aria-hidden="true" class="rounded bg-surface-2">`+svg+`</svg>`), marks...)
}

func daysSection(tr *i18n.Translator, d DashData) g.Node {
	rows := make([]g.Node, len(d.Days))
	for i, day := range d.Days {
		rows[i] = dayStrip(tr, d, day)
	}
	return Div(ID("days"), H2(g.Text(tr.T("latest.days"))),
		Div(Class("flex flex-col gap-1.5"), g.Group(rows)),
		P(Class("mt-2 text-xs text-ink-2"), g.Text(tr.T("latest.days_help"))))
}

// ---------------------------------------------------------------- insights

// Insight is one sentence worth telling about recent workouts.
type Insight struct {
	Key  string
	Args []any
}

// insights looks for the two plain patterns: a time of day whose workouts
// often go low, and a sport that has stayed in range every time. acts is
// newest first; only processed ones count.
func insights(acts []jobs.Activity, now time.Time, loc *time.Location) []Insight {
	type tally struct{ n, low int }
	times := map[string]*tally{}
	sports := map[string]*tally{}
	var sportOrder []string
	for _, a := range acts {
		if a.Status != jobs.StatusDone || a.Summary == nil || a.Summary.Count == 0 || now.Sub(a.Start) > insightDays*24*time.Hour {
			continue
		}
		part := "evening"
		switch h := a.Start.In(loc).Hour(); {
		case h < 11:
			part = "morning"
		case h < 17:
			part = "afternoon"
		}
		if times[part] == nil {
			times[part] = &tally{}
		}
		if sports[a.Sport] == nil {
			sports[a.Sport] = &tally{}
			sportOrder = append(sportOrder, a.Sport)
		}
		times[part].n++
		sports[a.Sport].n++
		if a.Summary.Below > 0 {
			times[part].low++
			sports[a.Sport].low++
		}
	}
	var out []Insight
	keys := map[string]string{
		"morning":   i18n.Key("latest.insight.low_morning"),
		"afternoon": i18n.Key("latest.insight.low_afternoon"),
		"evening":   i18n.Key("latest.insight.low_evening"),
	}
	for _, part := range []string{"morning", "afternoon", "evening"} {
		if t := times[part]; t != nil && t.n >= 3 && t.low*2 >= t.n {
			out = append(out, Insight{keys[part], []any{"low", fmt.Sprint(t.low), "n", fmt.Sprint(t.n)}})
		}
	}
	for _, sport := range sportOrder {
		if t := sports[sport]; sport != "" && t.n >= 3 && t.low == 0 {
			out = append(out, Insight{i18n.Key("latest.insight.sport_ok"), []any{"sport", sport, "n", fmt.Sprint(t.n)}})
			break
		}
	}
	return out
}

func insightSection(tr *i18n.Translator, d DashData) g.Node {
	var lines []g.Node
	for _, in := range insights(d.Acts, d.Now, d.Loc) {
		lines = append(lines, P(Class("text-lg leading-snug"), g.Text(tr.T(in.Key, in.Args...)))) // i18n:dynamic
	}
	if len(lines) == 0 {
		lines = append(lines, P(Class("text-ink-2"), g.Text(tr.T("latest.insight.none"))))
	}
	return Div(ID("insights"), H2(g.Text(tr.T("latest.insights"))), g.Group(lines))
}

// latestView is everything on the home page that the live stream replaces.
func latestView(tr *i18n.Translator, d DashData) g.Node {
	rows := make([]g.Node, len(d.Recent))
	for i, w := range d.Recent {
		rows[i] = workoutRow(tr, d, w, i)
	}
	return Div(ID("live"),
		heroSection(tr, d),
		Div(Class("grid gap-8 lg:grid-cols-3"),
			Div(H2(g.Text(tr.T("latest.workouts"))),
				Div(Class("flex flex-col gap-3"), g.Group(rows)),
				g.If(len(rows) == 0, P(Class("text-ink-2"), g.Text(tr.T("latest.no_workouts")))),
				P(Class("mt-3"), A(Href("/activities"), g.Text(tr.T("latest.all"))))),
			Div(nowCard(d), daysSection(tr, d)),
			insightSection(tr, d),
		),
	)
}
