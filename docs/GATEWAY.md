# Strava gateway

`strava-gateway` copies your Strava data through a signed-in browser into SQLite
and serves it over an API shaped like Strava's v3. Glucava reaches
Strava only through it.

## Run

Set `GATEWAY_ADMIN_PASSWORD` (12 characters or more) in `.env`, then:

```sh
make gateway                  # http://127.0.0.1:8091/admin to sign in to Strava
make gateway-token            # read token, printed once
make gateway-token WRITE=1    # token that may also change activities
make gateway-sync DETAILS=50  # one sync now
```

After 5 wrong passwords from one address, or 30 in total, `/admin` answers 429
for up to 15 minutes. The total limit skips addresses that signed in within the
last 24 hours. A restart clears everything. Behind a reverse proxy, set
`GATEWAY_TRUSTED_PROXIES` to its address, or all clients count as one.

Instead of signing in at `/admin` you can import cookies with
`make gateway-cookies FILE=cookies.json` (delete the file afterwards).

In a container: `make gateway-up`. Create tokens inside it with
`docker compose exec gateway strava-gateway token --dir /data`.

Data lives in `--dir` (default `gateway_data`). Cookies are encrypted with
`secret.key` in that directory, or `GLUCAVA_SECRET_KEY`. The server listens on
`127.0.0.1:8091` and speaks plain HTTP, so put TLS in front of it before
exposing it. The password and tokens would otherwise travel in the clear.

```sh
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8091/api/v3/athlete/activities
```

`GATEWAY_WRITE_TOKEN` (32 characters or more) is an extra write token taken from
the environment, so Glucava and the gateway can share one without a setup step.

If Strava changes its edit page, `GATEWAY_STRAVA_SELECTOR_DESCRIPTION` and
`GATEWAY_STRAVA_SELECTOR_SAVE` (JSON arrays of CSS selectors) are tried before
the built-in ones. `GATEWAY_USER_AGENT` overrides the browser's user agent.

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
| `GET /api/v3/activities/{id}/description` | Write token. Read live from Strava. Not in Strava's API |
| `PUT /api/v3/activities/{id}` | Write token. JSON `description` and `expected_description`; answers 409 if the text changed |
| `POST /api/v3/activities/{id}/photos` | Write token. PNG as the body. Not in Strava's API |
| `GET /api/v3/activities/{id}/check` | Write token. Dry run on the edit page. Not in Strava's API |
| `GET /api/v3/session` | Write token. 503 when the Strava session expired. Not in Strava's API |
| `POST /api/v3/sync` | Write token. Look for new activities now. Not in Strava's API |
| `POST /api/v3/activities/{id}/refresh` | Write token. Read the page and streams now if not done. Not in Strava's API |
| `GET /health` | No token needed |

Values such as speeds, heart rate averages and the map are computed from the
streams and may differ slightly from Strava's. Fields without a known value are
left out. Laps, segments, zones, gear details and comment or kudos lists are not
served. See [`STRAVA_API_COVERAGE.md`](STRAVA_API_COVERAGE.md).
