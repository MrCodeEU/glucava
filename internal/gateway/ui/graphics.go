package ui

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	g "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"
)

// Charts and the route are drawn as SVG on the server. ui.js adds the readout.

const (
	chartPoints    = 600
	tableRows      = 20
	routePointsMax = 1500
)

// series is one stream turned into a chart. Each has its own chart and axis.
type series struct {
	key, title, unit string
	scale            float64
}

var chartSeries = []series{
	{"altitude", "Elevation", "m", 1},
	{"heartrate", "Heart rate", "bpm", 1},
	{"velocity_smooth", "Speed", "km/h", 3.6},
	{"watts", "Power", "W", 1},
	{"cadence", "Cadence", "rpm", 1},
}

// values decodes a numeric stream; missing samples are NaN.
func values(raw json.RawMessage, scale float64) []float64 {
	var in []*float64
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	out := make([]float64, len(in))
	for i, v := range in {
		if v == nil {
			out[i] = math.NaN()
		} else {
			out[i] = *v * scale
		}
	}
	return out
}

// thin averages a series down to at most n buckets.
func thin(v []float64, n int) []float64 {
	if len(v) <= n {
		return v
	}
	out := make([]float64, n)
	for i := range out {
		sum, count := 0.0, 0
		for _, x := range v[i*len(v)/n : (i+1)*len(v)/n] {
			if !math.IsNaN(x) {
				sum, count = sum+x, count+1
			}
		}
		out[i] = math.NaN()
		if count > 0 {
			out[i] = sum / float64(count)
		}
	}
	return out
}

func bounds(v []float64) (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, x := range v {
		if !math.IsNaN(x) {
			lo, hi = min(lo, x), max(hi, x)
		}
	}
	return lo, hi, lo <= hi
}

// niceStep returns a round tick distance giving a few ticks over span.
func niceStep(span float64) float64 {
	raw := span / 3
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5} {
		if raw <= m*mag {
			return m * mag
		}
	}
	return 10 * mag
}

