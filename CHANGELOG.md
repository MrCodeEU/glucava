# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/). See [docs/RELEASING.md](docs/RELEASING.md) for how a release is cut.

## [Unreleased]

## [0.12.0-alpha.1] - 2027-01-02

A pre-release to try the new design. Update Glucava and the gateway together. `latest` stays on 0.11.0.

### Changed
- Both web pages have a new design, with their own typeface (Barlow, bundled) and colours, in light and dark.
- Glucava opens on **Latest**: the workout just processed, drawn with the sky of its start hour, its elevation and your glucose on top, then the last workouts, the last seven days and what stands out. The activity list is at `/activities`.
- The navigation has four entries on phone and desktop: Latest, Activities, Glucose (the former Overview) and System. The gateway has Latest, Activities, Log and System.

### Added
- Every page shows the way your data takes (sensor, Glucava, gateway, Strava) and how each part is doing, by shape and word as well as colour. A gateway that does not answer is explained on the page.
- The gateway's Latest page draws the newest activity and marks every activity as read, waiting or failed.
- `GET /api/v3/status` on the gateway: how the last sync went.

## [0.11.0] - 2027-01-02

### Added
- The gateway has a Log page: sync runs, each activity read, API requests, sign-ins and errors, kept across restarts. `GATEWAY_LOG_LEVEL` sets how much.
- The Overview shows what a running sync is doing.

### Fixed
- The gateway no longer hangs for good when Chrome fails to start: closing that browser never returned, so nothing else could use Strava until a restart.
- Requests give up on a busy browser after ten minutes, and leave when their caller does, instead of queueing forever.

## [0.10.2] - 2026-12-29

### Fixed
- The gateway stops at Strava's first "too many requests" answer and waits an hour or longer, doubling up to a day. Before, it went on asking and counted each refusal against the activity, which it then skipped after three.

## [0.10.1] - 2026-12-29

### Changed
- The README and website present the project as your Strava data on your own server: the gateway, the Home Assistant integration and the glucose feature.
- `docker-compose.gateway.yml` uses the published image.
- The gateway's activity tiles no longer wrap their values.

## [0.10.0] - 2026-12-29

### Changed
- **Breaking: Strava moved into its own service, `strava-gateway`.** Glucava no longer drives a browser; it calls the gateway, and its image no longer contains Chromium. To upgrade: run the gateway next to Glucava (see `docker-compose.yml`), set `GLUCAVA_GATEWAY_URL` and `GLUCAVA_GATEWAY_TOKEN`, and sign in to Strava again on the gateway's web page. Glucose data, settings and history stay.
- The `glucava strava` commands are now `strava-gateway` commands (`make gateway-check`, `gateway-probe`, ...). `GLUCAVA_STRAVA_SELECTOR_*` and `GLUCAVA_USER_AGENT` are now `GATEWAY_STRAVA_SELECTOR_*` and `GATEWAY_USER_AGENT`.
- Cookie import and the sign-in browser are gone from Glucava's web UI. The old encrypted cookies stay in its database, unused.

### Added
- `strava-gateway`: your Strava activities and streams over a read API shaped like Strava's v3, plus description and photo writes. It works on its own (`docker-compose.gateway.yml`), with a web page for first-run setup, Strava sign-in, sync status, activities with routes and charts, and named API tokens.

### Fixed
- Activity start times no longer depend on the server's time zone.
- Backspace, Enter, the arrow keys and shortcuts work in the Strava sign-in browser.

## [0.9.9] - 2026-12-19

### Changed
- Updated `github.com/chromedp/chromedp` from 0.16.0 to 0.24.8 and `github.com/chromedp/cdproto` to 0.161.4, with every browser call ported to the new API. Chromium is now driven over a pipe instead of a local DevTools websocket, so it opens no debugging port; the 60-second start timeout now limits the wait for the browser's first answer. `github.com/gobwas/ws` and `github.com/chromedp/sysutil` are no longer dependencies.

## [0.9.8] - 2026-12-14

