# AGENTS.md

Guidance for coding agents working in this repository. For setup, layout,
data flow and conventions see [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md)
first — this file covers what that doc doesn't: hard rules, the current
state of the project, and things that will bite you if skipped.

## What this repo is

Glucava adds Dexcom glucose stats (time in range, min, max, avg, sparkline)
to Strava activity descriptions. Strava's API needs a paid subscription, so
everything on Strava is done by a separate service in this repo,
`strava-gateway` (`cmd/strava-gateway`, `internal/gateway`, `internal/strava`),
which drives a headless Chrome session with the user's own
browser cookies. Glucava itself only calls it (`internal/gatewayclient`).
backend, gomponents + Datastar for the server-rendered UI. AGPL-3.0,
self-hosted, one account per instance.

## State as of 2026-09-24

Feature-complete and hardened (see the merged PRs on `main`): pipeline, web
UI with glucose chart, trigger endpoint (docs in `docs/triggers.md`),
ntfy/webhook/email notifications, edit-page canary, glucose importers
(Libre, Nightscout, Glooko), process-by-id, a pre-write safety check,
scripted setup (`glucava config`, `glucava secrets set`), env-tunable timings
and Strava selectors, session lifetime, key rotation, retention/export/purge,
supply-chain pinning.

Writing the description on a real Strava account (edit page, description
textarea, save, reload check) and listing activities via
`/athlete/training_activities` have been exercised by hand and work. Everything
else in the next section is still unverified. A large manual test round is next
(`docs/TESTING.md` is the checklist); feedback comes back in rounds and each
round becomes its own PR.

Not built on purpose: i18n (the language setting was removed), a Prometheus
endpoint. Backlog: LLM selector self-repair, Strava chart-image upload
(render exists in the UI; the Strava upload flow is unverified territory,
decide the approach together with the maintainer first).

## Unverified against the real services — do not assume these are correct

- `internal/glucose/dexcom.go`: endpoints and payloads are from memory of
  `pydexcom`, not a live account.
- Email delivery (`internal/notify/email.go`; verified once against Gmail, the HTML look by eye), the weekly scheduler in a real week, the
  canary against a real edit page, and the Tasker/Shortcuts flows in
  `docs/triggers.md` have only been tested against mocks.

When a manual test reveals the real shape, fix the code AND delete the
corresponding line above — an item staying here after it's confirmed is
worse than not having the list.

## Hard rules

- **Never edit an applied migration** in `internal/migrations/`. Add a new
  numbered file instead (`004_...go` style), even for a one-field fix.
- **Never log or return a secret.** Strava cookies, Dexcom password, ntfy
  token, webhook secret, the encryption key: none of these may reach a log
  line, an `Event.Message`, or an HTTP error body. `internal/notify/ntfy.go`
  strips the URL from `url.Error` for this reason — follow that pattern for
  any new outbound client.
- **The remote sign-in browser (`internal/strava/remote.go`, served by
  `internal/gateway/ui/browser.go`) is a live browser on the server, driven by
  whoever holds the gateway's admin password.** Never log or persist its
  frames, key events or typed text, and never store anything but the Strava
  cookies it captures. Page loads are limited to Strava and its SSO providers
  (`ssoSites`); widening that list is a security decision. There is
  deliberately no stored-credential login: if you add one, that's a product
  change, ask first.
- **Only the gateway holds the Strava session.** Glucava must not get its own
  browser or cookies back. Gateway write endpoints need the write token and,
  for descriptions, the text the change was based on.
- **`internal/look` is what both web pages share** (fonts, the landscape drawing, the status chain). It must not assume glucose.
- **The gateway's web page (`internal/gateway/ui`) stands alone**: nothing in
  it may assume Glucava or glucose data. Every route except setup, login and
  static files goes through `signedIn`. Its CSS is Tailwind too: class strings
  are whole literals, and `make gateway-css` after changing them.
- **Activity ids are untrusted input** wherever they reach a URL, a SQL
  filter, or inline JS. Match `^\d+$` first (see `digits` in
  `internal/web/handlers.go`) and route inline JS string values through
  `jsQuote` (`internal/web/pages.go`).
- **PocketBase's own admin UI and REST API stay blocked** (`blockPocketBase`
  in `cmd/glucava/main.go`). Don't add a route under `/_/` or `/api/` to the
  Glucava UI; it would collide with that block. `GLUCAVA_ADMIN_UI=1` is the
  documented escape hatch, not a code change.
