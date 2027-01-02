// Package look is what Glucava's and the gateway's web pages share: the
// typeface and the landscape drawing. It knows nothing about glucose.
package look

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed fonts
var fontFS embed.FS

// Fonts serves the bundled Barlow files (SIL OFL, see fonts/OFL.txt). Mount it
// at "GET /static/fonts/".
func Fonts() http.Handler {
	sub, _ := fs.Sub(fontFS, "fonts")
	files := http.FileServerFS(sub)
	return http.StripPrefix("/static/fonts/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		files.ServeHTTP(w, r)
	}))
}
