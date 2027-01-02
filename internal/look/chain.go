package look

import (
	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"
)

// State says how one part of the chain is doing.
type State int

const (
	Working State = iota
	Waiting
	Down
)

// Part is one link of the chain. Word says the state in text, so that neither
// colour nor shape has to carry it alone.
type Part struct {
	Name, Word string
	State      State
}

// One shape per state: a circle with a tick, a triangle, a square with a cross.
var shapes = map[State]string{
	Working: `<circle cx="10" cy="10" r="9" fill="currentColor"/><path d="M5.5 10.5l3 3 6-6.5" fill="none" stroke="var(--bg)" stroke-width="2.5"/>`,
	Waiting: `<path d="M10 1L19.5 18H.5z" fill="currentColor"/><path d="M10 7v5M10 14v2" stroke="var(--bg)" stroke-width="2.5"/>`,
	Down:    `<rect x="1" y="1" width="18" height="18" rx="2" fill="currentColor"/><path d="M6 6l8 8M14 6l-8 8" stroke="var(--bg)" stroke-width="2.5"/>`,
}

var stateNames = map[State]string{Working: "ok", Waiting: "waiting", Down: "down"}

// Chain lists the parts data passes through and how each is doing.
func Chain(label string, parts ...Part) g.Node {
	items := make([]g.Node, len(parts))
	for i, p := range parts {
		items[i] = Li(g.Attr("data-state", stateNames[p.State]),
			g.Raw(`<svg viewBox="0 0 20 20" width="18" height="18" aria-hidden="true">`+shapes[p.State]+`</svg>`),
			Span(B(g.Text(p.Name)), g.Text(" "), Small(g.Text(p.Word))))
	}
	return Ul(Class("chain"), g.Attr("aria-label", label), g.Group(items))
}