### Security
- Updated dependencies with known vulnerabilities that govulncheck reports as reachable: `github.com/klauspost/compress` 1.20.2 (zstd panic on two-block frames), `golang.org/x/net` 0.65.0 (GO-2026-7051, GO-2026-6860) and `github.com/gobwas/ws` 1.5.0 (GO-2026-6940). `golang.org/x/crypto`, `x/sync`, `x/sys` and `x/text` moved along with `x/net`.
- Built with Go 1.27.5 instead of 1.27.3, which fixes 7 vulnerabilities in the standard library that govulncheck reports as reachable.
- The image is rebuilt with current Debian packages, including Chromium.

## [0.9.7] - 2026-10-25

### Fixed
- Reprocessing an activity that already had a description stacked one more block on every attempt: Strava saved the new text with the whole old text still behind it, so each read-back failed and the text grew. The description field is now replaced the way a paste over a selection would be (select everything, insert through the browser's input path), with setting the value from script as the fallback. If the field does not hold exactly the new text afterwards, nothing is saved.

## [0.9.6] - 2026-10-25

### Fixed
- Strava has been seen dropping the line break between one Glucava block's end marker and the next block's start marker. The second block then no longer started a line, was not recognised, and every reprocess stacked another block on top. A lost line break after a block's end marker is now put back before blocks are looked for, so glued blocks are replaced instead of stacked, and the read-back check no longer counts that line break as a difference.

## [0.9.5] - 2026-10-25

### Changed
- When the description read back from Strava differs from what was written, the log now says how: lengths, line counts, marker counts, the code points around the first difference, and whether the page still shows the text from before the save. The text itself is never logged. This is for tracking down activities that fail the read-back check on every first attempt.

## [0.9.4] - 2026-10-24

### Fixed
- A description template that renders three or more lines (for example the before/after preset) made every activity fail with "refused to write: merge would change text outside the glucava block", including the delayed chart upload. A Glucava block now ends at its end marker however many lines it spans.

### Added
- Activities that failed with that error get an "Overwrite description" button on their page. After a confirmation it replaces the whole description with the Glucava block, as a way out when the markers in the existing text are damaged. The earlier text stays restorable through "Restore original".

## [0.9.3] - 2026-10-24

### Security
- Built with Go 1.27.3, which fixes GO-2026-6809 (compromised intermediate certificates are distrusted in `crypto/x509`; reachable through the importer's zip check). `golang.org/x/net` is 0.60.0 (CVE-2026-78669).
- Image rebuilt on current Debian 13 security updates: Chromium 154.0.8037.92 -> 156.0.8078.47. A vulnerability scan (Trivy) reports 414 High/Critical findings against the 0.9.2 image, 338 of them in `chromium`, and 67 against this one. None of those 67 has a fix available yet: they are Debian base libraries (`libxml2`, `util-linux`, ...).

### Changed
- Debian base image digest refreshed. Dependencies: PocketBase 0.40.5, `golang.org/x/image` 0.47.0, `prometheus/client_golang` 1.25.0, `gomponents` 1.4.0.
- CI: CodeQL `init` and `analyze` are bumped together (grouped in Dependabot), `upload-artifact` v7 and `download-artifact` v8, and a flaky retry test no longer depends on a fixed 20 ms probe.

## [0.9.2] - 2026-10-10

### Fixed
- Remote sign-in browser: Google's sign-in also navigates to `accounts.youtube.com` at the top level to set the session, which the navigation lock refused. `youtube.com` is allowed as a sign-in host now.

## [0.9.1] - 2026-10-10

### Fixed
- Remote sign-in browser: Google's sign-in redirects to the country domain (for example `accounts.google.at`), which the navigation lock refused with "blocked by Chromium". Google's country domains are allowed now, and the lock applies to top-level navigations only, so frames that sign-in pages embed (captcha, `accounts.youtube.com`) still load. Frames may only load from Strava, its sign-in providers and a short list of captcha hosts, and the remote browser can no longer reach loopback, private or link-local addresses.

## [0.9.0] - 2026-10-10

### Added
- Remote sign-in browser: Strava page → **Open sign-in browser** shows a browser running on the Glucava server. Sign in to Strava in it the way you do anywhere else (email and password, Google, Apple, Facebook, verification codes); when you reach your dashboard Glucava keeps only the session cookies, encrypted, and closes it. Password and keystrokes are never stored or logged. Page loads are limited to Strava and its sign-in providers, one browser at a time, closed after 8 minutes. Passkeys are not available in it.

### Security
- Built with Go 1.27.2 (container base image updated too), which fixes standard library vulnerabilities in net/http, crypto/tls, html/template and net/textproto.

### Removed
- "Sign in automatically (experimental)", which filled Strava's login form with a password you typed into Glucava. The remote sign-in browser replaces it. Cookie import stays.

## [0.8.0] - 2026-10-01

### Added
- Languages: Settings → Language (Automatic, English, Deutsch) translates the whole interface, notification and email texts, event messages on the Notifications page, chart labels and the PDF report; "Automatic" follows the browser. Dates, weekday and month names, durations and decimal separators follow the language (for example `5,8%` and `Do, 1. Okt`). The Strava description template is never translated; only the preset names and descriptions are. Translations are plain JSON files in `internal/i18n/locales/` that anyone can contribute without code changes: see `docs/TRANSLATING.md`, `make i18n-check` and `go run ./tools/i18n new <tag> <name> <native name>`.
- Installable web app and Web Push notifications: enable per device under Settings → Notifications → Push notifications (HTTPS required; iOS needs Add to Home Screen first). Pushes the same events as email: failure alerts and, optionally, activity, weekly and monthly summaries. The service worker caches only static files, so no glucose data is stored on the device. New settings `push_alerts` and `push_summaries`.

### Changed
- Stored events carry a message key and arguments (migration 026), so the Notifications page and notifications show in the current language; older entries keep their English text.
- Notification and email texts are written in the installation language, since they are sent without a browser; the PDF report uses the language of the person who downloads it.
- "1 activities failed" now reads "1 activity failed".

## [0.7.3] - 2026-09-30

### Changed
- Overview: the time-of-day and lows-and-highs cards use the full row, and the lows-and-highs summary merges longest and total time into one column, so their tables no longer scroll sideways on desktop.

### Added
- A printable PDF report: the Overview's "Download report" button (and a link in Settings → Your data) produces an A4 report for the selected range, with the previous-period comparison, in mg/dL or mmol/L. It is typeset by Typst from glucava's own charts with an embedded font, so it looks the same on every host. It has key numbers, time in range against the consensus targets, the daily profile (AGP), a day-by-day chart, time of day, lows and highs, per-activity-type numbers, recent activities and glucose sources. The Docker image includes typst; other setups need it on the `PATH` or `GLUCAVA_TYPST`, otherwise the download answers 503.
- Suspected sensor artifacts: compression lows and sudden sensor dips are detected and flagged on the Overview (badge with reasons, and a note such as "time below range is 1.6% as recorded and 1.0% without the suspected artifacts"). Each low episode has "Not real" / "It was real" buttons that override the detector. Settings → Overview page → "Suspected sensor artifacts" can exclude them from the statistics and from the PDF report. The Activity page shows a notice when one overlaps the activity.

## [0.7.2] - 2026-09-30

### Added
- Activity page: one interactive chart with glucose, heart rate and elevation, the activity and before/after windows shaded, and zoom. New tiles for variability (CV, SD), GMI, very-low/very-high share, drop rate, duration, distance, pace, elevation gain and rank among activities of the same sport, plus a before/during/after card that flags a low within three hours afterwards. Older/Newer buttons move between activities.
- Dashboard "now" card: current value with trend arrow, the last three hours with the target band, and a 24-hour time-in-range donut. Activity rows show a sport icon and distance/pace.

### Changed
- Overview: the weekday-by-hour heatmap now colours by time in range on a red-to-green gradient by default (average glucose stays available as a card option), and the calendar uses the same gradient. The by-activity-type chart shows the full five-band split (very low to very high) so a bar no longer looks like 100% in range when it is not. Heatmap, calendar, time of day and lows/highs sit two to a row on wide screens, which shortens the page. "Lowest time in range" no longer comes up empty when only a few activities exist. Short bar charts show every axis label. The demo data now includes a continuous last-day trace and elevation profiles.

## [0.7.1] - 2026-09-30

### Added
- Overview rewrite: key numbers (TIR, GMI, average, CV, glucose risk index, coverage), five-band TIR donuts for all readings and for activities only, AGP (median and percentile bands by time of day), daily trends with zoom, weekday-by-hour and calendar heatmaps, time-of-day breakdown, lows and highs episodes with the activity they happened around, by-activity-type table (CV, start-to-end change, drop rate, lows afterwards, average heart rate, distance, climb, pace), activity insights (start glucose against change, best and worst activities), and a sources and coverage strip. Charts use Apache ECharts.
- Range presets 7/14/30/90 days and all time, a custom from–to range, and comparison with the previous period. Default range is a setting.
- `{{.TIRBar}}` and `{{.TIRWindowBar}}` description-template fields: the below/in-range/above split drawn as ten emoji blocks (🟥 low, 🟩 in range, 🟨 high). New "Bar + window" preset shows the bar and, when it differs, a second one for the wider before/after window. The Default preset is unchanged, so existing descriptions do not change.

### Changed
- Overview cards are configured with one layout setting (show, hide, reorder, per-card options) instead of five toggles; existing choices carry over. The `overview_show_*` CLI settings are replaced by `overview_layout` and `overview_default_range`.
- Overview data is cached per range and data version.
- The System pages (Strava session, Triggers, Logs) are links in the top bar from 1180 px up; the System dropdown only appears where the bar is too narrow.

## [0.7.0] - 2026-09-30

### Added
- Configurable very-low and very-high glucose thresholds (Settings → target range; defaults 54 and 250 mg/dL), used by the very-low/very-high shares in every summary.

### Changed
- The Overview loads glucose readings and activities with lean raw queries (about 4x faster on a year of data), and the database gets an index on reading time.
- The web UI is restyled on Tailwind CSS v4 (standalone CLI, compiled `app.css` committed, `make css` / `make css-check`). New app shell: a responsive top bar that becomes a bottom tab bar on phones, a "System" menu for the less-used pages, and a compact account menu with the theme toggle and sign out (fixes the sign-out button wrapping on narrow screens). New component kit: stat tiles with trend, segmented control (used for the Overview range picker), tabs, empty/error/skeleton states, help tooltips, ghost/danger buttons, improved forms, tables with a sticky header, and print styles. Light and dark palettes were retuned for contrast.
- `tools/shot` covers every page, `-matrix` runs 1280 and 390 px in light and dark, and it now fails on browser console errors and CSP violations.

## [0.6.0] - 2026-09-29

### Added
- Distance, elevation gain and a single sport-aware pace/speed field, pulled from Strava's own activity listing (free — no extra request): `{{.Distance}}`, `{{.Elevation}}` and `{{.Pace}}` in the description template, tiles on the activity page, and `distance_km`/`elevation_gain_m`/`pace` columns in the activities CSV export. `{{.Pace}}` is already in the right unit and label for the activity's sport (pace for a run/hike/walk/swim, speed for a ride), empty for a sport with no meaningful distance metric or a manual/trainer entry.
- An elevation profile panel on the chart photo (Settings → Description and chart → Panels), drawn as a faint terrain silhouette behind the glucose curve. Fetched the same way heart rate already is (one extra page load, only when the panel is on).

## [0.5.1] - 2026-09-29

### Fixed
- The Overview page's General glucose card showed trend charts with no indication of what date range they covered, unlike the activity-based Trends card right above it.

## [0.5.0] - 2026-09-29

### Added
- Two more cards on the Overview page (each independently toggleable, like the existing three): a whole-range glucose summary, independent of activities, and a per-source health list showing each glucose source's reading count and newest reading — the signal that a live connection is still working or a backfill import actually landed something, without waiting for an activity to show up.
- The Tokens page generates a ready-to-import Tasker `.prf.xml` (download button + QR code, next to a freshly created token): a Notification event on the Strava app, deliberately left unfiltered rather than trying to match specific wording, wired to an HTTP Request task that calls `/api/trigger`. A second QR code opens the Tokens page itself, for HTTP Shortcuts/MacroDroid/Apple Shortcuts, whose per-platform instructions on that page fill in the real token instead of a placeholder.
- A new `/logs` page shows the last 1000 log entries, live-updating, without needing `docker logs` on the host. Logging switched from `log.Printf` to structured `log/slog` throughout, so entries carry real fields (activity id, error, counts) instead of pre-formatted strings.
- A new `{{.TIRWindow}}` description-template field: time in range over the wider pre/post buffer window the chart photo draws from, alongside the existing `{{.TIR}}` (activity window only). The two can legitimately show different percentages for the same activity — this makes that visible/explainable in the text instead of silently differing from the chart. Corrected on the delayed reprocess pass once late readings land, same as the chart.

### Fixed
- The nav bar's sign-out button could wrap onto its own line separately from the theme toggle when the signed-in email was long enough, instead of the two wrapping together as a unit. The sign-out button's text is also now truncated instead of stretching the button for a very long email.

## [0.4.0] - 2026-09-29

### Added
- `GET /metrics`: Prometheus metrics for job outcomes and queue depth, background ingest health (including a "last successful fetch" gauge to catch a silently stopped source), Strava write latency, a recent-window glucose summary, and HTTP request counts/latency/in-flight, alongside the standard Go runtime/process collectors. Needs a bearer token, the same kind and the same tokens as `/api/trigger`.
- **Overview page** (`/stats`): trends over time (time in range and average glucose, one point per day), a breakdown by activity type, and the raw activity table, over a selectable date range (7/30/90 days or all time). Each card can be turned off independently under Settings → Description and chart → Overview page.

### Fixed
- The chart photo's font cache reused a `font.Face` across concurrent chart renders (e.g. two browser tabs, or the settings page's live preview refetching while another view also draws a chart), which is not safe: `font.Face` keeps private state that drawing mutates. Two charts rendered at close enough to the same time could corrupt each other's text. Each render now gets its own `Face` instead of a shared, cached one.
- The Strava description merge could disagree with itself on already-merged text when the input mixed CRLF, lone CR, or leading whitespace with a Glucava block in specific ways: `Strip`/`Merge` did not always give the same answer for their own output as for the original text (found by a new fuzz test, `FuzzMergePreservesText`/`FuzzStripIdempotent`; not something Merge's normal callers were ever seen to trigger).
- The four chart overlay toggles added in 0.3.0 (average line, target range low/high lines, min/max markers, hide stats) never actually worked: the settings collection was missing their database columns entirely, so a checkbox on the Settings page looked like it saved but the value was silently dropped, and the real chart photo attached to a Strava activity never picked it up either. If you turned any of these on since 0.3.0, re-save Settings once after upgrading.

## [0.3.0] - 2026-09-29

### Added
- Glucose ingest self-heals after a gap: if the newest stored reading is older than the usual rolling window (phone off, flight mode, a dead Dexcom login), the next fetch widens automatically to catch up on everything the source still has, up to its retention limit. A "Resync now" button on the settings page forces the same catch-up on demand instead of waiting for the next tick.
- Four new chart photo overlays, each its own on/off toggle on the settings page: an average-glucose line, dashed lines at the target range low/high, marker dots at the curve's minimum and maximum, and hiding the TIR number and stats bar for a plainer chart.

### Fixed
- Deleting an activity didn't update any OTHER already-open dashboard tab (the one that clicked delete navigated home correctly; a second tab kept showing the deleted row until a manual reload). Delete now publishes to the same live-update bus every other action already uses.

## [0.2.1] - 2026-09-29

### Fixed
- Delete stopped working again in 0.2.0: the confirm button's expression used `await`, which Datastar compiles with a plain, non-async `Function` constructor and rejects at click time. Chains with `.then()` instead, like the fix in 0.1.5.
- Chart panel reorder buttons (Earlier/Later) worked but gave no visual feedback, so they looked broken. Rows now reflect the current order via CSS `order`.
- The description template preview never updated and never showed template errors: `/preview/description.txt` was missing from `web.Routes`, so PocketBase's own router 404'd the request before it ever reached this app's handler.

## [0.2.0] - 2026-09-28

### Added
- Custom description text: the Strava description block can now be written as a Go `text/template`, with the same numbers (TIR, min/max/avg, StdDev, CV, GMI, level 2 hypo/hyperglycemia, sparkline) available as fields. Settings page has 5 built-in presets (Default, Minimal, Clinical, Emoji, Numbers only) plus a raw template editor, with a live preview against your latest activity or sample data. Scriptable as `description_template` (CLI/`.env`), like every other setting.
- Clinical glucose metrics: GMI (estimated A1C), coefficient of variation, and level 2 (severe) hypo-/hyperglycemia percentages, independent of your own target range.
- Chart panel order: the activity-span and target-range shading (and, for parity, the dots and heart rate toggles) are now an ordered, reorderable list on the settings page, not just on/off switches — where activity and target-range shading overlap, whichever is listed later wins. Scriptable as `chart_panel_order` (comma-separated: `activity,band,dots,hr`).

### Changed
- Settings page is now split into 4 tabs (Glucose and timing, Description and chart, Notifications, Data and account) instead of one long scroll. Save and test buttons stay visible on every tab.
- Activity page: while a run is in progress, "Working on it" now names the actual step (fetching glucose readings, writing the description, reading heart rate, drawing and uploading the chart) instead of a generic message, pushed live over the existing SSE connection.

## [0.1.5] - 2026-09-27

### Changed
- Delete's confirmation is now a styled dialog matching the rest of the UI, instead of the browser's plain `confirm()` popup.

### Fixed
- Delete did not return to the dashboard afterwards: it tried to navigate through a server-sent script, which this app's CSP (no `unsafe-inline`) silently blocks. It now navigates from the client side instead, inside the already-permitted evaluated expression.

## [0.1.4] - 2026-09-27

### Added
- Activity page: a "Delete" button (with a confirmation dialog) removes glucava's own record of an activity. It never touches Strava beyond trying, best effort, to restore the original description first if one was saved; a failure there (e.g. the activity is already gone from Strava) does not block the local delete.

### Fixed
- The description text used to wait for the full "Minutes after end" (`post_minutes`) window before its very first write, because that window's cooldown glucose was baked into the stats. The text is now activity-only (start minus "Minutes before start" through end) and is written the moment an activity finishes; `post_minutes` now only widens the chart photo's curve with cooldown glucose, and no longer delays anything by itself. The delayed-reprocess buffer (`post_buffer_minutes`) still refreshes the text afterwards if any last-minute Dexcom readings were late, and still gates the chart's first upload.
- An activity that was deleted on Strava, if glucava still had a record of it (e.g. it was resurrected by the restart recovery in 0.1.3), used to retry forever and could even trip the daily canary, both misreporting "no description element" as if Strava's page had changed. It is now recognised distinctly (the edit page redirects elsewhere instead of showing the activity) and is not retried.

## [0.1.3] - 2026-09-27

### Added
- Tokens page: a new token comes with copy buttons for the URL, the header and a ready `curl` test with the token filled in, and the phone setup steps are shorter and concrete (Tasker task, profile, notification filter; iOS automation).
- Delayed reprocess (`post_buffer_minutes`, default 5): an activity is automatically reprocessed once more a few minutes after its glucose window first closes, to pick up Dexcom readings that had not arrived yet the first time. With the chart photo on, its first upload waits for that same deadline instead of firing early with an incomplete curve, since a photo cannot be replaced once attached; the description text is not delayed. 0 turns both off.

### Fixed
- An activity interrupted mid-run by a restart (host reboot, crash) used to sit forever: the poller skips any activity it already has a record for, and nothing ever finished that record. Startup now resets and re-queues anything left at "processing". Root cause of a real incident: a scheduled host reboot interrupted a Strava write, and the poller silently never saw that activity again.
- The poller now always logs its outcome, including "nothing new", instead of only when it queued something, so a stuck poll is visible in the logs.
- The block written to a Strava description now carries two invisible Unicode code points as a fingerprint at its start, and two more at its end, so finding it no longer depends on the 🩸 emoji or the wording "TIR " alone (either of which another app, or a coincidence, could share) or on guessing its end from shape (a line that merely looks like a sparkline). A block written by 0.1.2 or earlier is still recognised by its old text and bound, and gets the fingerprint on its next reprocess, so no existing activity needs any action.

## [0.1.2] - 2026-09-26

### Fixed
- The container image now runs glucava under `tini`. Chrome leaves child processes behind after every Strava check; as PID 1 glucava never reaped them, so they piled up as zombies (about eight per check) until the container hit its process limit and every check failed with "chrome failed to start: Cannot fork". If you run the binary as PID 1 yourself, start the container with `--init`.

### Added
- A startup warning when glucava runs as PID 1 without an init, and a plain hint in the failed-check message when Chrome cannot start because the container is out of processes.

## [0.1.1] - 2026-09-26

### Added
- Settings → Account: change the sign-in email and password from the web UI. It asks for the current password (a wrong one counts as a failed login), signs out every other browser and keeps you signed in.
- `glucava user show` and `glucava user set-email`; `glucava user set-password` no longer needs the email while there is exactly one user, so a mistyped seed email can be fixed.

### Fixed
- The cookie that ends a session is now `Secure` behind an HTTPS proxy, like the one that starts it (CodeQL).
- The Dexcom source cache compares credentials directly instead of hashing them (CodeQL).

## [0.1.0] - 2026-09-25

First public release.

### Added
- Adds time in range, lowest, highest, average and a sparkline from Dexcom Share to the description of Strava activities, through a chromedp session with your own cookies. Only glucava's own block is written; a pre-write check refuses any merge that would change your text, and the original description is kept so it can be restored.
- Polling and a token-protected `POST /api/trigger` endpoint for phones (Tasker, Apple Shortcuts); manual process and reprocess in the web UI.
- Server-rendered web UI (gomponents, Datastar) with dashboard, per-activity glucose chart, Strava session page, triggers, notifications, settings; light and dark.
- Notifications through ntfy, HMAC-signed webhooks and email. Emails are HTML with a plain-text fallback, icons, inline charts and links to the web UI (public URL setting). Optional summaries: after each activity, weekly, monthly health report. Glucose gap alert.
- Daily canary that dry-runs the Strava edit page and reports drift; selector overrides through the environment.
- File importers for Glooko, LibreView and Nightscout exports; continuous local storage of readings; retention, CSV export, delete-all.
- Scripted setup: every setting is available in the web UI and through `glucava config`, `glucava secrets`, and seed-once environment variables. Backup and restore with key rotation.
- Security: encrypted secrets, single user, PocketBase admin API blocked, CSP and same-origin checks, per-IP rate limits, hardened container example, AGPL source link on every page.
- Optional chart photo (experimental, off by default): a square glucose card (time in range, coloured curve with target band and activity span, in-range bar, lowest/average/highest) attached to the Strava activity once, checked against the edit page's own media list before it counts as sent. Theme, size, shading, dots and line thickness are settings with a live preview; a lead-in before the activity (`chart_pre_minutes`) shows where glucose came from.
- Heart rate: read from Strava's web session when an activity is processed, kept per activity, and used on the activity page, in the summary email, in the activities CSV and as a second curve on the chart photo.
- Jobs say why they wait: each failed attempt is logged and shown on the activity page with the next retry time; errors a retry cannot fix fail at once; a finish message appears when a run you are watching ends.
- Probes that never save: `glucava strava check <id> --photo` and `--hr` (also `make strava-photo`, `make strava-hr`) to see what Strava's pages do.
- Container image with Chromium, a built-in health check (`glucava healthcheck`) and version information.
