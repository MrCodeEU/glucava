# Glucava

[![CI](https://github.com/MrCodeEU/glucava/actions/workflows/ci.yml/badge.svg)](https://github.com/MrCodeEU/glucava/actions/workflows/ci.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)

Your Strava data on your own server, without an API subscription. Three parts, use what you need:

| Part | What it does | Needs |
|---|---|---|
| [**strava-gateway**](#strava-gateway) | Copies your activities and streams into your own database and serves them over a Strava-shaped API, with a web page | a Strava account |
| [**Home Assistant integration**](#home-assistant) | Your latest activities and totals as sensors | the gateway |
| [**Glucava**](#glucava-glucose-on-your-activities) | Writes your glucose numbers into each activity's description | the gateway and a CGM |

Everything on Strava happens through a headless Chrome session with your own cookies, because Strava's API is paywalled.

> These are independent projects, not affiliated with or endorsed by Strava, Home Assistant, Dexcom, Abbott, Glooko or Nightscout; those names belong to their owners. Automating Strava's website may breach Strava's terms of service (see [SECURITY.md](SECURITY.md)). The session is your own and the volume is low, but the risk is yours.

## strava-gateway

```sh
docker run -d --name strava-gateway -p 127.0.0.1:8091:8091 -v strava-gateway:/data ghcr.io/mrcodeeu/strava-gateway:latest
docker exec strava-gateway cat /data/setup-code
```

Open `http://127.0.0.1:8091`, enter the code, choose a password, then sign in to Strava on the **Strava** page. Create a token on the **Tokens** page and:

```sh
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8091/api/v3/athlete/activities
```

It reads your history slowly, 10 activities every 30 minutes by default, so a few hundred take about a day. Put TLS in front before exposing it. [Full guide](docs/GATEWAY.md): pages, endpoints, what differs from Strava's API.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/gateway-activity-dark.png"><img src="docs/img/gateway-activity-light.png" alt="The gateway: one activity with its route and elevation" width="49%"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/gateway-activities-dark.png"><img src="docs/img/gateway-activities-light.png" alt="The gateway: list of activities" width="49%"></picture>
</p>

## Home Assistant

[ha-strava-gateway](https://github.com/MrCodeEU/ha-strava-gateway) shows your Strava activities and totals as Home Assistant sensors. Needs Home Assistant 2026.11 or newer.

[![Open your Home Assistant instance and open this repository in the Marketplace.](https://my.home-assistant.io/badges/marketplace_repository.svg)](https://my.home-assistant.io/redirect/marketplace_repository/?owner=MrCodeEU&repository=ha-strava-gateway&category=integration)

## Glucava: glucose on your activities

After a Strava activity ends, Glucava adds your Dexcom glucose stats (time in range, min, max, average, sparkline) to its description:

```
🩸 TIR 92% | min 78 | max 164 | avg 112 mg/dL
▁▂▃▃▄▅▄▃▃▂▂▃
```

> **Not a medical device.** Glucava copies numbers from your CGM into a Strava description for your own reference. It does not measure, diagnose, alarm or advise, and it must never be used for treatment decisions or as a replacement for your CGM app's alarms. It can be wrong, late or silent (a source can be down, a timestamp off, Strava's page can change). Use at your own risk; see the warranty disclaimer in the [license](LICENSE).

### Screenshots

All from demo mode (`make mock`), so the data is made up. The UI follows your light or dark preference.

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/ui-dashboard-dark.png"><img src="docs/img/ui-dashboard-light.png" alt="Dashboard: recent activities with time in range" width="49%"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/ui-activity-dark.png"><img src="docs/img/ui-activity-light.png" alt="One activity: glucose chart, heart rate and the block written to Strava" width="49%"></picture>
</p>

The optional chart photo (square, as Strava shows it) and the settings card that styles it, with a live preview:

<p>
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/chart-photo-dark.png"><img src="docs/img/chart-photo-light.png" alt="Chart photo attached to a Strava activity: time in range, glucose curve and heart rate" width="32%"></picture>
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/ui-settings-chart-dark.png"><img src="docs/img/ui-settings-chart-light.png" alt="Chart photo settings with live preview" width="66%"></picture>
</p>

Notification emails (HTML with a plain-text fallback, inline charts drawn by glucava):

<p>
<img src="docs/img/mail-activity.png" alt="Activity summary email" width="32%">
<img src="docs/img/mail-weekly.png" alt="Weekly summary email" width="32%">
<img src="docs/img/mail-alert.png" alt="Alert email" width="32%">
</p>

### Quick start

```sh
make mock          # fake Strava + Dexcom data, http://127.0.0.1:8090 (make help lists all targets)
```

Real use, with Docker Compose (Glucava and the gateway):

```sh
export GATEWAY_WRITE_TOKEN="$(openssl rand -base64 32)"   # shared by the two services; keep it
export GATEWAY_ADMIN_PASSWORD='long-random-password'      # for the gateway's web page
export GLUCAVA_SECRET_KEY="$(openssl rand -base64 32)"
docker compose up -d --build
```

Set your own `GLUCAVA_ADMIN_EMAIL` and `GLUCAVA_ADMIN_PASSWORD` in `docker-compose.yml`, and put a TLS reverse proxy in front of both. Then:

1. Sign in to Glucava (port 8090), open **Settings**, enter Dexcom Share credentials (or `glucava dexcom set <user> --region us|ous|jp`). Enable Share in the Dexcom app. "Test connection" checks the login.
2. Open the gateway's web page (port 8091), sign in with your `GATEWAY_ADMIN_PASSWORD`, go to **Strava** and click **Open sign-in browser**. A browser running on the server appears; sign in to Strava in it as usual. Only the session cookies are kept, encrypted. Passkeys do not work in it.
3. In Glucava, open **Strava** and press the test button.

For development without Docker: put `GATEWAY_WRITE_TOKEN` and `GATEWAY_ADMIN_PASSWORD` in `.env`, then run `make gateway` and `make run` in two terminals.

### Usage

- **Polling:** Settings → poll interval. New activities from the last 24 h are processed as soon as they finish; the description text uses activity-only glucose (start minus "Minutes before start" through end) and never waits on anything else.
- **Post window and delayed reprocess:** "Minutes after end" (`post_minutes`) only widens the *chart photo*'s curve with cooldown glucose after the activity; it plays no part in the description text. Dexcom Share can also lag a few minutes behind the wall clock, so the very last readings are sometimes still missing at the moment an activity ends or its Post window closes. "Reprocess once more after (minutes)" (`post_buffer_minutes`, default 5, 0 turns it off) automatically reprocesses the activity once more after that buffer, refreshing the stats and description text with whatever readings arrived since, and is also when the chart photo's *first* upload happens if the chart is on — never earlier, since a photo cannot be replaced once attached. Turning the buffer off (0) goes back to attaching the chart immediately after the Post window.
- **Push trigger:** create a token on the **Tokens** page (shown once), then call it from Tasker or Apple Shortcuts when the Strava notification arrives:
  `curl -X POST -H "Authorization: Bearer gst_..." https://host/api/trigger`
  For Android/Tasker, the Tokens page generates a ready-to-import `.prf.xml` (download button and QR code, next to a freshly created token) instead of building one by hand: Strava notification → check now, deliberately unfiltered (Strava's own notification wording varies by type and locale, and an extra check is harmless). See [docs/triggers.md](docs/triggers.md) for Tasker, HTTP Shortcuts/MacroDroid, and Apple Shortcuts setup.
- **Manual:** open an activity for a preview, then Process or Reprocess. Existing text is kept; only the 🩸 block is replaced. Detection does not rely on the emoji or wording alone (a coincidence or a copycat app could share those), or on guessing where the block ends from its shape — it carries two invisible Unicode code points at its start and two more at its end as a fingerprint, so glucava always finds exactly its own block, however many lines it has. An older block written before this existed (0.1.2 and earlier, no fingerprint) is still recognised by its text and shape and gets the fingerprint the next time it is reprocessed.
- **By id:** the **Strava session** page has a "Process a specific activity" field for an activity the poller never saw at all (e.g. it predates glucava, or is older than the polling window). It asks the gateway for that id, same as Reprocess otherwise.
- **Delete:** the activity page has a "Delete" button, with a confirmation dialog, that removes glucava's own record only. It never touches Strava beyond a best-effort attempt to restore the original description first, if one was saved; that attempt failing (e.g. the activity is already gone from Strava) does not stop the local delete. Use this to clean up after an activity you deleted on Strava — glucava recognises that case (the edit page redirects elsewhere) and stops retrying it, but does not delete its own record for it automatically.
- **Notifications:** ntfy, webhook (HMAC-signed) or email on failures and expired sessions. Email is set up under Settings → Email (SMTP host, credentials, recipient); `GLUCAVA_SMTP_*` (below) can seed it on first start. Emails are HTML cards with an icon, a plain-text fallback, an inline glucose chart in the activity summary and a time-in-range bar chart in the weekly one (drawn by glucava itself, embedded in the mail, nothing loaded from the internet), and link back to the right page of the web UI when a public URL is set. Two optional summaries, both off by default and email-only: a summary after each processed activity and a weekly summary (Monday, 08:00 in the server's time zone (set `TZ` in a container), for the week before).
- **Chart photo (experimental, off by default):** with `chart_image` on, glucava also attaches the glucose chart to the activity as a photo, once per activity (a reprocess never adds a second one, and glucava cannot delete photos). It drives Strava's edit page like the description write, so it depends on the photo file input there: `make gateway-check <id>` reports whether the input is found, and it is a "no photo control" failure alert if not. Note that Strava may use a first photo as the activity's cover instead of the map. The look (theme, size, shaded ranges, dots, line thickness) is set under Settings, with a live preview that updates as you change the options; with the option on, each activity page also shows the exact image. The activity-span and target-range shading, the out-of-range dots, the heart rate curve and the elevation profile (`chart_elevation`, a faint terrain silhouette behind the glucose curve, fetched from Strava the same way heart rate is) are each a toggleable "panel" that can also be reordered (`chart_panel_order`): where activity and target-range shading overlap, whichever is listed later wins.
- **Heart rate:** with `hr_read` on (default) glucava reads the activity's heart rate from Strava's web session when it processes an activity, thins it to about 300 points and keeps it per activity, like the glucose readings. It shows on the activity page (average, max, min), in the activity summary email, in the activities CSV (`hr_avg`, `hr_max`, `hr_min`), and as a second curve on the chart photo (`chart_hr`). An activity without heart rate data is processed as before; a failed read is logged and never fails the run. To fill it for an activity processed earlier, reprocess it.
- **Chart lead-in:** the chart photo starts `chart_pre_minutes` (default 30) before the activity so you see where glucose came from. Only the chart uses this; the description numbers keep using `pre_minutes`.
- **Custom description text:** Settings → Description text lets you replace the wording written to Strava. Pick a built-in preset (Default, Minimal, Clinical, Emoji, Numbers only), or write your own [Go `text/template`](https://pkg.go.dev/text/template) using `{{.TIR}}`, `{{.TIRWindow}}`, `{{.Min}}`, `{{.Max}}`, `{{.Avg}}`, `{{.StdDev}}`, `{{.CV}}`, `{{.GMI}}`, `{{.VeryLow}}`, `{{.VeryHigh}}`, `{{.Unit}}`, `{{.Distance}}`, `{{.Elevation}}`, `{{.Pace}}` and `{{.Sparkline}}` (`{{if .Sparkline}}...{{end}}` to only draw it when there is one). `{{.TIR}}` covers the activity window (`pre_minutes` lead-in, nothing after); `{{.TIRWindow}}` covers the wider window the chart photo draws from (`chart_pre_minutes`/`post_minutes`) — the chart and the description can legitimately show different percentages for the same activity, since they cover different spans, and `{{.TIRWindow}}` is how to show or explain that in the text too. If `post_minutes` is set, `{{.TIRWindow}}` starts out computed from whatever glucose data has arrived so far and is corrected on the delayed reprocess pass once the rest lands (same as the chart photo). `{{.Distance}}` (e.g. "12.02 km") and `{{.Elevation}}` (e.g. "143 m") are the activity's totals from Strava's own listing; `{{.Pace}}` is a single sport-aware field already in the right unit and label (pace for Run/TrailRun/Walk/Hike/Swim, speed for Ride/VirtualRide/EBikeRide/Handcycle), empty for a sport with no meaningful distance metric (Workout, WeightTraining, …) or a manual/trainer entry with no distance recorded. The preview updates as you type, using your latest activity or made-up sample data, before anything is saved; an invalid template is rejected on save, and — as a backstop — falls back to the default rather than skip an activity if one somehow got through anyway. Scriptable as `description_template`, like every other setting.
- **Glucose gap alert:** when no glucose reading has been stored for 3 hours (setting `gap_alert_hours`, 0 turns it off) glucava raises one alert per gap, through the usual channels. It catches a stopped sensor share or a broken Dexcom login, and does not try to replace the sensor app's own low/high alarms.
- **Canary:** once a day, glucava dry-runs the edit page against your most recent activity (no save) to catch a broken selector or an expired session before it silently fails a real one; a failure notifies like any other event.
- **Overview page:** a whole-range glucose summary and per-source health list (independent of activities — the signal that a live connection or a backfill import is actually working), trends over time (time in range and average glucose, one point per day), a breakdown by activity type, and the raw activity table with a link to the CSV export, over a selectable date range (7/30/90 days or all time). Each card can be turned off independently under Settings → Description and chart → Overview page.
- **Report (PDF):** the Overview's **Download report** button (and Settings → Your data) downloads a printable A4 report for the range you are looking at, including a custom range and the comparison with the previous period: key numbers, the five time-in-range bands against the consensus targets, the daily profile (AGP), a day-by-day chart, time of day, lows and highs, the per-activity-type table, the newest activities and the glucose sources, in your unit (mg/dL or mmol/L). It is typeset by [Typst](https://typst.app) from data and charts glucava draws itself, with an embedded font (Inter, SIL OFL, see `internal/report/fonts/OFL.txt`), so the output is identical on every host and nothing is fetched from the internet; a month is two pages and takes well under a second. The official Docker image includes the `typst` binary. When running the binary yourself install [Typst](https://github.com/typst/typst/releases) (0.15 or newer) on the `PATH` or point `GLUCAVA_TYPST` at it; without it the download answers with a 503 that says so and everything else works. The same URL works from scripts with a session cookie: `/export/report.pdf?range=30d` (also `range=7d|14d|90d|all`, `from=YYYY-MM-DD&to=YYYY-MM-DD`, `compare=prev`). It is not a medical device and says so in every page footer.
- Dexcom Share itself only serves ~24 h of history, but a background job stores every reading it sees into glucava's own database as it arrives, so an activity can still be reprocessed later as long as its window is within Settings → **Your data** → retention (default 365 days). An activity missed entirely while it was still fresh (e.g. glucava was not running, or the reading never got ingested) cannot be recovered after the fact — unless you can still get that period as an export file: `make glucose-import FILE=export.csv FORMAT=libre` backfills readings from another app's export directly into the same database, so an older activity can be reprocessed against them. `glucava glucose import --format` currently understands `glooko` (a Glooko export — either the zip download directly, or `cgm_data_*.csv` from its extracted folder; verified against a real export), `libre` (a LibreView CSV export; unverified against a real file — see the code comment) and `nightscout` (an `entries.json` export). A zip is decoded entirely in memory and never extracted to disk: the entry name is only ever compared as a string, never used to build a filesystem path, so a malicious entry name cannot write outside the intended location; decompression is capped to bound a zip bomb. Adding another format is one function; see the extension point below.

## Configuration

| Variable | Meaning |
|---|---|
| `GLUCAVA_ADMIN_EMAIL`, `GLUCAVA_ADMIN_PASSWORD` | first user, created on start only while no user exists; change it later under Settings → Account or with `glucava user` |
| `GLUCAVA_DEXCOM_USERNAME`, `GLUCAVA_DEXCOM_PASSWORD`, `GLUCAVA_DEXCOM_REGION` | Dexcom Share login, stored on first start if no credential is stored yet (alternative to `make dexcom`); safe to remove afterwards |
| `GLUCAVA_RETENTION_DAYS` | readings/events retention in days (0 = forever); overrides the UI setting on every start, not just the first |
| `GLUCAVA_PUBLIC_URL` | address of the web UI, e.g. `https://glucava.example.com`; used for links in emails. Seeds the **Public URL** setting while none is saved |
| `GLUCAVA_SMTP_HOST`, `GLUCAVA_SMTP_SENDER_ADDRESS` | seed the SMTP settings on first start (only while none are saved; afterwards edit them in Settings → Email) |
| `GLUCAVA_SMTP_PORT` (default `587`), `GLUCAVA_SMTP_USERNAME`, `GLUCAVA_SMTP_PASSWORD`, `GLUCAVA_SMTP_TLS=1`, `GLUCAVA_SMTP_SENDER_NAME` (default `glucava`), `GLUCAVA_SMTP_TO` | rest of the seed; `TO` is the recipient. The password goes into the encrypted vault, and is stored later too if you add it after the first start |
| `GLUCAVA_SECRET_KEY` | encryption key for stored secrets (default: `<data dir>/secret.key`) |
| `GLUCAVA_TRUSTED_PROXIES` | comma-separated IPs/CIDRs of your reverse proxy. Only then are `X-Forwarded-For`/`-Proto` believed (per-client rate limits, Secure cookie). Unset = direct peer only |
| `GLUCAVA_SOURCE` | live glucose source (default and currently only: `dexcom`); an unknown name stops the server at start |
| `GLUCAVA_CANARY_INTERVAL` | how often the edit-page canary runs, e.g. `12h`; `off` disables it (default `24h`) |
| `GLUCAVA_POLL_LOOKBACK` | how old an activity may be and still be picked up by polling (default `24h`) |
| `GLUCAVA_RETRY_BACKOFF` | waits before each retry of a failed job, comma-separated (default `1m,3m,10m`) |
| `GLUCAVA_NOTIFY_COOLDOWN`, `GLUCAVA_NOTIFY_MAX_AGE` | one notification per event and activity per cooldown (default `6h`); undeliverable events older than max age are dropped (default `24h`) |
| `GLUCAVA_GATEWAY_URL`, `GLUCAVA_GATEWAY_TOKEN` | address of the Strava gateway and a write token for it. Required |
| `GLUCAVA_GATEWAY_PUBLIC_URL` | the gateway's `/strava` page as your browser reaches it, linked from the Strava page |
| `GLUCAVA_ADMIN_UI=1` | expose PocketBase admin UI and API (off by default) |

## Email notifications (Gmail example)

Glucava sends through any SMTP server; Gmail works well for a personal setup.

1. Turn on 2-Step Verification for the Google account.
2. Create an app password at <https://myaccount.google.com/apppasswords> (16 characters; your normal password is rejected). Type it without spaces.
3. Either fill in **Settings → Email**, or seed it from `.env` before the first start:

   ```sh
   GLUCAVA_SMTP_HOST=smtp.gmail.com
   GLUCAVA_SMTP_PORT=587
   GLUCAVA_SMTP_TLS=0            # 587 uses StartTLS; for port 465 set GLUCAVA_SMTP_TLS=1
   GLUCAVA_SMTP_USERNAME=you@gmail.com
   GLUCAVA_SMTP_PASSWORD=your-16-char-app-password
   GLUCAVA_SMTP_SENDER_ADDRESS=you@gmail.com   # must be the Gmail address (or one of its aliases)
   GLUCAVA_SMTP_TO=you@gmail.com
   ```

4. Press **Send test notification** on the Settings page.
5. Under **What to email**, choose the kinds you want:
   - **Failure alerts** (on by default): expired session, failed update, missing glucose data, canary failure, rejected trigger.
   - **Summary after each activity** (off): one mail per newly processed activity with time in range, lows and highs, average, start and end values. A reprocess from the UI does not send another.
   - **Weekly summary** (off): Monday from 08:00 server time, covering Monday to Sunday of the week before: activities, total time, average time in range, change against the week before, best and lowest activity, lowest glucose and how many activities had a low. A week without processed activities sends a short "no activities" note instead, so silence is never ambiguous. If glucava was down on Monday it sends when it is back that week.
   - **Monthly health report** (off): on the 1st from 08:00, for the month before: activities annotated and failed, glucose data coverage (share of hours with at least one reading), latest annotated activity, alerts of the month and the glucava version. It also works as a heartbeat: if it stops arriving, glucava is down.
6. Set **Public URL** (or `GLUCAVA_PUBLIC_URL`) to add "Open in glucava" buttons that point at the activity, the Strava page, the tokens page or the dashboard. Without it, mails contain no links to the web UI (the Strava activity link is always there).

Summaries are email-only; ntfy and webhooks keep receiving alerts only. Scripted: `glucava config set mail_weekly true` (keys `mail_alerts`, `mail_activity`, `mail_weekly`, `public_url`).

The variables only seed the settings while no SMTP host is saved yet; after that the web UI is the source of truth and later edits in `.env` are ignored (except a password added while none is stored). Glucava does not expose the SMTP auth method or EHLO name, so servers that need LOGIN auth or a custom EHLO name (e.g. Gmail SMTP-relay) are not supported.

## Push notifications and the installable app

glucava is an installable web app (a PWA) and can send **Web Push** notifications to phones and computers, with no app store and no third-party account. It pushes what email does: failure alerts and, if you switch them on, the activity, weekly and monthly summaries. Nothing else: no glucose alarms, and no glucose data is stored on the device (the service worker caches only CSS, JavaScript and icons; every page and number is loaded live).

Turn it on under Settings → Notifications → **Push notifications**: press *Enable on this device*, allow notifications when the browser asks, then *Send test push*. Each browser or phone is enabled on its own; the card lists the subscribed devices and can remove them. Choose what is pushed with the two switches (failure alerts on by default, summaries off) and press *Save settings*. Scripted: `glucava config set push_alerts true` / `push_summaries true`.

Requirements and caveats:

- **HTTPS is required** (plain `http://localhost` also works, for trying it out). Browsers refuse service workers and push on insecure origins. Behind a reverse proxy this is usually already the case.
- **iPhone and iPad** (iOS/iPadOS 16.4 or newer): push only works for an app added to the Home Screen. Open glucava in Safari, Share → Add to Home Screen, open it from the new icon, and enable push there. The card says so when it detects this.
- Messages travel through the browser vendor's push service (Google, Mozilla or Apple), end-to-end encrypted (RFC 8291) and signed with a VAPID key that glucava generates on first start. The private key lives in the encrypted secrets vault; subscriptions are stored like any other setting and leave with a backup. Only `https://` endpoints on public addresses are accepted or contacted.
- Changing the VAPID key (deleting the `vapid_private` secret) makes existing devices stop receiving pushes until each one presses *Enable on this device* again.
- A phone that was off gets the message when it is back online, within the message's lifetime (alerts 4 h, activity summaries 6 h, weekly/monthly 24 h, test 1 min).

To try it before deploying, run the mock (`make mock`, open <http://127.0.0.1:8306>): it has one made-up device and sends through a stand-in that only logs, so the card, list and buttons work, but no real push is delivered. Real delivery needs a real browser on an HTTPS address.

## Scripted setup (Ansible, cloud-init, ...)

Everything the web UI can change is scriptable, with the same validation:

```sh
# settings: key=value lines, comments allowed; idempotent (prints "unchanged" on a re-run)
glucava config apply settings.conf --dev=false --dir /data
glucava config set unit=mmol/L poll_interval_minutes=5 --dev=false --dir /data
glucava config list --dev=false --dir /data        # all keys with current values
glucava config get smtp_host --dev=false --dir /data

# secrets: the value is read from stdin, never from argv
printf '%s\n' "$SMTP_APP_PASSWORD" | glucava secrets set smtp_password --dev=false --dir /data
glucava secrets status --dev=false --dir /data     # set/unset per secret, never the values
```

- The keys are `unit`, `range_low`, `range_high`, `pre_minutes`, `post_minutes`, `poll_interval_minutes`, `retention_days`, `dexcom_region`, `dexcom_username`, `ntfy_url`, `webhook_url`, `email_to`, `smtp_host`, `smtp_port`, `smtp_username`, `smtp_tls`, `smtp_sender_address`, `smtp_sender_name`, `public_url`, `mail_alerts`, `mail_activity`, `mail_weekly`, `mail_health`, `push_alerts`, `push_summaries`, `gap_alert_hours`, `chart_image`, `chart_theme`, `chart_size`, `chart_band`, `chart_activity`, `chart_dots`, `chart_line`, `chart_hr`, `chart_panel_order`, `chart_pre_minutes`, `hr_read`, `post_buffer_minutes`, `description_template` (`glucava config list` is authoritative).
- Settings you pass in one call are validated together, so related keys (`smtp_host` with `smtp_sender_address`) can come in any order. An invalid batch changes nothing and exits non-zero.
- Secrets: `dexcom_password`, `ntfy_token`, `webhook_secret`, `smtp_password`. The Strava session lives in the gateway. Trigger tokens: `glucava token create <name>`.
- `GLUCAVA_RETENTION_DAYS`, when set, still overrides `retention_days` at every server start.
- The commands work whether or not the server runs. Pass `--dev=false` for quiet output; results go to stdout, errors to stderr.

## Maintenance

- Change the sign-in email or password under **Settings → Account** (needs the current password). From the command line: `glucava user show` prints the account email, `glucava user set-email <new>` changes it, and `glucava user set-password` reads the new password (12+ characters) from stdin. The email may be left out while there is exactly one user. All of these sign out every other session. Logout also invalidates the session server-side. Logins last 3 days.
- `glucava secrets rotate-key` re-encrypts stored secrets with a fresh key. Stop the server and back up the data dir first.
- Settings → **Your data**: retention (default 365 days for readings and events; 0 keeps them), CSV export of readings and activities, and delete-all. `glucava data purge --yes` does the same from the shell. Activities are kept by retention because they log what was written to Strava.
- Only one user account can exist.
- Back up the data dir and the encryption key separately; a backup holding both exposes your credentials. See [Backup and restore](#backup-and-restore).

## Monitoring

`GET /health` reports `{"status":"ok","build":"<version>"}`, unauthenticated. `GET /metrics` serves [Prometheus](https://prometheus.io/) text-format metrics: job outcomes and queue depth (`glucava_jobs_*`), background ingest health (`glucava_ingest_*`, including `glucava_ingest_last_success_timestamp_seconds` — alert on its age to catch a source that has silently stopped answering), Strava write latency (`glucava_strava_write_duration_seconds`), a recent-window glucose summary (`glucava_glucose_*`), HTTP request counts/latency/in-flight (`glucava_http_*`), and the standard Go runtime/process collectors. Like `/api/trigger`, it needs `Authorization: Bearer <token>` with a token from `glucava token create <name>` — the same tokens, so a scrape config and a phone's trigger call can use different ones if you want to tell them apart, or the same one. A Prometheus scrape config:
```yaml
scrape_configs:
  - job_name: glucava
    bearer_token: gst_...
    static_configs:
      - targets: ["host:8090"]
```

## Backup and restore

All state is in the data dir (`/data` in Docker): the SQLite database (settings, activities, readings, events, encrypted secrets) and, unless you set `GLUCAVA_SECRET_KEY`, `secret.key`.

- **Back up** with the server stopped, or from a filesystem snapshot: copy the data dir. Keep the encryption key somewhere else (`GLUCAVA_SECRET_KEY` in your secret store, or `secret.key` copied separately). Data without the key cannot be decrypted, and the key without the data is useless, which is the point.
- **Restore:** put the data dir back, provide the same key, start the same or a newer version. Migrations run on start.
- **Upgrades** only move forward: migrations have no down steps. To go back to an older version, restore a backup taken before the upgrade.
- **Lost key:** stored secrets are unrecoverable. Start with a new key, then enter them again (`glucava secrets set ...`). Settings and history are not affected.
- **Rehearse it** once: restore a copy into a temp dir and run `glucava config list --dev=false --dir <copy>` and `glucava secrets status --dev=false --dir <copy>` with the key.

## Languages

The interface language is set under Settings > Language: "Automatic" follows the browser, or pick one (English and German so far; the conversion of every screen is in progress). Translations are plain JSON files in `internal/i18n/locales/`, so adding a language needs no code. See [docs/TRANSLATING.md](docs/TRANSLATING.md).

## Development

Run `make hooks` once to enable the git hooks (pre-commit: gofmt, vet, lint; pre-push: tests, govulncheck). `make check` runs everything CI runs. See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md). See [SECURITY.md](SECURITY.md) for the threat model. Automating Strava's web UI may breach its terms; use at your own risk.

**Frontend build (Tailwind).** The UI is styled with Tailwind v4. `make css` downloads the pinned standalone CLI (checksum-verified, into the gitignored `.bin/`) and rebuilds the committed `internal/web/static/app.css` from `internal/web/static/input.css` plus the class strings in `internal/web/*.go`. `go build`, `go run` and the Docker build never need Tailwind; you only run `make css` after changing `input.css` or a class string, and commit the result. CI runs `make css-check`, which fails if `app.css` is stale. Class strings in Go must be whole literals (see the comment in `internal/web/components.go`). `make shot SHOTFLAGS=-matrix` (with `make mock` running) screenshots every page at 1280 and 390 px in light and dark, and fails on browser console errors or CSP violations.

**Adding a glucose source.** Dexcom Share (`internal/glucose/dexcom.go`) is the only built-in source, but the pipeline (background ingestion, activity processing, live dashboard reading) only depends on the small `glucose.Source` interface:

```go
type Source interface {
    Samples(ctx context.Context, from, to time.Time) ([]stats.Sample, error)
}
```

A Libre, Tandem or Medtronic **live API** source is a new type implementing that one method, plus one entry in `sourceBuilders` (`cmd/glucava/wire.go`); users then select it with `GLUCAVA_SOURCE`. No changes needed elsewhere.

**Adding a file importer** (a one-shot export, not a live API) is a separate, smaller interface in `internal/glucose/importers`:

```go
type Importer interface {
    Parse(r io.Reader) (samples []stats.Sample, skipped int, err error)
}
```

Register it by name in an `init()` func (see `libre.go`) and it is immediately available to `glucava glucose import --format <name>`; no other wiring needed.

Either kind of contributed source, for hardware or an account type the maintainer doesn't have, is welcome but untested by CI; say so plainly in the code and docs, the same way the Libre importer is marked.

## Contributing, security, license

- Contributions are welcome: read [CONTRIBUTING.md](CONTRIBUTING.md) first. Please follow the [Code of Conduct](CODE_OF_CONDUCT.md).
- Security problems: report them privately, see [SECURITY.md](SECURITY.md).
- License: [AGPL-3.0](LICENSE), Copyright (C) 2026 Michael Reinegger. If you run a modified version for other people over a network, the AGPL requires you to offer them your source; the web UI's footer links to it (`web.SourceURL`, change it in a fork). Third-party components are listed in [NOTICE.md](NOTICE.md).
