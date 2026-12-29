package strava

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// LogPage returns one page of the training log (newest first) as the raw
// entries, plus the total number of activities Strava reports.
func (w *Writer) LogPage(ctx context.Context, page, perPage int) (models []json.RawMessage, total int, err error) {
	err = w.withBrowser(ctx, func(ctx context.Context) error {
		loc, err := w.navigate(ctx, w.cfg.BaseURL+"/dashboard")
		if err != nil {
			return err
		}
		if isLoginURL(loc) {
			return ErrSessionExpired
		}
		raw, err := w.fetchActivitiesJSON(ctx, perPage, page)
		if err != nil {
			return err
		}
		var doc struct {
			Models []json.RawMessage `json:"models"`
			Total  int               `json:"total"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("strava: decode activity list: %w", err)
		}
		models, total = doc.Models, doc.Total
		return w.exportCookies(ctx)
	})
	return models, total, err
}

// Detail is what an activity's page and stream endpoint add to its log entry.
type Detail struct {
	// Streams maps a stream type to its JSON array, at full resolution. It is
	// empty for an activity without recorded data.
	Streams map[string]json.RawMessage `json:"-"`

	// The fields below are nil or zero when the page did not provide them.
	AthleteID     int64  `json:"athlete_id,omitempty"`
	AthleteName   string `json:"athlete_name,omitempty"`
	AthleteAvatar string `json:"athlete_avatar,omitempty"`
	Kudos         *int   `json:"kudos,omitempty"`
	Comments      *int   `json:"comments,omitempty"`
	Photos        *int   `json:"photos,omitempty"`
}

const detailJS = `(function(){
  const props=n=>{const e=document.querySelector('[data-react-class="'+n+'"]');
    try{return JSON.parse(e.getAttribute('data-react-props'))}catch(_){return {}}};
  const k=props('ADPKudosAndComments'), m=props('MediaThumbnailList');
  return JSON.stringify({athlete_id:Number(k.ownerAthleteId)||0, athlete_name:k.ownerName||'',
    athlete_avatar:k.ownerAvatarUrl||'', kudos:k.kudosCount, comments:k.commentsCount,
    photos:Array.isArray(m.items)?m.items.length:undefined})})()`

// Detail opens an activity and reads its page data and all its streams.
func (w *Writer) Detail(ctx context.Context, stravaID string) (*Detail, error) {
	if !idRe.MatchString(stravaID) {
		return nil, fmt.Errorf("strava: invalid activity id %q", stravaID)
	}
	d := &Detail{}
	err := w.withBrowser(ctx, func(ctx context.Context) error {
		loc, err := w.navigate(ctx, w.cfg.BaseURL+"/activities/"+stravaID)
		if err != nil {
			return err
		}
		if isLoginURL(loc) {
			return ErrSessionExpired
		}
		if !strings.Contains(loc, "/activities/"+stravaID) {
			return ErrActivityNotFound
		}
		page, err := evalString(ctx, detailJS)
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(page), d); err != nil {
			return fmt.Errorf("strava: activity page data: %w", err)
		}
		q := url.Values{"stream_types[]": streamTypes}
		status, _, _, body, err := w.fetchRaw(ctx, "/activities/"+stravaID+"/streams?"+q.Encode())
		if err != nil {
			return err
		}
		switch {
		case status == 401 || status == 403:
			return ErrSessionExpired
		case status == 429:
			return fmt.Errorf("streams: %w", ErrRateLimited)
		case status == 404 || status == 204: // no streams: a manual activity, say
		case status != 200:
			return fmt.Errorf("strava: streams answered %d", status)
		default:
			if err := json.Unmarshal([]byte(body), &d.Streams); err != nil {
				return fmt.Errorf("strava: streams are not the expected JSON: %w", err)
			}
		}
		return w.exportCookies(ctx)
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}