- **Never bypass the pre-write check.** `Processor.Process` refuses to write
  unless `render.PreservesText(existing, merged)` holds (only glucava's own
  block may change). It exists because a merge bug once duplicated blocks on
  a real activity. Restore and the manual "Overwrite description" button
  (`Activity.Overwrite`, offered only after `ErrUnsafeMerge`) are the two
  deliberate exceptions.
- **One rule set for settings.** A new setting needs: a migration, a
  `store.Config` field, an entry in `configKeys` and `Validate` in
  `internal/store/config.go` (this also makes it scriptable), and the form.
  Never validate in the web layer only. Secrets go in the vault
  (`internal/secrets/names.go`) and in `scriptableSecrets`, never in `Config`.
- **No hardcoded operational values.** Timings, URLs, selectors and the like
  belong in `cmd/glucava/tuning.go` or, for Strava page selectors,
  `cmd/strava-gateway/tools.go` (env, default = the old value, bad value
  stops the start) or in a setting. A new live glucose source is a
  `sourceBuilders` entry in `cmd/glucava/wire.go`.
- **Single user only.** `bootstrap.EnforceSingleUser` rejects a second
  `users` record on purpose. Don't route around it to "fix" a signup flow.
- **`main` requires a PR.** The ruleset has no admin bypass; the `check`
  status (vet+test+lint+vuln, `.github/workflows/ci.yml`) must pass. Branch
  first, never push to `main` directly.

## Commit and PR style

Conventional commits (`feat:`, `fix:`, `chore:`, `docs:`, `test:`). PR
descriptions are normal prose, not caveman/terse notes, since other people
read them. Attribution footers as instructed in the session (Claude commit
trailer / PR footer) — don't invent your own.

## Translations (i18n)

**Never add a user-visible string without a key.** Text a user reads (page text, toasts, notification and email text, PDF report, chart labels, weekday and month names) goes through `internal/i18n`: `t(pd, "key")` in pages, `s.tr(r).T("key")` in handlers and SSE patches, `tr.When/Num/List` for dates, numbers and lists. Add the key to `internal/i18n/locales/en.json` and `de.json` (informal "du") in the same change. Keys must be string literals (tables use `i18n.Key`, the lookup line `// i18n:dynamic`). `make i18n-check` fails on missing or unused keys and placeholder mismatches; files listed in `convertedFiles` (`internal/web/i18n_lint_test.go`) may not gain hard-coded English. Keep nav labels short (phone tab bar). The Strava description template is user text and stays untranslated. See [docs/TRANSLATING.md](docs/TRANSLATING.md).

## Frontend (Tailwind)

`internal/web/static/app.css` is generated: edit `input.css` or the class strings in `internal/web/*.go`, then run `make css` and commit the result (`make css-check` fails CI when it is stale). Class strings in Go must be whole literals; the scanner cannot see names built at run time. Never give one element both `comp()` and `Class()`. After UI changes run `make shot SHOTFLAGS=-matrix` against `make mock` and look at the PNGs.

## Report (Typst)

`internal/report` builds the PDF: a numeric model from `internal/analytics`, Go-drawn SVG charts (`svg.go`), the embedded template `report.typ` and the `typst` command line (`render.go`). It must not import `internal/web`; the handler is `internal/web/report.go`. Typst runs in a private temp dir with `--ignore-system-fonts` and only the embedded Inter subset (`fonts/`, OFL, see `fonts/VENDOR.md`), no packages, no network, a 30 s timeout, so the PDF is reproducible. Tests that need the binary skip when `typst` is not on the `PATH` (CI installs it, the Docker image ships it; both pin 0.15.1 with a sha256, keep them and the Dockerfile in step). To look at the layout: `REPORT_PNG_DIR=/tmp/pages go test ./internal/report -run Pages` and read the PNGs. Text in the template data must stay inside the font subset (Latin-1, en/em dash, minus, arrows, ellipsis): add a glyph to the subset before using a new symbol.

## Before you're done

`make check` (vet, test, lint, govulncheck) must pass, and `gofmt -l .`
must be empty. Prefer `make hooks` once per clone so this is automatic.
If you touched `internal/web`, run the real-browser flow check
(`make mock` in one terminal, `go run ./tools/shot -url http://127.0.0.1:8090 -flow`
in another, with `CHROME_PATH` set) — the Go test suite mocks Datastar/SSE
enough that a real rendering bug can still slip through it.
