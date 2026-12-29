package strava

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"

	"github.com/chromedp/chromedp"
)

// streamTypes are all stream types of the official API.
var streamTypes = []string{"time", "distance", "latlng", "altitude", "velocity_smooth", "heartrate", "cadence", "watts", "temp", "moving", "grade_smooth"}

// pageShapeJS collects the data a page embeds for its React components and the
// labels of the figures it shows.
const pageShapeJS = `(async function(){
  await new Promise(r=>setTimeout(r,4000)); // client-rendered parts
  const react=[...document.querySelectorAll('[data-react-class]')].map(e=>{
    let p=null; try{p=JSON.parse(e.getAttribute('data-react-props'))}catch(_){}
    return {name:e.getAttribute('data-react-class'),props:p}});
  const uniq=a=>[...new Set(a)];
  const labels=uniq([...document.querySelectorAll('.label,.stat-subtext,th,label,.more-stats td:first-child,nav a[href*="/activities/"]')]
    .map(e=>e.textContent.replace(/\s+/g,' ').trim()).filter(t=>t&&t.length<40&&!/\d/.test(t)));
  const fields=uniq([...document.querySelectorAll('input:not([type=hidden]):not([type=password]),select,textarea')]
    .map(e=>e.name||e.id).filter(Boolean));
  const html=document.documentElement.outerHTML;
  const has={};
  for (const [k,re] of Object.entries({calories:/Kalorien|Calories/i,device:/class="device/,gear:/gear-name|class="gear/,
    laps:/[Ll]aps|Runden/,segments:/segmentEfforts|segment_efforts|segments-list/,zones:/heart_rate_zones|hr_zones|Herzfrequenzzonen|zones\[/,
    splits:/splits|Zwischenzeiten/,weight:/weight|Gewicht/i,ftp:/\bftp\b/i})) has[k]=re.test(html);
  const vars=uniq((html.match(/pageView\.[A-Za-z_]+\(\)\.[A-Za-z_]+|var [A-Za-z_]*(?:Data|Efforts|Laps|Splits|Zones)\b/g)||[]));
  return JSON.stringify({path:location.pathname.replace(/\d+/g,'N'),react:react,labels:labels,fields:fields,has:has,vars:vars})})()`

// Probe is a read-only dry run for docs/STRAVA_API_COVERAGE.md: it reports the
// shape (key names and array lengths, not values) of what the web session
// serves for one activity and for the athlete's own pages. An empty stravaID
// means the newest activity.
func (w *Writer) Probe(ctx context.Context, stravaID string, out io.Writer) error {
	if stravaID != "" && !idRe.MatchString(stravaID) {
		return fmt.Errorf("strava: invalid activity id %q", stravaID)
	}
	return w.withBrowser(ctx, func(ctx context.Context) error {
		loc, err := w.navigate(ctx, w.cfg.BaseURL+"/dashboard")
		if err != nil {
			return err
		}
		if isLoginURL(loc) {
			return ErrSessionExpired
		}
		list, err := w.fetchActivitiesJSON(ctx, 1, 1)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "## training_activities\n%s\n", shapeOf(string(list)))
		if stravaID == "" {
			acts, err := ParseTrainingActivities(list, w.cfg.Location)
			if err != nil {
				return err
			}
			if len(acts) == 0 {
				return fmt.Errorf("strava: no activity to probe")
			}
			stravaID = acts[0].StravaID
		}

		pages := []string{"/activities/" + stravaID, "/settings/profile", "/settings/performance", "/settings/gear", "/athlete/training", "/athlete/routes", "/athlete/segments/starred"}
		for _, p := range pages {
			w.pause()
			loc, err := w.navigate(ctx, w.cfg.BaseURL+p)
			if err != nil {
				return err
			}
			if isLoginURL(loc) {
				return ErrSessionExpired
			}
			raw, err := chromedp.Run(ctx, chromedp.Evaluate[string](pageShapeJS, chromedp.EvalAwaitPromise))
			if err != nil {
				return err
			}
			var page struct {
				React []struct {
					Name  string `json:"name"`
					Props any    `json:"props"`
				} `json:"react"`
				Labels []string        `json:"labels"`
				Path   string          `json:"path"`
				Fields []string        `json:"fields"`
				Has    map[string]bool `json:"has"`
				Vars   []string        `json:"vars"`
			}
			if err := json.Unmarshal([]byte(raw), &page); err != nil {
				return err
			}
			fmt.Fprintf(out, "\n## page %s -> %s\nlabels: %q\nfields: %q\nmentions: %v\nvars: %q\n", p, page.Path, page.Labels, page.Fields, page.Has, page.Vars)
			for _, r := range page.React {
				fmt.Fprintf(out, "react %s %s\n", r.Name, describe(r.Props, 0))
			}
			// Streams are fetched from the activity page, like the real UI does.
			if p == pages[0] {
				q := url.Values{"stream_types[]": streamTypes}
				a, err := w.fetchProbe(ctx, "/activities/"+stravaID+"/streams?"+q.Encode())
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "streams: status %d, %d bytes\n%s\n", a.Status, a.Bytes, a.Shape)
				// Only status, type and size: an export is full of GPS points.
				for _, e := range []string{"export_gpx", "export_original"} {
					w.pause()
					a, err := w.fetchProbe(ctx, "/activities/"+stravaID+"/"+e)
					if err != nil {
						return err
					}
					fmt.Fprintf(out, "%s: status %d (%s), %s, %d bytes\n", e, a.Status, a.Type, a.ContentType, a.Bytes)
				}
			}
		}
		return w.exportCookies(ctx)
	})
}
