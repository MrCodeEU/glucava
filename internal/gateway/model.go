package gateway

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/MrCodeEU/glucava/internal/strava"
)

// entry is a training log model in usable form.
type entry struct {
	strava.Activity
	id          int64
	moving      int
	local       time.Time // wall clock, expressed as UTC, as Strava does
	description string
	visibility  string
	bikeID      int64
	shoeID      int64

	trainer, commute, private, flagged bool
}

// parseLog reads one training log model. ok is false for entries without a
// usable id, start or duration.
func parseLog(raw json.RawMessage) (entry, bool) {
	list, err := strava.ParseTrainingActivities([]byte(`{"models":[`+string(raw)+`]}`), time.Local)
	if err != nil || len(list) != 1 {
		return entry{}, false
	}
	var m struct {
		Description *string     `json:"description"`
		Visibility  string      `json:"visibility"`
		Trainer     bool        `json:"trainer"`
		Commute     bool        `json:"commute"`
		Private     bool        `json:"private"`
		Flagged     bool        `json:"flagged"`
		BikeID      json.Number `json:"bike_id"`
		ShoeID      json.Number `json:"athlete_gear_id"`
		Moving      float64     `json:"moving_time_raw"`
		LocalRaw    int64       `json:"start_date_local_raw"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return entry{}, false
	}
	e := entry{Activity: list[0], moving: int(m.Moving), visibility: m.Visibility,
		trainer: m.Trainer, commute: m.Commute, private: m.Private, flagged: m.Flagged}
	if e.id, err = strconv.ParseInt(e.StravaID, 10, 64); err != nil {
		return entry{}, false
	}
	if m.Description != nil {
		e.description = *m.Description
	}
	if e.moving <= 0 {
		e.moving = int(e.Duration / time.Second)
	}
	e.local = e.Start.In(time.Local)
	if m.LocalRaw > 0 {
		e.local = time.Unix(m.LocalRaw, 0).UTC()
	}
	e.bikeID, _ = m.BikeID.Int64()
	e.shoeID, _ = m.ShoeID.Int64()
	return e, true
}

const localLayout = "2006-01-02T15:04:05Z"

// activityJSON renders a stored activity like Strava's SummaryActivity, or its
// DetailedActivity when detailed is set. Fields with no known value are left out.
func activityJSON(r Record, detailed bool) (map[string]any, bool) {
	e, ok := parseLog(r.Log)
	if !ok {
		return nil, false
	}
	out := map[string]any{
		"resource_state": 2, "id": e.id, "id_str": e.StravaID, "name": e.Name,
		"sport_type": e.Sport, "type": e.Sport,
		"start_date":       e.Start.UTC().Format(time.RFC3339),
		"start_date_local": e.local.Format(localLayout),
		"elapsed_time":     int(e.Duration / time.Second), "moving_time": e.moving,
		"distance": e.Distance, "total_elevation_gain": e.ElevationGain,
		"trainer": e.trainer, "commute": e.commute, "private": e.private, "flagged": e.flagged,
		"visibility": e.visibility, "gear_id": nil, "has_heartrate": false,
	}
	if e.moving > 0 {
		out["average_speed"] = e.Distance / float64(e.moving)
	}
	// Strava prefixes bike ids with b and shoe ids with g.
	switch {
	case e.bikeID > 0:
		out["gear_id"] = "b" + strconv.FormatInt(e.bikeID, 10)
	case e.shoeID > 0:
		out["gear_id"] = "g" + strconv.FormatInt(e.shoeID, 10)
	}
	if detailed {
		out["resource_state"] = 3
		out["description"] = e.description
	}
	d := r.Detail
	if d == nil {
		return out, true
	}
	if d.AthleteID > 0 {
		out["athlete"] = map[string]any{"id": d.AthleteID, "resource_state": 1}
	}
	set := func(k string, v *int) {
		if v != nil {
			out[k] = *v
		}
	}
	set("kudos_count", d.Kudos)
	set("comment_count", d.Comments)
	set("total_photo_count", d.Photos)

	x := d.Derived
	for k, v := range map[string]*float64{
		"max_speed": x.MaxSpeed, "elev_high": x.ElevHigh, "elev_low": x.ElevLow,
		"average_heartrate": x.AverageHeartrate, "max_heartrate": x.MaxHeartrate,
		"average_watts": x.AverageWatts, "max_watts": x.MaxWatts, "average_cadence": x.AverageCadence,
	} {
		if v != nil {
			out[k] = *v
		}
	}
	out["has_heartrate"] = x.AverageHeartrate != nil
	if x.StartLatlng != nil {
		out["start_latlng"], out["end_latlng"] = x.StartLatlng, x.EndLatlng
		m := map[string]any{"id": "a" + e.StravaID, "summary_polyline": x.SummaryPolyline}
		if detailed {
			m["polyline"] = x.Polyline
		}
		out["map"] = m
	}
	return out, true
}
