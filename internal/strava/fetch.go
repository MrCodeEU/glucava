package strava

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/chromedp/chromedp"
)

// attempt is what one address answered.
type attempt struct {
	Status      int
	Type        string // response type: "basic", "opaqueredirect", ...
	ContentType string
	Bytes       int
	Shape       string // JSON: keys with array lengths; otherwise a short start of the body
}

// fetchRaw fetches path from the page's origin with the session's cookies.
func (w *Writer) fetchRaw(ctx context.Context, path string) (status int, respType, contentType, body string, err error) {
	js := `fetch(` + jsStr(path) + `,{credentials:'include',redirect:'manual',
	  headers:{'X-Requested-With':'XMLHttpRequest','Accept':'application/json, text/plain, */*'}})
	  .then(r=>r.text().then(t=>JSON.stringify({type:r.type,status:r.status,ct:r.headers.get('content-type')||'',body:t.slice(0,32000000)})))`
	res, err := chromedp.Run(ctx, chromedp.Evaluate[string](js, chromedp.EvalAwaitPromise))
	if err != nil {
		return 0, "", "", "", fmt.Errorf("strava: fetch %s: %w", path, err)
	}
	var r struct {
		Type   string `json:"type"`
		Status int    `json:"status"`
		CT     string `json:"ct"`
		Body   string `json:"body"`
	}
	if err := json.Unmarshal([]byte(res), &r); err != nil {
		return 0, "", "", "", err
	}
	return r.Status, r.Type, r.CT, r.Body, nil
}

func (w *Writer) fetchProbe(ctx context.Context, path string) (attempt, error) {
	status, typ, ct, body, err := w.fetchRaw(ctx, path)
	if err != nil {
		return attempt{}, err
	}
	return attempt{Status: status, Type: typ, ContentType: ct, Bytes: len(body), Shape: shapeOf(body)}, nil
}

// shapeOf describes a response without printing the activity's data: for
// JSON, its keys and array lengths; otherwise the first characters.
func shapeOf(body string) string {
	var v any
	if json.Unmarshal([]byte(body), &v) == nil {
		return "json " + describe(v, 0)
	}
	s := strings.Join(strings.Fields(body), " ")
	if len(s) > 160 {
		s = s[:160]
	}
	return "text: " + s
}

func describe(v any, depth int) string {
	switch x := v.(type) {
	case map[string]any:
		if depth > 2 {
			return "{...}"
		}
		parts := make([]string, 0, len(x))
		for k, e := range x {
			parts = append(parts, k+":"+describe(e, depth+1))
		}
		return "{" + strings.Join(sortStrings(parts), ", ") + "}"
	case []any:
		if len(x) == 0 {
			return "[0]"
		}
		return fmt.Sprintf("[%d of %s]", len(x), describe(x[0], depth+1))
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "bool"
	default:
		return "null"
	}
}

func sortStrings(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	return s
}
