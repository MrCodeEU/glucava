package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MrCodeEU/glucava/internal/strava"
)

type fakeWriter struct {
	text   string
	photos int
}

func (f *fakeWriter) Description(context.Context, string) (string, error) { return f.text, nil }

func (f *fakeWriter) UpdateDescription(_ context.Context, _ string, merge func(string) string) error {
	f.text = merge(f.text)
	return nil
}

func (f *fakeWriter) UploadPhoto(context.Context, string, string, []byte) error {
	f.photos++
	return nil
}

func (f *fakeWriter) Inspect(context.Context, string, bool) (*strava.Report, error) {
	return &strava.Report{LoggedIn: true, DescriptionSelector: "textarea", SaveMethod: "form"}, nil
}

func (f *fakeWriter) CheckSession(context.Context) error { return nil }

func request(t *testing.T, method, url, body string, header http.Header) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = header
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestWrites(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	w := &fakeWriter{text: "mine"}
	srv := httptest.NewServer(Handler(store, Options{Writer: w}))
	t.Cleanup(srv.Close)
	read, err := store.CreateToken(ctx, "r", false)
	if err != nil {
		t.Fatal(err)
	}
	write, err := store.CreateToken(ctx, "w", true)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, tok, body string) int {
		return request(t, method, srv.URL+"/api/v3/activities/5"+path, body, http.Header{"Authorization": {"Bearer " + tok}})
	}
	change := `{"description":"mine and more","expected_description":"mine"}`
	if got := do("PUT", "", read, change); got != http.StatusUnauthorized || w.text != "mine" {
		t.Errorf("read token wrote: %d %q", got, w.text)
	}
	if got := do("PUT", "", write, `{"description":"blind"}`); got != http.StatusBadRequest || w.text != "mine" {
		t.Errorf("blind write: %d %q", got, w.text)
	}
	if got := do("PUT", "", write, change); got != http.StatusOK || w.text != "mine and more" {
		t.Errorf("write: %d %q", got, w.text)
	}
	if got := do("PUT", "", write, change); got != http.StatusConflict || w.text != "mine and more" {
		t.Errorf("stale write: %d %q", got, w.text)
	}
	if got := do("GET", "/description", write, ""); got != http.StatusOK {
		t.Errorf("live read: %d", got)
	}
	if got := do("POST", "/photos", write, "not a png"); got != http.StatusBadRequest || w.photos != 0 {
		t.Errorf("bad photo: %d", got)
	}
	if got := do("POST", "/photos", write, "\x89PNG\r\n\x1a\nxx"); got != http.StatusCreated || w.photos != 1 {
		t.Errorf("photo: %d", got)
	}
}
