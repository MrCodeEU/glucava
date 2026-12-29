package gatewayclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MrCodeEU/glucava/internal/gateway"
	"github.com/MrCodeEU/glucava/internal/gatewayclient"
	"github.com/MrCodeEU/glucava/internal/jobs"
	"github.com/MrCodeEU/glucava/internal/strava"
)

// fake is both the Strava source and writer behind a real gateway.
type fake struct {
	text      string
	photos    int
	editOnce  string // someone edits the description right after it is read
	writeFail error
}

var start = time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)

func (f *fake) LogPage(_ context.Context, page, _ int) ([]json.RawMessage, int, error) {
	if page > 1 {
		return nil, 1, nil
	}
	return []json.RawMessage{json.RawMessage(`{"id":7,"name":"Ride","sport_type":"Ride",
		"start_time":"2026-05-01T08:00:00+0000","elapsed_time_raw":600,"distance_raw":5000,"elevation_gain_raw":40}`)}, 1, nil
}

func (f *fake) Detail(context.Context, string) (*strava.Detail, error) {
	return &strava.Detail{Streams: map[string]json.RawMessage{
		"time":      json.RawMessage(`[0,10,20]`),
		"heartrate": json.RawMessage(`[0,100,120]`),
		"altitude":  json.RawMessage(`[200,201,202]`),
	}}, nil
}

func (f *fake) Description(context.Context, string) (string, error) {
	text := f.text
	if f.editOnce != "" {
		f.text, f.editOnce = f.editOnce, ""
	}
	return text, f.writeFail
}

func (f *fake) UpdateDescription(_ context.Context, _ string, merge func(string) string) error {
	f.text = merge(f.text)
	return nil
}

func (f *fake) UploadPhoto(context.Context, string, string, []byte) error {
	f.photos++
	return nil
}

func (f *fake) Inspect(context.Context, string, bool) (*strava.Report, error) {
	return &strava.Report{LoggedIn: true, DescriptionSelector: "textarea", SaveMethod: "form"}, nil
}

func (f *fake) CheckSession(context.Context) error { return f.writeFail }

func setup(t *testing.T) (*gatewayclient.Client, *fake) {
	t.Helper()
	store, err := gateway.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f := &fake{text: "mine"}
	const token = "shared-token"
	srv := httptest.NewServer(gateway.Handler(store, gateway.Options{Writer: f, WriteToken: token,
		Syncer: &gateway.Syncer{Source: f, Store: store, Pause: func(context.Context) error { return nil }}}))
	t.Cleanup(srv.Close)
	c, err := gatewayclient.New(srv.URL+"/", token)
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestAgainstGateway(t *testing.T) {
	ctx := context.Background()
	c, f := setup(t)

	found, err := c.FindActivity(ctx, "7") // not synced yet
	if err != nil || found == nil || found.Sport != "Ride" || !found.Start.Equal(start) || found.Duration != 10*time.Minute {
		t.Fatalf("find: %+v, %v", found, err)
	}
	if missing, err := c.FindActivity(ctx, "8"); err != nil || missing != nil {
		t.Errorf("missing: %+v, %v", missing, err)
	}
	list, err := c.ListRecent(ctx, 20)
	if err != nil || len(list) != 1 || list[0].StravaID != "7" || list[0].Status != jobs.StatusPending {
		t.Fatalf("list: %+v, %v", list, err)
	}
	hr, err := c.HeartRate(ctx, "7", start)
	if err != nil || len(hr) != 2 || hr[0].BPM != 100 || !hr[0].Time.Equal(start.Add(10*time.Second)) {
		t.Errorf("heart rate: %+v, %v", hr, err)
	}
	if elev, err := c.Elevation(ctx, "7", start); err != nil || len(elev) != 3 {
		t.Errorf("elevation: %+v, %v", elev, err)
	}

	f.editOnce = "mine, edited"
	if err := c.UpdateDescription(ctx, "7", func(s string) string { return s + " +block" }); err != nil || f.text != "mine, edited +block" {
		t.Errorf("concurrent edit: %q, %v", f.text, err)
	}
	if err := c.UploadPhoto(ctx, "7", "x.png", []byte("\x89PNG\r\n\x1a\nxx")); err != nil || f.photos != 1 {
		t.Errorf("photo: %v", err)
	}
	if rep, err := c.Inspect(ctx, "7"); err != nil || !rep.FieldFound || !rep.SaveFound {
		t.Errorf("inspect: %+v, %v", rep, err)
	}

	f.writeFail = strava.ErrSessionExpired
	if err := c.CheckSession(ctx); !errors.Is(err, jobs.ErrSessionExpired) {
		t.Errorf("expired: %v", err)
	}
}

func TestLostPhotoAnswerIsNotRetried(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	t.Cleanup(srv.Close)
	c, err := gatewayclient.New(srv.URL, "t")
	if err != nil {
		t.Fatal(err)
	}
	err = c.UploadPhoto(context.Background(), "7", "x.png", []byte("png"))
	var p interface{ Permanent() bool }
	if !errors.As(err, &p) || !p.Permanent() {
		t.Errorf("err = %v, want permanent", err)
	}
}
