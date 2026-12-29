package gateway

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// DetailData is what is stored about an activity beyond its log entry.
type DetailData struct {
	strava.Detail
	Derived Derived `json:"derived"`
}

// Derived holds values computed from the streams. Strava's own numbers may
// differ slightly, as it filters and weights differently.
type Derived struct {
	MaxSpeed         *float64    `json:"max_speed,omitempty"`
	ElevHigh         *float64    `json:"elev_high,omitempty"`
	ElevLow          *float64    `json:"elev_low,omitempty"`
	AverageHeartrate *float64    `json:"average_heartrate,omitempty"`
	MaxHeartrate     *float64    `json:"max_heartrate,omitempty"`
	AverageWatts     *float64    `json:"average_watts,omitempty"`
	MaxWatts         *float64    `json:"max_watts,omitempty"`
	AverageCadence   *float64    `json:"average_cadence,omitempty"`
	StartLatlng      *[2]float64 `json:"start_latlng,omitempty"`
	EndLatlng        *[2]float64 `json:"end_latlng,omitempty"`
	Polyline         string      `json:"polyline,omitempty"`
	SummaryPolyline  string      `json:"summary_polyline,omitempty"`
}

// summaryPoints bounds the route kept in the summary polyline.
const summaryPoints = 200

func numbers(streams map[string]json.RawMessage, key string) []float64 {
	var v []float64
	_ = json.Unmarshal(streams[key], &v)
	return v
}

// stats returns the mean and extremes of v, skipping values skip accepts.
func stats(v []float64, skip func(float64) bool) (avg, lo, hi *float64) {
	var sum, min, max float64
	n := 0
	for _, x := range v {
		if skip != nil && skip(x) {
			continue
		}
		if n == 0 || x < min {
			min = x
		}
		if n == 0 || x > max {
			max = x
		}
		sum += x
		n++
	}
	if n == 0 {
		return nil, nil, nil
	}
	mean := math.Round(sum/float64(n)*10) / 10
	return &mean, &min, &max
}

func derive(streams map[string]json.RawMessage) Derived {
	var d Derived
	zero := func(x float64) bool { return x <= 0 }
	_, _, d.MaxSpeed = stats(numbers(streams, "velocity_smooth"), nil)
	_, d.ElevLow, d.ElevHigh = stats(numbers(streams, "altitude"), nil)
	d.AverageHeartrate, _, d.MaxHeartrate = stats(numbers(streams, "heartrate"), zero)
	// Coasting is a real 0 W reading, so power keeps its zeros.
	d.AverageWatts, _, d.MaxWatts = stats(numbers(streams, "watts"), nil)
	d.AverageCadence, _, _ = stats(numbers(streams, "cadence"), zero)

	var route [][2]float64
	_ = json.Unmarshal(streams["latlng"], &route)
	if len(route) > 0 {
		d.StartLatlng, d.EndLatlng = &route[0], &route[len(route)-1]
		d.Polyline = encodePolyline(route)
		step := len(route)/summaryPoints + 1
		var short [][2]float64
		for i := 0; i < len(route); i += step {
			short = append(short, route[i])
		}
		d.SummaryPolyline = encodePolyline(append(short, route[len(route)-1]))
	}
	return d
}

// encodePolyline writes points in Google's encoded polyline format.
func encodePolyline(points [][2]float64) string {
	var b strings.Builder
	var last [2]int
	for _, p := range points {
		for i := range 2 {
			v := int(math.Round(p[i] * 1e5))
			delta := v - last[i]
			last[i] = v
			u := delta << 1
			if delta < 0 {
				u = ^u
			}
			for u >= 0x20 {
				b.WriteByte(byte((0x20 | (u & 0x1f)) + 63))
				u >>= 5
			}
			b.WriteByte(byte(u + 63))
		}
	}
	return b.String()
}