func f(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

func round(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }

func elapsedLabels(t []float64, n int) []string {
	out := make([]string, n)
	for i := range out {
		if len(t) > 0 {
			out[i] = clock(time.Duration(t[i*(len(t)-1)/max(n-1, 1)]) * time.Second)
		}
	}
	return out
}

func charts(streams map[string]json.RawMessage) []g.Node {
	elapsed := values(streams["time"], 1)
	var out []g.Node
	var head []string
	var columns [][]float64
	for _, s := range chartSeries {
		v := thin(values(streams[s.key], s.scale), chartPoints)
		lo, hi, ok := bounds(v)
		if !ok || len(v) < 2 || (lo == 0 && hi == 0) {
			continue
		}
		out = append(out, chart(s, v, elapsedLabels(elapsed, len(v)), lo, hi))
		head = append(head, s.title+" ("+s.unit+")")
		columns = append(columns, v)
	}
	if len(out) == 0 {
		return out
	}
	// The same numbers as a table, for those who cannot use the charts.
	n := len(columns[0])
	rows := min(tableRows, n)
	labels := elapsedLabels(elapsed, rows)
	trs := make([]g.Node, rows)
	for i := range trs {
		cells := []g.Node{Td(g.Text(labels[i]))}
		for _, c := range columns {
			v := "-"
			if x := c[i*(len(c)-1)/max(rows-1, 1)]; !math.IsNaN(x) {
				v = round(x)
			}
			cells = append(cells, Td(g.Text(v)))
		}
		trs[i] = Tr(cells...)
	}
	return append(out, card(g.El("details", g.El("summary", g.Text("Values as a table")),
		table(append([]string{"Elapsed"}, head...), trs))))
}

func chart(s series, v []float64, at []string, lo, hi float64) g.Node {
	const width, height = 1000.0, 160.0
	if hi == lo {
		lo, hi = lo-1, hi+1
	}
	step := niceStep(hi - lo)
	bottom, top := math.Floor(lo/step)*step, math.Ceil(hi/step)*step
	y := func(x float64) float64 { return height - (x-bottom)/(top-bottom)*height }

	var path strings.Builder
	readout := make([]string, len(v))
	gap := true
	for i, x := range v {
		if math.IsNaN(x) {
			gap = true
			continue
		}
		readout[i] = at[i] + " · " + round(x) + " " + s.unit
		cmd := "L"
		if gap {
			cmd, gap = "M", false
		}
		path.WriteString(cmd + f(float64(i)/float64(len(v)-1)*width) + " " + f(y(x)))
	}
	data, _ := json.Marshal(readout)

	var lines, labels []g.Node
	for i := 0; i <= int(math.Round((top-bottom)/step)); i++ {
		t := bottom + float64(i)*step
		lines = append(lines, g.El("line", g.Attr("x1", "0"), g.Attr("x2", "1000"), g.Attr("y1", f(y(t))), g.Attr("y2", f(y(t)))))
		labels = append(labels, Span(Style("top:"+f(y(t)/height*100)+"%"), g.Text(round(t))))
	}
	return card(
		Div(Class("flex flex-wrap items-baseline justify-between gap-2"),
			H2(g.Text(s.title+" ("+s.unit+")")), Span(Class("muted text-sm"), g.Attr("data-readout", ""), g.Text("Lowest "+round(lo)+", highest "+round(hi)))),
		Div(Class("chart"), g.Attr("data-chart", string(data)),
			Div(Class("chart-y"), g.Attr("aria-hidden", "true"), g.Group(labels)),
			Div(Class("chart-plot"),
				g.El("svg", g.Attr("viewBox", "0 0 1000 160"), g.Attr("preserveAspectRatio", "none"), g.Attr("role", "img"),
					g.Attr("aria-label", s.title+" over time, from "+round(lo)+" to "+round(hi)+" "+s.unit),
					g.El("g", g.Attr("class", "chart-grid"), g.Group(lines)),
					g.El("path", g.Attr("class", "chart-line"), g.Attr("d", path.String()))),
				Div(Class("chart-cursor"), g.Attr("hidden", "")))),
		Div(Class("chart-x"), g.Attr("aria-hidden", "true"), Span(g.Text(at[0])), Span(g.Text(at[len(at)/2])), Span(g.Text(at[len(at)-1]))),
	)
}

// routePoints returns the GPS track as Web Mercator coordinates in [0,1].
func routePoints(streams map[string]json.RawMessage) [][2]float64 {
	var in []*[2]float64
	if json.Unmarshal(streams["latlng"], &in) != nil {
		return nil
	}
	stride := max(len(in)/routePointsMax, 1)
	var out [][2]float64
	for i := 0; i < len(in); i += stride {
		p := in[i]
		if p == nil || math.Abs(p[0]) >= 85 || math.Abs(p[1]) > 180 || (p[0] == 0 && p[1] == 0) {
			continue
		}
		rad := p[0] * math.Pi / 180
		out = append(out, [2]float64{(p[1] + 180) / 360, (1 - math.Log(math.Tan(rad)+1/math.Cos(rad))/math.Pi) / 2})
	}
	return out
}

func routeMap(route [][2]float64, tiles bool) g.Node {
	const width, height, pad, tile = 800.0, 450.0, 30.0, 256.0
	minX, minY, maxX, maxY := 1.0, 1.0, 0.0, 0.0
	for _, p := range route {
		minX, maxX = min(minX, p[0]), max(maxX, p[0])
		minY, maxY = min(minY, p[1]), max(maxY, p[1])
	}
	// scale is the width of the whole world in picture units.
	scale := min((width-2*pad)/max(maxX-minX, 1e-9), (height-2*pad)/max(maxY-minY, 1e-9), tile*(1<<17))
	zoom := int(math.Floor(math.Log2(scale / tile)))
	if tiles {
		zoom = max(zoom, 0)
		scale = tile * math.Pow(2, float64(zoom)) // tiles look best unscaled
	}
	left, top := (minX+maxX)/2*scale-width/2, (minY+maxY)/2*scale-height/2

	var images []g.Node
	if tiles {
		n := 1 << zoom
		for x := int(math.Floor(left / tile)); float64(x)*tile < left+width; x++ {
			for y := int(math.Floor(top / tile)); float64(y)*tile < top+height; y++ {
				if y < 0 || y >= n {
					continue
				}
				images = append(images, g.El("image",
					g.Attr("href", tileHost+"/"+strconv.Itoa(zoom)+"/"+strconv.Itoa(((x%n)+n)%n)+"/"+strconv.Itoa(y)+".png"),
					g.Attr("x", f(float64(x)*tile-left)), g.Attr("y", f(float64(y)*tile-top)), g.Attr("width", "256"), g.Attr("height", "256")))
			}
		}
	}
	var points strings.Builder
	at := func(p [2]float64) (string, string) { return f(p[0]*scale - left), f(p[1]*scale - top) }
	for _, p := range route {
		x, y := at(p)
		points.WriteString(x + "," + y + " ")
	}
	dot := func(p [2]float64, class string) g.Node {
		x, y := at(p)
		return g.El("circle", g.Attr("class", class), g.Attr("cx", x), g.Attr("cy", y), g.Attr("r", "6"))
	}
	return Div(
		g.El("svg", g.Attr("class", "route"), g.Attr("viewBox", "0 0 800 450"), g.Attr("role", "img"), g.Attr("aria-label", "Route of the activity"),
			g.Group(images),
			g.El("polyline", g.Attr("class", "route-line"), g.Attr("points", strings.TrimSpace(points.String()))),
			dot(route[0], "route-start"), dot(route[len(route)-1], "route-end")),
		Div(Class("help"), g.Text("Green dot: start. Dark dot: finish."),
			g.If(tiles, g.Group([]g.Node{g.Text(" Map © "), A(Href("https://www.openstreetmap.org/copyright"), Rel("noopener noreferrer"), g.Text("OpenStreetMap contributors"))}))),
	)
}
