package strava_test

import (
	"go/build"
	"strings"
	"testing"
)

// This package is going to move out with the gateway, so it must not depend on
// anything else in Glucava.
func TestStandsAlone(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range append(pkg.Imports, pkg.TestImports...) {
		if strings.HasPrefix(imp, "github.com/MrCodeEU/glucava/") {
			t.Errorf("internal/strava imports %s", imp)
		}
	}
}
