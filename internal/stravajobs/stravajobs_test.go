package stravajobs

import (
	"errors"
	"fmt"
	"go/build"
	"strings"
	"testing"

	"github.com/MrCodeEU/glucava/internal/jobs"
	"github.com/MrCodeEU/glucava/internal/strava"
)

func TestMapErr(t *testing.T) {
	for from, to := range map[error]error{
		strava.ErrSessionExpired:   jobs.ErrSessionExpired,
		strava.ErrActivityNotFound: jobs.ErrActivityNotFound,
	} {
		got := mapErr(fmt.Errorf("wrapped: %w", from))
		if !errors.Is(got, to) || !errors.Is(got, from) {
			t.Errorf("%v: does not match both sentinels", got)
		}
		if want := "wrapped: " + to.Error(); got.Error() != want {
			t.Errorf("message = %q, want %q", got.Error(), want)
		}
	}
	other := errors.New("other")
	if mapErr(other) != other || mapErr(nil) != nil {
		t.Error("unrelated errors must pass through")
	}
}

// The Strava package is going to move into the gateway, so it must not depend
// on anything else in Glucava.
func TestStravaStandsAlone(t *testing.T) {
	pkg, err := build.ImportDir("../strava", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range append(pkg.Imports, pkg.TestImports...) {
		if strings.HasPrefix(imp, "github.com/MrCodeEU/glucava/") {
			t.Errorf("internal/strava imports %s", imp)
		}
	}
}
