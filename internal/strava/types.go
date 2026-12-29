package strava

import "time"

// Activity is one entry of the athlete's training log.
type Activity struct {
	StravaID string
	Name     string
	Sport    string
	Start    time.Time
	Duration time.Duration

	// Distance and ElevationGain come straight from the training-log listing
	// (checked 2026-09, real response), in meters. Legitimately 0 for a
	// trainer/manual entry.
	Distance      float64
	ElevationGain float64
}

// HRPoint is one heart rate reading.
type HRPoint struct {
	Time time.Time
	BPM  float64
}

// ElevPoint is one altitude reading, in meters.
type ElevPoint struct {
	Time   time.Time
	Meters float64
}
