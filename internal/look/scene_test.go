package look

import (
	"strings"
	"testing"
)

func TestScene(t *testing.T) {
	var pts []Point
	for i := range 1000 {
		v := 110.0
		if i == 500 {
			v = 55
		}
		pts = append(pts, Point{At: float64(i) / 999, V: v})
	}
	if got := thin(pts); len(got) > maxPoints+3 || got[len(got)-1].At != 1 {
		t.Errorf("thinned to %d", len(got))
	}
	s := Scene{ID: "a", Hour: 18, Height: 300, Series: pts, Min: 40, Max: 220, Low: 70, High: 180, Label: `run "x" <b>`}
	var b strings.Builder
	if err := s.SVG().Render(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	// The one low reading survives thinning, and the label cannot break out.
	if !strings.Contains(out, Low) || strings.Contains(out, "<b>") || !strings.Contains(out, "sky-a") {
		t.Errorf("unexpected drawing: %.300s", out)
	}
	if s.Y(40) <= s.Y(220) || s.Y(0) != s.Y(40) {
		t.Error("scale is wrong")
	}
}
