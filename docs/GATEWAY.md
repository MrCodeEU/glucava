# Strava gateway

`strava-gateway` copies your Strava data through a signed-in browser into SQLite
and serves it over a read-only API shaped like Strava's v3. It is under
development: Glucava does not use it yet, and there is no container image.

## Run

```sh
go build -o strava-gateway ./cmd/strava-gateway
./strava-gateway cookies cookies.json   # export of your strava.com cookies; delete the file afterwards
./strava-gateway token                  # prints the API token once
CHROME_PATH=/usr/bin/chromium ./strava-gateway serve
```

Data lives in `--dir` (default `gateway_data`). Cookies are encrypted with
`secret.key` in that directory, or `GLUCAVA_SECRET_KEY`. The server listens on
`127.0.0.1:8091` and speaks plain HTTP, so put TLS in front of it before
exposing it.

```sh
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8091/api/v3/athlete/activities
```

## Sync

The first run lists the whole history. Activity pages and streams are then read
`--details` at a time (default 10) every `--interval` (default 30m), newest
first, with pauses in between, to stay gentle on your account. An activity's
page is read once, so later kudos and comments are not picked up.

## Endpoints

| Endpoint | Note |
|---|---|
| `GET /api/v3/athlete` | Id, name and avatar only |
| `GET /api/v3/athlete/activities` | `before`, `after`, `page`, `per_page` |
| `GET /api/v3/activities/{id}` | |
| `GET /api/v3/activities/{id}/streams` | `keys`, `key_by_type` |
| `GET /api/v3/athletes/{id}/stats` | Computed from synced activities |
| `GET /health` | No token needed |

Values such as speeds, heart rate averages and the map are computed from the
streams and may differ slightly from Strava's. Fields without a known value are
left out. Laps, segments, zones, gear details and comment or kudos lists are not
served. See [`STRAVA_API_COVERAGE.md`](STRAVA_API_COVERAGE.md).
