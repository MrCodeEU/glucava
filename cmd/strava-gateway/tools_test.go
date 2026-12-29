package main

import (
	"testing"

	"github.com/MrCodeEU/glucava/internal/strava"
)

func TestSelectors(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "GATEWAY_STRAVA_SELECTOR_SAVE" {
				return v
			}
			return ""
		}
	}
	got, err := selectors(env(`["button.save"]`))
	if err != nil || got.Save[0] != "button.save" || len(got.Save) != len(strava.DefaultSelectors.Save)+1 {
		t.Fatalf("got %v, %v", got.Save, err)
	}
	if strava.DefaultSelectors.Save[0] == "button.save" {
		t.Error("override leaked into the shared defaults")
	}
	for _, bad := range []string{"button.save", `[" "]`} {
		if _, err := selectors(env(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
