# strava-gateway

Your own Strava activities and streams over an API shaped like Strava's v3,
without an API subscription. It signs in to Strava's website in a browser on
your server, copies what you can see there into SQLite, and serves it. It works
on its own; [Glucava](../README.md) is one client of it.

It is an independent project, not affiliated with Strava. Automating the website
may breach Strava's terms: use it at your own risk, for your own data only.

## Run

With Docker, using the published image:

```sh
docker run -d --name strava-gateway -p 127.0.0.1:8091:8091 -v strava-gateway:/data ghcr.io/mrcodeeu/strava-gateway:latest
docker exec strava-gateway cat /data/setup-code
```

For a hardened setup use
[`docker-compose.gateway.yml`](../docker-compose.gateway.yml):
`docker compose -f docker-compose.gateway.yml up -d`, then
`docker compose -f docker-compose.gateway.yml exec gateway cat /data/setup-code`.

Without Docker (needs Go and Chrome or Chromium): `make gateway`, then
`make gateway-setup-code`.

Then open `http://127.0.0.1:8091`:

1. Enter the setup code and choose a password.
2. On **Strava**, open the sign-in browser and sign in, or import your cookies.
3. On **Tokens**, create a token for each client.

## Web page

| Page | What it does |
|---|---|
| Overview | Session state, last and next sync, backfill progress, sync now |
| Activities | The synced activities, each with route and stream charts |
| Strava | Sign-in browser, cookie import, session test |
| Tokens | Create and revoke read or write tokens, see when each was used |
| Log | What the gateway did and what failed, filtered by level, with a follow mode |
| API | Endpoints, `curl` examples, differences from Strava |
| Settings | Sync rate, map background, password |

Routes are drawn without a map. If you switch the background on under Settings,
your browser loads tiles from OpenStreetMap, whose servers then see roughly
where you train and the gateway's address.

`GATEWAY_ADMIN_PASSWORD` (12 characters or more) sets the password from the
environment instead. After 5 wrong passwords from one address, or 30 in total,
sign-in is refused for up to 15 minutes. The total limit skips addresses that
signed in within the last 24 hours. A restart clears both. Changing that variable signs everyone out. Behind a reverse
proxy, set `GATEWAY_TRUSTED_PROXIES` to its address, or all clients count as one.

## Home Assistant

[ha-strava-gateway](https://github.com/MrCodeEU/ha-strava-gateway) turns the
read API into sensors. Give it its own read token. If a login page such as
Authelia sits in front of the gateway, let `/api/v3/*` pass without it.

## Command line

```sh
make gateway-token [NAME=..]        # read token, printed once
make gateway-token WRITE=1          # token that may also change activities
make gateway-sync DETAILS=50        # one sync now
make gateway-cookies FILE=c.json    # import cookies; delete the file afterwards
```

In a container, use `docker compose exec gateway strava-gateway token --dir /data`.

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

## Logs

Everything is logged to the container output and kept, up to 5000 lines, in the
database, where the Log page shows it: sync runs, each activity read, API
requests, sign-ins and errors. `GATEWAY_LOG_LEVEL=debug` adds a line per browser
run. Tokens, passwords and cookies are never logged.

## Sync

The first run lists the whole history. Activity pages and streams are then read
`--details` at a time (default 10) every `--interval` (default 30m), newest
first, with pauses in between, to stay gentle on your account. Both can be changed
under Settings, which then takes precedence over the flags. An activity's
page is read once, so later kudos and comments are not picked up.

When Strava answers "too many requests" (429), the sync stops and waits an hour
or the interval, whichever is longer, doubling up to a day while it goes on.
The API answers 429 too when a request needs Strava at that moment.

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
| `GET /api/v3/status` | Read token. How the last sync went: `ok`, `signin`, `limited` or `failed`. Asks nothing of Strava. Not in Strava's API |
| `GET /api/v3/session` | Write token. 503 when the Strava session expired. Not in Strava's API |
| `POST /api/v3/sync` | Write token. Look for new activities now. Not in Strava's API |
| `POST /api/v3/activities/{id}/refresh` | Write token. Read the page and streams now if not done. Not in Strava's API |
| `GET /health` | No token needed |

Values such as speeds, heart rate averages and the map are computed from the
streams and may differ slightly from Strava's. Fields without a known value are
left out. Laps, segments, zones, gear details and comment or kudos lists are not
served. See [`STRAVA_API_COVERAGE.md`](STRAVA_API_COVERAGE.md).
