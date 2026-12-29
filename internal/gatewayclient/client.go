// Package gatewayclient is how Glucava reaches Strava: through the gateway's
// HTTP API. It implements the interfaces of the job pipeline, the poller, the
// canary and the web UI.
package gatewayclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MrCodeEU/glucava/internal/canary"
	"github.com/MrCodeEU/glucava/internal/chartimg"
	"github.com/MrCodeEU/glucava/internal/jobs"
)

// timeout is longer than the gateway's own limit on a write, so that the
// answer to a slow one is not lost.
const timeout = 6 * time.Minute

// Client talks to one gateway.
type Client struct {
	base, token string
	http        *http.Client
}

var (
	_ jobs.Writer          = (*Client)(nil)
	_ jobs.PhotoWriter     = (*Client)(nil)
	_ jobs.HRSource        = (*Client)(nil)
	_ jobs.ElevationSource = (*Client)(nil)
	_ canary.Inspector     = (*Client)(nil)
)

// New returns a client for the gateway at base, using a write token.
func New(base, token string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("gateway: %q is not an http(s) address", base)
	}
	if token == "" {
		return nil, errors.New("gateway: no token")
	}
	return &Client{base: strings.TrimRight(base, "/") + "/api/v3", token: token,
		// A redirect would carry the token somewhere else.
		http: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}, nil
}

// apiError is a refusal from the gateway.
type apiError struct {
	status    int
	message   string
	permanent bool
}

func (e *apiError) Error() string   { return fmt.Sprintf("gateway: %s (HTTP %d)", e.message, e.status) }
func (e *apiError) Permanent() bool { return e.permanent }

// Is maps the gateway's answers to the pipeline's errors.
func (e *apiError) Is(target error) bool {
	return target == jobs.ErrSessionExpired && e.status == http.StatusServiceUnavailable ||
		target == jobs.ErrActivityNotFound && e.status == http.StatusNotFound
}

func status(err error) int {
	var e *apiError
	if errors.As(err, &e) {
		return e.status
	}
	return 0
}

