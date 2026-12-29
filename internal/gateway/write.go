package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// Writer changes activities; *strava.Writer satisfies it.
type Writer interface {
	Description(ctx context.Context, id string) (string, error)
	UpdateDescription(ctx context.Context, id string, merge func(string) string) error
	UploadPhoto(ctx context.Context, id, name string, png []byte) error
	Inspect(ctx context.Context, id string, includeHTML bool) (*strava.Report, error)
	CheckSession(ctx context.Context) error
}

const (
	maxPhoto = 10 << 20
	// writeTimeout bounds a write, which goes on even if the client gives up:
	// stopping half way through a save is worse than finishing it.
	writeTimeout = 5 * time.Minute
)

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

func activityID(r *http.Request) (string, int64, bool) {
	s := r.PathValue("id")
	n, err := strconv.ParseInt(s, 10, 64)
	return s, n, err == nil && n > 0 && s == strconv.FormatInt(n, 10)
}

// writeFault reports a failed browser action. "permanent" tells the caller
// that trying again will not help, or could do harm.
func writeFault(r *http.Request, err error) (int, any, error) {
	slog.Error("strava action", "path", r.URL.Path, "err", err)
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, strava.ErrSessionExpired):
		status = http.StatusServiceUnavailable
	case errors.Is(err, strava.ErrRateLimited):
		status = http.StatusTooManyRequests
	case errors.Is(err, strava.ErrActivityNotFound):
		status = http.StatusNotFound
	}
	var p interface{ Permanent() bool }
	body := fault(err.Error())
	body["permanent"] = errors.As(err, &p) && p.Permanent()
	return status, body, nil
}

// description reads the live text from Strava, not the synced copy.
func (a *api) description(r *http.Request) (int, any, error) {
	id, _, ok := activityID(r)
	if !ok {
		return notFound()
	}
	text, err := a.Writer.Description(r.Context(), id)
	if err != nil {
		return writeFault(r, err)
	}
	return http.StatusOK, map[string]string{"description": text}, nil
}

// update changes the description. Unlike Strava, it wants the text the caller
// based its change on, so an edit made in the meantime is never overwritten.
func (a *api) update(r *http.Request) (int, any, error) {
	id, n, ok := activityID(r)
	if !ok {
		return notFound()
	}
	var req struct {
		Description *string `json:"description"`
		Expected    *string `json:"expected_description"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Description == nil || req.Expected == nil {
		return http.StatusBadRequest, fault("want JSON with description and expected_description; no other field can be changed"), nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), writeTimeout)
	defer cancel()
	conflict := false
	err := a.Writer.UpdateDescription(ctx, id, func(current string) string {
		if !strava.SameText(current, *req.Expected) {
			conflict = true
			return current // unchanged, so nothing is saved
		}
		return *req.Description
	})
	if err != nil {
		return writeFault(r, err)
	}
	if conflict {
		return http.StatusConflict, fault("the description changed since it was read; nothing was saved"), nil
	}
	if err := a.store.SetDescription(ctx, n, *req.Description); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"id": n, "description": *req.Description}, nil
}

// photo attaches a PNG, sent as the request body. Strava's API has no such call.
func (a *api) photo(r *http.Request) (int, any, error) {
	id, _, ok := activityID(r)
	if !ok {
		return notFound()
	}
	png, err := io.ReadAll(r.Body)
	if err != nil || !bytes.HasPrefix(png, pngMagic) {
		return http.StatusBadRequest, fault("the body must be a PNG of at most 10 MiB"), nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), writeTimeout)
	defer cancel()
	if err := a.Writer.UploadPhoto(ctx, id, "chart.png", png); err != nil {
		return writeFault(r, err)
	}
	return http.StatusCreated, map[string]string{"status": "uploaded"}, nil
}

// Check is the result of a dry run on an activity's edit page.
type Check struct {
	LoggedIn   bool `json:"logged_in"`
	NotFound   bool `json:"not_found"`
	FieldFound bool `json:"description_field"`
	SaveFound  bool `json:"save"`
}

// check tells whether the edit page still looks as expected. Nothing is saved.
func (a *api) check(r *http.Request) (int, any, error) {
	id, _, ok := activityID(r)
	if !ok {
		return notFound()
	}
	rep, err := a.Writer.Inspect(r.Context(), id, false)
	if err != nil {
		return writeFault(r, err)
	}
	return http.StatusOK, Check{LoggedIn: rep.LoggedIn, NotFound: rep.NotFound,
		FieldFound: rep.DescriptionSelector != "", SaveFound: rep.SaveMethod != ""}, nil
}

func (a *api) session(r *http.Request) (int, any, error) {
	if err := a.Writer.CheckSession(r.Context()); err != nil {
		return writeFault(r, err)
	}
	return http.StatusOK, map[string]string{"status": "ok"}, nil
}

// sync picks up new activities now instead of at the next interval.
func (a *api) sync(r *http.Request) (int, any, error) {
	if err := a.Syncer.Refresh(r.Context()); err != nil {
		return writeFault(r, err)
	}
	return http.StatusOK, map[string]string{"status": "ok"}, nil
}

// refresh reads an activity's page and streams now, unless that was done.
func (a *api) refresh(r *http.Request) (int, any, error) {
	rec, err := a.find(r)
	if err != nil || rec == nil {
		status, body, _ := notFound()
		return status, body, err
	}
	if rec.Detail == nil {
		if err := a.Syncer.Activity(r.Context(), rec.ID); err != nil {
			return writeFault(r, err)
		}
	}
	return http.StatusOK, map[string]string{"status": "ok"}, nil
}
