package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type api struct {
	Options
	store *Store
	now   func() time.Time

	mu           sync.Mutex // guards the two below
	denied       int        // refused requests not yet logged
	deniedLogged time.Time
}

// Options are what the API needs beyond the store. Without a Writer and a
// Syncer it is read-only.
type Options struct {
	Writer Writer
	Syncer *Syncer
	// WriteToken is an extra write token from the configuration, so that two
	// services can share one without a setup step. Empty means none.
	WriteToken string
}

// Handler serves the API.
func Handler(store *Store, o Options) http.Handler {
	a := &api{Options: o, store: store, now: time.Now}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	for path, h := range map[string]func(*http.Request) (int, any, error){
		"/api/v3/athlete":                 a.athlete,
		"/api/v3/athlete/activities":      a.list,
		"/api/v3/activities/{id}":         a.activity,
		"/api/v3/activities/{id}/streams": a.streams,
		"/api/v3/athletes/{id}/stats":     a.stats,
	} {
		mux.HandleFunc("GET "+path, a.serve(false, h))
	}
	if a.Writer != nil {
		mux.HandleFunc("GET /api/v3/activities/{id}/description", a.serve(true, a.description))
		mux.HandleFunc("PUT /api/v3/activities/{id}", a.serve(true, a.update))
		mux.HandleFunc("POST /api/v3/activities/{id}/photos", a.serve(true, a.photo))
		mux.HandleFunc("GET /api/v3/activities/{id}/check", a.serve(true, a.check))
		mux.HandleFunc("GET /api/v3/session", a.serve(true, a.session))
	}
	if a.Syncer != nil {
		mux.HandleFunc("GET /api/v3/status", a.serve(false, a.status))
		mux.HandleFunc("POST /api/v3/sync", a.serve(true, a.sync))
		mux.HandleFunc("POST /api/v3/activities/{id}/refresh", a.serve(true, a.refresh))
	}
	return mux
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// fault is Strava's error shape.
func fault(message string) map[string]any {
	return map[string]any{"message": message, "errors": []any{}}
}

// allowed reports whether token may make this request. A write token may also
// read; a read token can never change anything.
func (a *api) allowed(ctx context.Context, token string, write bool) (bool, error) {
	if a.WriteToken != "" && subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(hashToken(a.WriteToken))) == 1 {
		return true, nil
	}
	return a.store.useToken(ctx, token, write)
}

func (a *api) serve(write bool, h func(*http.Request) (int, any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Paths carry ids only; the token is in a header and never logged.
		done := func(status int) {
			level := slog.LevelInfo
			if status >= http.StatusBadRequest {
				level = slog.LevelWarn
			}
			slog.Log(r.Context(), level, "api request", "method", r.Method, "path", r.URL.Path,
				"status", status, "took", since(start))
		}
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		ok, err := a.allowed(r.Context(), token, write)
		// Until the token is accepted, the caller is anybody: one line a minute.
		switch {
		case errors.Is(err, context.Canceled):
			reply(w, http.StatusInternalServerError, fault("Internal Error"))
			return
		case err != nil:
			reply(w, http.StatusInternalServerError, fault("Internal Error"))
			a.refused(err)
			return
		case !ok:
			reply(w, http.StatusUnauthorized, fault("Authorization Error"))
			a.refused(nil)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxPhoto)
		status, body, err := h(r)
		if err != nil {
			slog.Error("api", "path", r.URL.Path, "err", err)
			status, body = http.StatusInternalServerError, fault("Internal Error")
		}
		reply(w, status, body)
		done(status)
	}
}

// refused logs requests that did not get past the token check at most once a
// minute, with their number. Anyone can send them, and they must not push the
// rest out of the log. err is why the check itself failed, if it did.
func (a *api) refused(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.denied++
	if time.Since(a.deniedLogged) < time.Minute {
		return
	}
	if err != nil {
		slog.Error("api: could not check a token", "count", a.denied, "err", err)
	} else {
		slog.Warn("api requests without a valid token", "count", a.denied)
	}
	a.denied, a.deniedLogged = 0, time.Now()
}

func notFound() (int, any, error) { return http.StatusNotFound, fault("Record Not Found"), nil }

// owner returns the newest activity detail that names the athlete.
func (a *api) owner(ctx context.Context) (*DetailData, error) {
	list, err := a.store.Activities(ctx, Query{Limit: 50})
	for _, r := range list {
		if r.Detail != nil && r.Detail.AthleteID > 0 {
			return r.Detail, nil
		}
	}
	return nil, err
}

func (a *api) athlete(r *http.Request) (int, any, error) {
	d, err := a.owner(r.Context())
	if err != nil || d == nil {
		status, body, _ := notFound()
		return status, body, err
	}
	first, last, _ := strings.Cut(d.AthleteName, " ")
	return http.StatusOK, map[string]any{"id": d.AthleteID, "resource_state": 2,
		"firstname": first, "lastname": last, "profile": d.AthleteAvatar, "profile_medium": d.AthleteAvatar}, nil
}

