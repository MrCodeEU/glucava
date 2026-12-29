package gateway

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	read, err := store.NewToken(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	write, err := store.NewToken(ctx, true)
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

func TestAdminAuthAndOrigin(t *testing.T) {
	srv := httptest.NewServer(Admin("a-long-password", nil, nil, nil))
	t.Cleanup(srv.Close)
	auth := func(pw string, extra ...string) http.Header {
		r := &http.Request{Header: http.Header{}}
		r.SetBasicAuth("x", pw)
		if len(extra) == 2 {
			r.Header.Set(extra[0], extra[1])
		}
		return r.Header
	}
	if got := request(t, "GET", srv.URL+"/admin/", "", http.Header{}); got != http.StatusUnauthorized {
		t.Errorf("no password: %d", got)
	}
	if got := request(t, "GET", srv.URL+"/admin/", "", auth("wrong")); got != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", got)
	}
	if got := request(t, "GET", srv.URL+"/admin/", "", auth("a-long-password")); got != http.StatusOK {
		t.Errorf("page: %d", got)
	}
	cross := auth("a-long-password", "Sec-Fetch-Site", "cross-site")
	if got := request(t, "POST", srv.URL+"/admin/remote/start", "", cross); got != http.StatusForbidden {
		t.Errorf("cross-site post: %d", got)
	}
}

func TestAdminStopsGuessing(t *testing.T) {
	a := &admin{password: sha256.Sum256([]byte("a-long-password"))}
	for range clientFailures {
		if ok, blocked := a.check("a", "wrong"); ok || blocked {
			t.Fatalf("ok %v, blocked %v", ok, blocked)
		}
	}
	// Once blocked, even the right password is not looked at.
	if ok, blocked := a.check("a", "a-long-password"); ok || !blocked {
		t.Errorf("after too many failures: ok %v, blocked %v", ok, blocked)
	}
	if ok, _ := a.check("b", "a-long-password"); !ok {
		t.Error("another address must still get in")
	}
	for i := range totalFailures {
		a.check(fmt.Sprint("c", i), "wrong")
	}
	if _, blocked := a.check("d", "a-long-password"); !blocked {
		t.Error("the total limit did not apply")
	}
	if ok, _ := a.check("b", "a-long-password"); !ok {
		t.Error("an address that signed in before must not be locked out by others")
	}
	a.since = time.Now().Add(-failureWindow - time.Second)
	if ok, _ := a.check("a", "a-long-password"); !ok {
		t.Error("the limit must end with the window")
	}
}
