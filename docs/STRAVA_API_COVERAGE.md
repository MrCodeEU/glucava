# Strava API coverage matrix

How much of the [official Strava API v3](https://developers.strava.com/docs/reference/)
Glucava could serve from data read through the signed-in web session.

Endpoint and field names come from Strava's published Swagger spec. **Only rows
marked "Verified" have been seen in a real web response** (probed 2026-12 with
`make strava-probe` against one GPS activity with heart rate, on a German-language
account). "Verified" means the key or file is served. Value formats and
vocabularies still need checking during implementation.

| Status | Meaning |
|---|---|
| Verified | Seen in a real response. |
| Derivable | Can be computed from verified or likely data. May differ from Strava's own number. |
| Likely | The web UI shows it, but the source has not been located. |
| Unknown | No evidence either way. |
| No | Not reachable through one athlete's web session, or pointless to emulate. |

## Summary

| Area | Outlook |
|---|---|
| Activity list (summary) | Good: nearly every useful field is served or derivable |
| Activity streams | 10 of 11 verified at full resolution. Only `temp` not seen |
| Original file and GPX export | Both download. A source for data the JSON lacks |
| Activity detail, laps, segments | The page shows them, the data source is not located yet. Splits are derivable |
| Athlete totals | Derivable after a full history sync |
| Profile, zones, gear | Weak: gear only as an HTML table, zones, weight and FTP not found |
| Kudos, comments | Counts verified, lists not |
| Uploads, webhooks, real OAuth | No |

## Endpoints

| Endpoint | Status | Source or note |
|---|---|---|
| `GET /athlete/activities` | Verified | `/athlete/training_activities?per_page&page`, with a `total` count. `before`/`after` filtering must be done from the synced database |
| `GET /activities/{id}` | Partial | List entry plus the activity page. No single JSON source |
| `GET /activities/{id}/streams` | Verified | `/activities/{id}/streams?stream_types[]=` |
| `GET /activities/{id}/laps` | Likely | The page has a laps tab. The original file should contain laps |
| `GET /activities/{id}/zones` | Derivable | Heart rate or power stream plus the athlete's zones |
| `GET /activities/{id}/comments` | Likely | Embedded in the activity page. The probed activity had none, so the item shape is unseen |
| `GET /activities/{id}/kudos` | Unknown | Only the count was found |
| `GET /athlete` | Partial | Id, name and avatar are embedded in the activity page. The settings pages expose little. The public profile page is not probed |
| `GET /athlete/zones` | Unknown | Not found on `/settings/performance` |
| `GET /athletes/{id}/stats` | Derivable | Sum over synced activities |
| `GET /gear/{id}` | Likely | `/settings/gear` renders shoes and bikes as an HTML table |
| `GET /athlete/clubs`, `GET /clubs/{id}` | Likely | |
| `GET /athletes/{id}/routes`, `GET /routes/{id}` | Unknown | `/athlete/routes` loads, no data source located |
| `GET /routes/{id}/export_gpx`, `export_tcx` | Likely | |
| `GET /routes/{id}/streams` | Unknown | |
| `GET /segments/{id}`, `/starred`, `/explore` | Likely for `/starred`, else Unknown | `/athlete/segments/starred` renders a table |
| `GET /segment_efforts`, `/{id}` | Unknown | The activity page holds segment efforts in script data (`pageView.segmentEfforts()`). Several of these need a subscription in the web UI too |
| `GET /segments/{id}/streams`, `/segment_efforts/{id}/streams` | Unknown | |
| `PUT /activities/{id}` | Partial | Description write works today. Other fields would need more UI automation |
| `PUT /athlete`, `PUT /segments/{id}/starred`, `POST /activities`, `POST /uploads`, `GET /uploads/{id}` | No | Out of scope: the goal is read access |

## Activity fields

`SummaryActivity`, served by the list endpoint and included in the detail.

| Field | Status | Source or note |
|---|---|---|
| `id`, `id_str` | Verified | `id`, `id_str` |
| `name` | Verified | `name` |
| `sport_type`, `type` | Verified | `sport_type`, `activity_type_display_name` (localised) |
| `start_date` | Verified | `start_time`, `start_date` |
| `start_date_local` | Verified | `start_date_local_raw` |
| `timezone` | Unknown | Could be approximated from the first GPS point |
| `elapsed_time`, `moving_time` | Verified | `elapsed_time_raw`, `moving_time_raw` |
| `distance` | Verified | `distance_raw` |
| `total_elevation_gain` | Verified | `elevation_gain_raw` |
| `trainer`, `commute`, `private`, `flagged` | Verified | Same names. `visibility` is served too |
| `gear_id` | Verified | `bike_id`, `athlete_gear_id` (null on the probed account). Needs mapping to Strava's `b…`/`g…` ids |
| `map`, `start_latlng`, `end_latlng` | Derivable | `latlng` stream; the list has `has_latlng` and `static_map` |
| `average_speed`, `max_speed` | Derivable | `distance / moving_time`, `velocity_smooth` |
| `elev_high`, `elev_low` | Derivable | `altitude` stream |
| `average_heartrate`, `max_heartrate`, `has_heartrate` | Derivable | `heartrate` stream. Returned by the real API but missing from the Swagger model |
| `average_watts`, `max_watts`, `weighted_average_watts`, `kilojoules` | Derivable | `watts` stream. It may be Strava's estimate |
| `device_watts` | Unknown | Original file would tell |
| `athlete` | Verified | Athlete id on the activity page |
| `kudos_count`, `comment_count`, `photo_count`, `total_photo_count` | Verified | Activity page. One page load per activity |
| `has_kudoed`, `achievement_count`, `athlete_count` | Unknown | |
| `manual`, `hide_from_home`, `workout_type`, `tags` | Unknown | The list has a `tags` object and the training log page filters by tag |
| `device_name` | Likely | Activity page or original file |
| `upload_id`, `upload_id_str`, `external_id` | Unknown | Low value |

`suffer_score` is also a key in the list (null on the probed activity).

Additional fields of `DetailedActivity`:

| Field | Status | Source or note |
|---|---|---|
| `description` | Verified | In the list response |
| `calories` | Likely | Activity page or original file |
| `splits_metric`, `splits_standard` | Derivable | `distance`, `time` and `altitude` streams |
| `laps` | Likely | See the laps endpoint |
| `segment_efforts`, `best_efforts` | Likely | Tabs on the activity page, data shape unseen |
| `photos` | Verified | Activity page, with URLs |
| `gear` | Likely | Gear page |
| `embed_token` | No | |

## Streams

| Stream | Status |
|---|---|
| `time`, `distance`, `latlng`, `altitude`, `velocity_smooth`, `heartrate`, `cadence`, `watts`, `moving`, `grade_smooth` | Verified |
| `temp` | Unknown: requested, not returned. The probed recording may have none |

The probed activity returned 4005 points per stream (about 260 kB of JSON).
Glucava currently thins stored streams to 300 points, so parity needs full
resolution storage.

## Exports

| Address | Status |
|---|---|
| `/activities/{id}/export_original` | Verified: 200, binary download. The format depends on the recording device and is not checked |
| `/activities/{id}/export_gpx` | Verified: 200, binary download |

## Other models

| Model | Fields | Status |
|---|---|---|
| `DetailedAthlete` | `id`, `firstname`, `lastname`, `profile`, `profile_medium` | Verified or Likely: activity page |
| | `city`, `state`, `country`, `sex`, `weight`, `ftp`, `measurement_preference`, `premium`, `follower_count`, other fields | Unknown |
| `ActivityStats` | `recent_*`, `ytd_*`, `all_*` totals for ride, run and swim; `biggest_ride_distance`, `biggest_climb_elevation_gain` | Derivable. `achievement_count` in the totals depends on the list response |
| `Zones` | `heart_rate`, `power` | Unknown |
| `DetailedGear` | `name`, `distance` | Likely. Other fields unknown |
| `Comment` | `id`, `activity_id`, `text`, `athlete`, `created_at` | Likely |

## Platform behaviour

| Feature | Status | Note |
|---|---|---|
| OAuth2 authorize and token | No | Could be stubbed locally, or replaced by a Glucava API token |
| Webhooks (push subscriptions) | No | Could be emulated from the poller |
| Rate limit headers | No | Could send fixed values if a client requires them |

## Still to probe

1. Script data on the activity page: segment efforts, laps, calories, device.
2. The format of `export_original` and whether it carries laps, temperature and device.
3. The public profile page for athlete details, and where zones are served.
4. Other sports (indoor, swim, power meter) for `temp` and key differences.
