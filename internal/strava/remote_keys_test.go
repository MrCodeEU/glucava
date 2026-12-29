package strava

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Editing keys do nothing in Chrome unless they carry a key code, so a typo in
// the sign-in browser could not be corrected.
func TestRemoteSessionEditingKeys(t *testing.T) {
	path := chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<form action="/sent"><input id="a" name="a"><input id="b" name="b"><button>go</button></form>`)
	}))
	defer srv.Close()
	w := NewWriter(Config{BaseURL: srv.URL, ChromePath: path, NoSandbox: true})
	s, err := w.StartRemote(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	eval := func(js string) string {
		t.Helper()
		v, err := chromedp.Run(s.ctx, chromedp.Evaluate[string](js))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for deadline := time.Now().Add(15 * time.Second); eval(`(document.querySelector("#a")?.focus(), String(document.activeElement?.id))`) != "a"; {
		if time.Now().After(deadline) {
			t.Fatal("the form never appeared: " + eval(`location.href + " " + document.body.innerHTML`))
		}
		time.Sleep(100 * time.Millisecond)
	}
	press := func(key, code string, mod int64) {
		t.Helper()
		for _, typ := range []string{"keydown", "keyup"} {
			if err := s.Dispatch(RemoteInput{Type: typ, Key: key, Code: code, Modifiers: mod}); err != nil {
				t.Fatal(err)
			}
		}
	}
	expect := func(step, want string) {
		t.Helper()
		if got := eval(`document.querySelector("#a").value`); got != want {
			t.Fatalf("%s: field holds %q, want %q", step, got, want)
		}
	}
	for _, k := range []string{"a", "b", "c", "."} {
		press(k, "", 0)
	}
	expect("typing", "abc.")
	press("Backspace", "Backspace", 0)
	expect("Backspace", "abc")
	press("ArrowLeft", "ArrowLeft", 0)
	press("Delete", "Delete", 0)
	expect("ArrowLeft and Delete", "ab")
	press("Home", "Home", 0)
	press("x", "KeyX", 0)
	expect("Home", "xab")
	press("a", "KeyA", modCtrl)
	press("z", "KeyZ", 0)
	expect("Ctrl+A", "z")
	press("@", "KeyQ", modCtrl|modAlt) // AltGr, as Windows reports it
	expect("AltGr", "z@")
	press("Tab", "Tab", 0)
	if got := eval(`document.activeElement.id`); got != "b" {
		t.Fatalf("Tab: focus on %q", got)
	}
	press("Enter", "Enter", 0)
	for deadline := time.Now().Add(10 * time.Second); eval(`location.pathname`) != "/sent"; {
		if time.Now().After(deadline) {
			t.Fatal("Enter did not submit the form")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