func intParam(r *http.Request, name string, def int) int {
	if n, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil && n > 0 {
		return n
	}
	return def
}

func (a *api) list(r *http.Request) (int, any, error) {
	per := min(intParam(r, "per_page", 30), 200)
	q := Query{Limit: per, Offset: (intParam(r, "page", 1) - 1) * per}
	if n := intParam(r, "after", 0); n > 0 {
		// As on Strava, "after" also turns the order around.
		q.After, q.OldestFirst = time.Unix(int64(n), 0), true
	}
	if n := intParam(r, "before", 0); n > 0 {
		q.Before = time.Unix(int64(n), 0)
	}
	list, err := a.store.Activities(r.Context(), q)
	out := []any{}
	for _, rec := range list {
		if m, ok := activityJSON(rec, false); ok {
			out = append(out, m)
		}
	}
	return http.StatusOK, out, err
}

// find returns the activity named in the path; nil when there is none.
func (a *api) find(r *http.Request) (*Record, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return nil, nil
	}
	list, err := a.store.Activities(r.Context(), Query{ID: id})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (a *api) activity(r *http.Request) (int, any, error) {
	rec, err := a.find(r)
	if err == nil && rec != nil {
		if m, ok := activityJSON(*rec, true); ok {
			return http.StatusOK, m, nil
		}
	}
	status, body, _ := notFound()
	return status, body, err
}

func (a *api) streams(r *http.Request) (int, any, error) {
	rec, err := a.find(r)
	if err != nil || rec == nil {
		status, body, _ := notFound()
		return status, body, err
	}
	all, err := a.store.Streams(r.Context(), rec.ID)
	if err != nil || len(all) == 0 {
		status, body, _ := notFound()
		return status, body, err
	}
	var keys []string
	if k := r.URL.Query().Get("keys"); k != "" {
		keys = strings.Split(k, ",")
		// Strava always includes the series the others are indexed by.
		keys = append(keys, "distance")
	}
	byType := map[string]any{}
	var types []string
	for t, data := range all {
		if keys == nil || slices.Contains(keys, t) {
			var values []json.RawMessage
			if err := json.Unmarshal(data, &values); err != nil {
				return 0, nil, err
			}
			series := "distance"
			if _, ok := all["distance"]; !ok {
				series = "time"
			}
			byType[t] = map[string]any{"data": data, "series_type": series,
				"original_size": len(values), "resolution": "high"}
			types = append(types, t)
		}
	}
	if r.URL.Query().Get("key_by_type") == "true" {
		return http.StatusOK, byType, nil
	}
	slices.Sort(types)
	out := []any{}
	for _, t := range types {
		m := byType[t].(map[string]any)
		m["type"] = t
		out = append(out, m)
	}
	return http.StatusOK, out, nil
}

type total struct {
	Count     int     `json:"count"`
	Distance  float64 `json:"distance"`
	Moving    int     `json:"moving_time"`
	Elapsed   int     `json:"elapsed_time"`
	Elevation float64 `json:"elevation_gain"`
}

func (t *total) add(e entry) {
	t.Count++
	t.Distance += e.Distance
	t.Moving += e.moving
	t.Elapsed += int(e.Duration / time.Second)
	t.Elevation += e.ElevationGain
}

// statsSports maps the sport types Strava counts in the athlete statistics.
var statsSports = map[string]string{
	"Ride": "ride", "VirtualRide": "ride", "MountainBikeRide": "ride", "GravelRide": "ride",
	"Run": "run", "TrailRun": "run", "VirtualRun": "run", "Swim": "swim",
}

func (a *api) stats(r *http.Request) (int, any, error) {
	d, err := a.owner(r.Context())
	if err != nil || d == nil || r.PathValue("id") != strconv.FormatInt(d.AthleteID, 10) {
		status, body, _ := notFound()
		return status, body, err
	}
	list, err := a.store.Activities(r.Context(), Query{})
	if err != nil {
		return 0, nil, err
	}
	totals := map[string]*total{}
	for _, when := range []string{"recent", "ytd", "all"} {
		for _, sport := range []string{"ride", "run", "swim"} {
			totals[when+"_"+sport+"_totals"] = &total{}
		}
	}
	now := a.now()
	var biggestRide float64
	for _, rec := range list {
		e, ok := parseLog(rec.Log)
		sport := statsSports[e.Sport]
		if !ok || sport == "" {
			continue
		}
		totals["all_"+sport+"_totals"].add(e)
		if e.local.Year() == now.Year() {
			totals["ytd_"+sport+"_totals"].add(e)
		}
		if e.Start.After(now.AddDate(0, 0, -28)) {
			totals["recent_"+sport+"_totals"].add(e)
		}
		if sport == "ride" {
			biggestRide = max(biggestRide, e.Distance)
		}
	}
	out := map[string]any{"biggest_ride_distance": biggestRide, "biggest_climb_elevation_gain": nil}
	for k, v := range totals {
		out[k] = v
	}
	return http.StatusOK, out, nil
}
