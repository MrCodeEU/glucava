package look

import (
	"fmt"
	"math"
	"strings"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"
)

// A workout is drawn as the place it happened: the sky of the hour it started,
// the elevation as land, and one measured series running over it. The drawing
// does not follow the light or dark theme; the sky is its own ground.

// Colours of the drawing. Land matches the dark theme's page.
const (
	Paper = "#f1f6ee"
	Low   = "#ff6b81"
	High  = "#ffc145"
	Land  = "#14231d"
)

// Point is one reading: At runs from 0 (start) to 1 (end).
type Point struct{ At, V float64 }

// Scene is one drawing.
type Scene struct {
	ID        string // unique on the page; names the gradient
	Hour      int    // local hour of the start, which colours the sky
	Height    int    // CSS pixels
	Series    []Point
	Elevation []float64 // any unit, evenly spaced; empty draws flat land
	Min, Max  float64   // the series' scale
	Low, High float64   // target limits; zero leaves them out
	Thin      bool      // for thumbnails
	Label     string    // what a screen reader hears
}

// sky returns the top and bottom colour at an hour of the day.
func sky(hour int) (top, bottom string) {
	switch {
	case hour >= 5 && hour < 10:
		return "#2b2f5e", "#a8466c" // dawn
	case hour >= 10 && hour < 17:
		return "#0d5c9e", "#2a7ba8" // day
	case hour >= 17 && hour < 21:
		return "#3a1f4d", "#a94a2a" // dusk
	}
	return "#0b1026", "#26345c" // night
}

// The series sits between these shares of the height; land fills the rest.
const (
	seriesTop    = 0.14
	seriesBottom = 0.78
	maxPoints    = 300
)

// Y is the height in CSS pixels at which value v is drawn.
func (s Scene) Y(v float64) float64 {
	h := float64(s.Height)
	if s.Max <= s.Min {
		return h * (seriesTop + seriesBottom) / 2
	}
	f := math.Max(0, math.Min(1, (v-s.Min)/(s.Max-s.Min)))
	return h*seriesBottom - f*h*(seriesBottom-seriesTop)
}

// thin keeps at most maxPoints, always the first, last, lowest and highest.
func thin(p []Point) []Point {
	if len(p) <= maxPoints {
		return p
	}
	lo, hi := 0, 0
	for i := range p {
		if p[i].V < p[lo].V {
			lo = i
		}
		if p[i].V > p[hi].V {
			hi = i
		}
	}
	step := (len(p) + maxPoints - 1) / maxPoints
	var out []Point
	for i := range p {
		if i%step == 0 || i == lo || i == hi || i == len(p)-1 {
			out = append(out, p[i])
		}
	}
	return out
}

const width = 1000 // viewBox units; the drawing stretches to its box

// SVG renders the scene.
func (s Scene) SVG() g.Node {
	h := float64(s.Height)
	top, bottom := sky(s.Hour)
	var b strings.Builder
	fmt.Fprintf(&b, `<defs><linearGradient id="sky-%s" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="%s"/><stop offset="1" stop-color="%s"/></linearGradient></defs>`,
		s.ID, top, bottom)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="url(#sky-%s)"/>`, width, s.Height, s.ID)
	if s.Low > 0 && s.High > s.Low {
		fmt.Fprintf(&b, `<rect y="%.1f" width="%d" height="%.1f" fill="#fff" opacity="0.08"/>`, s.Y(s.High), width, s.Y(s.Low)-s.Y(s.High))
		for _, v := range []float64{s.Low, s.High} {
			fmt.Fprintf(&b, `<line x1="0" x2="%d" y1="%.1f" y2="%.1f" stroke="#fff" stroke-opacity="0.5" stroke-dasharray="2 6" vector-effect="non-scaling-stroke"/>`, width, s.Y(v), s.Y(v))
		}
	}
	b.WriteString(land(s.Elevation, h))
	stroke := 4.0
	if s.Thin {
		stroke = 2.5
	}
	pts := thin(s.Series)
	for i := 1; i < len(pts); i++ {
		p, q := pts[i-1], pts[i]
		// A single low reading must show, so a segment takes its worse end.
		colour, low := Paper, false
		switch {
		case s.Low > 0 && min(p.V, q.V) < s.Low:
			colour, low = Low, true
		case s.High > 0 && max(p.V, q.V) > s.High:
			colour = High
		}
		x1, x2 := p.At*width, q.At*width
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%g" stroke-linecap="round" vector-effect="non-scaling-stroke"/>`,
			x1, s.Y(p.V), x2, s.Y(q.V), colour, stroke)
		// Low stretches are hatched as well, so they do not rest on colour.
		if low && !s.Thin {
			fmt.Fprintf(&b, `<line x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f" stroke="%s" stroke-width="2" vector-effect="non-scaling-stroke"/>`,
				x2, x2, s.Y(q.V)-8, s.Y(q.V)+8, Low)
		}
	}
	return g.Raw(fmt.Sprintf(`<svg viewBox="0 0 %d %d" width="100%%" height="%d" preserveAspectRatio="none" role="img" aria-label="%s" style="display:block">%s</svg>`,
		width, s.Height, s.Height, escape(s.Label), b.String()))
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// land is the elevation as a silhouette along the bottom edge.
func land(ele []float64, h float64) string {
	if len(ele) < 2 {
		return fmt.Sprintf(`<rect y="%.1f" width="%d" height="%.1f" fill="%s"/>`, h*0.92, width, h*0.08+1, Land)
	}
	lo, hi := ele[0], ele[0]
	for _, v := range ele {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	// A flat route must look flat, not like noise blown up to mountains.
	span := math.Max(hi-lo, 40)
	step := max(1, len(ele)/200)
	var pts strings.Builder
	for i := 0; i < len(ele); i += step {
		fmt.Fprintf(&pts, " %.1f,%.1f", float64(i)/float64(len(ele)-1)*width, h*0.94-(ele[i]-lo)/span*h*0.22)
	}
	fmt.Fprintf(&pts, " %d,%.1f", width, h*0.94-(ele[len(ele)-1]-lo)/span*h*0.22)
	return fmt.Sprintf(`<polygon points="0,%.1f%s %d,%.1f" fill="%s"/>`, h, pts.String(), width, h, Land)
}

// Note is a label on a scene, placed over the drawing at x percent and y
// pixels. It is text in the page, not in the stretched SVG.
func Note(x, y float64, text, colour string) g.Node {
	shift := "-50%"
	switch {
	case x < 12:
		shift = "0"
	case x > 88:
		shift = "-100%"
	}
	return Span(Class("scene-mark"),
		g.Attr("style", fmt.Sprintf("left:%.1f%%;top:%.0fpx;transform:translateX(%s);color:%s", x, y, shift, colour)),
		g.Text(text))
}
