package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/MrCodeEU/glucava/internal/strava"
)

type fake struct {
	ids     []int // newest first
	pages   int
	details []string
	fail    error
}

func (f *fake) LogPage(_ context.Context, page, per int) ([]json.RawMessage, int, error) {
	f.pages++
	var out []json.RawMessage
	for i := (page - 1) * per; i < len(f.ids) && i < page*per; i++ {
		id := f.ids[i]
		out = append(out, json.RawMessage(fmt.Sprintf(`{"id":%d,"name":"a%d","sport_type":"Ride",
			"start_time":%q,"elapsed_time_raw":200,"moving_time_raw":100,"distance_raw":1000,"bike_id":7,"description":"hi"}`,
			id, id, time.Date(2026, 1, 1, 0, id, 0, 0, time.UTC).Format(time.RFC3339))))
	}
	return out, len(f.ids), nil
}

func (f *fake) Detail(_ context.Context, id string) (*strava.Detail, error) {
	f.details = append(f.details, id)
	if f.fail != nil {
		return nil, f.fail
	}
	kudos := 3
	return &strava.Detail{AthleteID: 42, AthleteName: "Ada Byron", Kudos: &kudos, Streams: map[string]json.RawMessage{
		"time":      json.RawMessage(`[0,1,2]`),
		"heartrate": json.RawMessage(`[0,100,120]`),
		"latlng":    json.RawMessage(`[[38.5,-120.2],[40.7,-120.95],[43.252,-126.453]]`),
	}}, nil
}

func TestEncodePolyline(t *testing.T) {
	// The example from Google's description of the format.
	got := encodePolyline([][2]float64{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}})
	if want := "_p~iF~ps|U_ulLnnqC_mqNvxq`@"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSyncAndAPI(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	src := &fake{}
	for i := 45; i > 0; i-- {
		src.ids = append(src.ids, i)
	}
	s := &Syncer{Source: src, Store: store, Details: 2, Pause: func(context.Context) error { return nil }}
	if err := s.Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	if src.pages != 3 || fmt.Sprint(src.details) != "[45 44]" {
		t.Fatalf("first cycle: pages %d, details %v", src.pages, src.details)
	}
	src.pages, src.details = 0, nil
	src.ids = append([]int{46}, src.ids...)
	if err := s.Cycle(ctx); err != nil {
		t.Fatal(err)
	}
	if src.pages != 2 || fmt.Sprint(src.details) != "[46 43]" {
		t.Fatalf("second cycle: pages %d, details %v", src.pages, src.details)
	}

	srv := httptest.NewServer(Handler(store, Options{}))
	t.Cleanup(srv.Close)
	token, err := store.CreateToken(ctx, "t", false)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, tok string, into any) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if into != nil {
			if err := json.NewDecoder(res.Body).Decode(into); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}
	for _, bad := range []string{"", "nope"} {
		if got := get("/api/v3/athlete", bad, nil); got != http.StatusUnauthorized {
			t.Errorf("token %q: status %d", bad, got)
		}
	}
	var list []map[string]any
	after := strconv.FormatInt(time.Date(2026, 1, 1, 0, 43, 0, 0, time.UTC).Unix(), 10)
	get("/api/v3/athlete/activities?per_page=2&after="+after, token, &list)
	if len(list) != 2 || list[0]["id"] != float64(44) || list[0]["gear_id"] != "b7" || list[0]["average_heartrate"] != float64(110) {
		t.Errorf("list = %v", list)
	}
	var one map[string]any
	get("/api/v3/activities/46", token, &one)
	if one["description"] != "hi" || one["kudos_count"] != float64(3) || one["map"] == nil {
		t.Errorf("activity = %v", one)
	}
	var streams map[string]map[string]any
	get("/api/v3/activities/46/streams?keys=heartrate&key_by_type=true", token, &streams)
	if len(streams) != 1 || streams["heartrate"]["original_size"] != float64(3) {
		t.Errorf("streams = %v", streams)
	}
	var st map[string]any
	get("/api/v3/athletes/42/stats", token, &st)
	if st["all_ride_totals"].(map[string]any)["count"] != float64(46) {
		t.Errorf("stats = %v", st)
	}
	if got := get("/api/v3/activities/999", token, nil); got != http.StatusNotFound {
		t.Errorf("missing activity: status %d", got)
	}
}

func TestSyncStopsOnExpiredSession(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	src := &fake{ids: []int{2, 1}, fail: strava.ErrSessionExpired}
	s := &Syncer{Source: src, Store: store, Details: 2, Pause: func(context.Context) error { return nil }}
	if err := s.Cycle(context.Background()); err == nil || len(src.details) != 1 {
		t.Errorf("err %v, details %v", err, src.details)
	}
}

// A rate limit ends the run at once and costs the activity none of its tries.
func TestRateLimit(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	src := &fake{ids: []int{3, 2, 1}, fail: fmt.Errorf("streams: %w", strava.ErrRateLimited)}
	s := &Syncer{Source: src, Store: store, Details: 3, Pause: func(context.Context) error { return nil }}
	for range maxFailures + 1 {
		if err := s.Cycle(ctx); !errors.Is(err, strava.ErrRateLimited) {
			t.Fatalf("cycle: %v", err)
		}
	}
	if got := fmt.Sprint(src.details); got != "[3 3 3 3]" {
		t.Errorf("details = %s", got)
	}
}

func TestBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{1: time.Hour, 2: 2 * time.Hour, 5: 16 * time.Hour, 6: 24 * time.Hour, 100: 24 * time.Hour} {
		if got := backoff(30*time.Minute, n); got != want {
			t.Errorf("backoff(%d) = %s, want %s", n, got, want)
		}
	}
}