// call sends one request and decodes the answer into out, if given.
func (c *Client) call(ctx context.Context, method, path, contentType string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("gateway: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		var f struct {
			Message   string `json:"message"`
			Permanent bool   `json:"permanent"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&f)
		if res.StatusCode == http.StatusUnauthorized {
			f.Message = "the gateway rejects the token"
		}
		return &apiError{res.StatusCode, f.Message, f.Permanent}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("gateway: unreadable answer: %w", err)
	}
	return nil
}

var digits = regexp.MustCompile(`^\d+$`)

func activityPath(id, suffix string) (string, error) {
	if !digits.MatchString(id) {
		return "", fmt.Errorf("gateway: invalid activity id %q", id)
	}
	return "/activities/" + id + suffix, nil
}

// UpdateDescription implements jobs.Writer. The text is read live, and written
// only if it has not changed in between; merge may therefore run twice.
func (c *Client) UpdateDescription(ctx context.Context, id string, merge func(string) string) error {
	read, err := activityPath(id, "/description")
	if err != nil {
		return err
	}
	write, _ := activityPath(id, "")
	for attempt := 1; ; attempt++ {
		var cur struct {
			Description string `json:"description"`
		}
		if err := c.call(ctx, http.MethodGet, read, "", nil, &cur); err != nil {
			return err
		}
		want := merge(cur.Description)
		if want == cur.Description {
			return nil
		}
		body, err := json.Marshal(map[string]string{"description": want, "expected_description": cur.Description})
		if err != nil {
			return err
		}
		err = c.call(ctx, http.MethodPut, write, "application/json", body, nil)
		if status(err) != http.StatusConflict || attempt == 2 {
			return err
		}
	}
}

// sentPhoto marks a failure after which the photo may be on Strava already, so
// that the queue does not send it again.
type sentPhoto struct{ error }

func (sentPhoto) Permanent() bool { return true }
func (e sentPhoto) Unwrap() error { return e.error }

// UploadPhoto implements jobs.PhotoWriter.
func (c *Client) UploadPhoto(ctx context.Context, id, _ string, png []byte) error {
	path, err := activityPath(id, "/photos")
	if err != nil {
		return err
	}
	err = c.call(ctx, http.MethodPost, path, "image/png", png, nil)
	var refused *apiError
	if err == nil || errors.As(err, &refused) {
		return err // the gateway says itself whether a retry is safe
	}
	return sentPhoto{fmt.Errorf("%w; check the activity on Strava before trying again", err)}
}

type summary struct {
	ID        string    `json:"id_str"`
	Name      string    `json:"name"`
	Sport     string    `json:"sport_type"`
	Start     time.Time `json:"start_date"`
	Elapsed   int       `json:"elapsed_time"`
	Distance  float64   `json:"distance"`
	Elevation float64   `json:"total_elevation_gain"`
}

func (s summary) job() jobs.Activity {
	return jobs.Activity{StravaID: s.ID, Name: s.Name, Sport: s.Sport, Start: s.Start.UTC(),
		Duration: time.Duration(s.Elapsed) * time.Second, Distance: s.Distance, ElevationGain: s.Elevation,
		Status: jobs.StatusPending}
}

func (c *Client) sync(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/sync", "", nil, nil)
}

// ListRecent implements poll.Lister: it asks the gateway to look for new
// activities and returns the newest ones.
func (c *Client) ListRecent(ctx context.Context, limit int) ([]jobs.Activity, error) {
	if err := c.sync(ctx); err != nil {
		return nil, err
	}
	var list []summary
	if err := c.call(ctx, http.MethodGet, "/athlete/activities?per_page="+strconv.Itoa(limit), "", nil, &list); err != nil {
		return nil, err
	}
	var out []jobs.Activity
	for _, s := range list {
		if digits.MatchString(s.ID) && s.Elapsed > 0 {
			out = append(out, s.job())
		}
	}
	return out, nil
}

// FindActivity looks up one activity; nil means there is none with this id.
func (c *Client) FindActivity(ctx context.Context, id string) (*jobs.Activity, error) {
	path, err := activityPath(id, "")
	if err != nil {
		return nil, err
	}
	var s summary
	err = c.call(ctx, http.MethodGet, path, "", nil, &s)
	if status(err) == http.StatusNotFound { // perhaps not synced yet
		if err := c.sync(ctx); err != nil {
			return nil, err
		}
		err = c.call(ctx, http.MethodGet, path, "", nil, &s)
	}
	if status(err) == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a := s.job()
	return &a, nil
}

// CheckSession implements web.SessionChecker.
func (c *Client) CheckSession(ctx context.Context) error {
	return c.call(ctx, http.MethodGet, "/session", "", nil, nil)
}

// Inspect implements canary.Inspector.
func (c *Client) Inspect(ctx context.Context, id string) (*canary.Report, error) {
	path, err := activityPath(id, "/check")
	if err != nil {
		return nil, err
	}
	var r struct {
		LoggedIn   bool `json:"logged_in"`
		NotFound   bool `json:"not_found"`
		FieldFound bool `json:"description_field"`
		SaveFound  bool `json:"save"`
	}
	if err := c.call(ctx, http.MethodGet, path, "", nil, &r); err != nil {
		return nil, err
	}
	return &canary.Report{LoggedIn: r.LoggedIn, NotFound: r.NotFound, FieldFound: r.FieldFound, SaveFound: r.SaveFound}, nil
}

// maxPoints bounds what is kept per activity: Strava serves about one reading
// per second, far more than a chart or the database needs.
const maxPoints = 300

type point struct {
	at    time.Time
	value float64
}

// stream returns one stream of an activity with its times, thinned to at most
// maxPoints by averaging. An activity without it gives no points.
func (c *Client) stream(ctx context.Context, id string, start time.Time, kind string, keep func(float64) bool) ([]point, error) {
	refresh, err := activityPath(id, "/refresh")
	if err != nil {
		return nil, err
	}
	if err := c.call(ctx, http.MethodPost, refresh, "", nil, nil); err != nil {
		return nil, err
	}
	path, _ := activityPath(id, "/streams?key_by_type=true&keys=time,"+kind)
	var streams map[string]struct {
		Data json.RawMessage `json:"data"`
	}
	err = c.call(ctx, http.MethodGet, path, "", nil, &streams)
	if status(err) == http.StatusNotFound {
		return nil, nil // no streams: a manual activity, say
	}
	if err != nil {
		return nil, err
	}
	var times, values []float64
	for data, into := range map[string]*[]float64{"time": &times, kind: &values} {
		if raw := streams[data].Data; raw != nil {
			if err := json.Unmarshal(raw, into); err != nil {
				return nil, fmt.Errorf("gateway: %s stream: %w", data, err)
			}
		}
	}
	var pts []point
	for i := range min(len(times), len(values)) {
		if keep == nil || keep(values[i]) {
			pts = append(pts, point{start.Add(time.Duration(times[i] * float64(time.Second))), values[i]})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].at.Before(pts[j].at) })
	return thin(pts, maxPoints), nil
}

// thin averages pts down to at most limit points, in equal-sized runs.
func thin(pts []point, limit int) []point {
	if len(pts) <= limit {
		return pts
	}
	size := int(math.Ceil(float64(len(pts)) / float64(limit)))
	var out []point
	for i := 0; i < len(pts); i += size {
		end := min(i+size, len(pts))
		var sum float64
		var ts int64
		for _, p := range pts[i:end] {
			sum += p.value
			ts += p.at.UnixNano() / int64(end-i)
		}
		out = append(out, point{time.Unix(0, ts), math.Round(sum/float64(end-i)*10) / 10})
	}
	return out
}

// HeartRate implements jobs.HRSource. Implausible readings are dropped.
func (c *Client) HeartRate(ctx context.Context, id string, start time.Time) ([]chartimg.HRPoint, error) {
	pts, err := c.stream(ctx, id, start, "heartrate", func(v float64) bool { return v >= 30 && v <= 250 })
	var out []chartimg.HRPoint
	for _, p := range pts {
		out = append(out, chartimg.HRPoint{Time: p.at, BPM: p.value})
	}
	return out, err
}

// Elevation implements jobs.ElevationSource.
func (c *Client) Elevation(ctx context.Context, id string, start time.Time) ([]chartimg.ElevPoint, error) {
	pts, err := c.stream(ctx, id, start, "altitude", nil)
	var out []chartimg.ElevPoint
	for _, p := range pts {
		out = append(out, chartimg.ElevPoint{Time: p.at, Meters: p.value})
	}
	return out, err
}
