// Package stravajobs adapts internal/strava to the types and errors of
// Glucava's job pipeline, so that the Strava code itself knows nothing about
// Glucava. It is the seam where an HTTP client of the Strava gateway will go.
package stravajobs

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/MrCodeEU/glucava/internal/chartimg"
	"github.com/MrCodeEU/glucava/internal/jobs"
	"github.com/MrCodeEU/glucava/internal/strava"
)

// Writer is a *strava.Writer that speaks in jobs types.
type Writer struct{ *strava.Writer }

var (
	_ jobs.Writer          = Writer{}
	_ jobs.PhotoWriter     = Writer{}
	_ jobs.HRSource        = Writer{}
	_ jobs.ElevationSource = Writer{}
)

// New wraps w.
func New(w *strava.Writer) Writer { return Writer{w} }

// UpdateDescription implements jobs.Writer.
func (w Writer) UpdateDescription(ctx context.Context, id string, merge func(string) string) error {
	return mapErr(w.Writer.UpdateDescription(ctx, id, merge))
}

// UploadPhoto implements jobs.PhotoWriter.
func (w Writer) UploadPhoto(ctx context.Context, id, name string, png []byte) error {
	return mapErr(w.Writer.UploadPhoto(ctx, id, name, png))
}

// CheckSession reports jobs.ErrSessionExpired when the login is gone.
func (w Writer) CheckSession(ctx context.Context) error {
	return mapErr(w.Writer.CheckSession(ctx))
}

// Inspect dry-runs the edit page without saving anything.
func (w Writer) Inspect(ctx context.Context, id string, includeHTML bool) (*strava.Report, error) {
	rep, err := w.Writer.Inspect(ctx, id, includeHTML)
	return rep, mapErr(err)
}

// ListRecent returns the newest activities as pending jobs.
func (w Writer) ListRecent(ctx context.Context, limit int) ([]jobs.Activity, error) {
	list, err := w.Writer.ListRecent(ctx, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	var out []jobs.Activity
	for _, a := range list {
		out = append(out, activity(a))
	}
	return out, nil
}

// FindActivity looks up one activity; nil means it was not found.
func (w Writer) FindActivity(ctx context.Context, id string) (*jobs.Activity, error) {
	found, err := w.Writer.FindActivity(ctx, id)
	if err != nil || found == nil {
		return nil, mapErr(err)
	}
	a := activity(*found)
	return &a, nil
}

// HeartRate implements jobs.HRSource.
func (w Writer) HeartRate(ctx context.Context, id string, start time.Time) ([]chartimg.HRPoint, error) {
	pts, err := w.Writer.HeartRate(ctx, id, start)
	var out []chartimg.HRPoint
	for _, p := range pts {
		out = append(out, chartimg.HRPoint{Time: p.Time, BPM: p.BPM})
	}
	return out, mapErr(err)
}

// Elevation implements jobs.ElevationSource.
func (w Writer) Elevation(ctx context.Context, id string, start time.Time) ([]chartimg.ElevPoint, error) {
	pts, err := w.Writer.Elevation(ctx, id, start)
	var out []chartimg.ElevPoint
	for _, p := range pts {
		out = append(out, chartimg.ElevPoint{Time: p.Time, Meters: p.Meters})
	}
	return out, mapErr(err)
}

func activity(a strava.Activity) jobs.Activity {
	return jobs.Activity{
		StravaID:      a.StravaID,
		Name:          a.Name,
		Sport:         a.Sport,
		Start:         a.Start,
		Duration:      a.Duration,
		Distance:      a.Distance,
		ElevationGain: a.ElevationGain,
		Status:        jobs.StatusPending,
	}
}

// sentinels pairs each strava error with its jobs counterpart.
var sentinels = []struct{ from, to error }{
	{strava.ErrSessionExpired, jobs.ErrSessionExpired},
	{strava.ErrActivityNotFound, jobs.ErrActivityNotFound},
}

// mapped makes errors.Is match the jobs sentinel while keeping the original
// chain, which carries the queue's "permanent" marker.
type mapped struct{ err, from, to error }

func (m mapped) Error() string {
	return strings.Replace(m.err.Error(), m.from.Error(), m.to.Error(), 1)
}

func (m mapped) Unwrap() []error { return []error{m.err, m.to} }

func mapErr(err error) error {
	for _, s := range sentinels {
		if errors.Is(err, s.from) {
			return mapped{err, s.from, s.to}
		}
	}
	return err
}
