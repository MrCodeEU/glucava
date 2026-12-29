.PHONY: help hooks css css-check build test vet i18n-check fmt lint vuln check mock demo dev run cli token dexcom shot mailshot site reset-mock reset-real clean gateway-build gateway gateway-sync gateway-token gateway-cookies gateway-image gateway-up gateway-down gateway-check gateway-photo gateway-probe gateway-list gateway-cookies-status gateway-secret gateway-css gateway-setup-code gateway-alone-up gateway-alone-down gateway-shot

SHELL := /bin/bash
BIN := glucava
# A tag name may hold shell characters, and recipes read VERSION as $$VERSION,
# never pasted into the command.
VERSION ?= $(shell { git describe --tags --always --dirty 2>/dev/null || echo dev; } | tr -cd 'A-Za-z0-9._+-')
PORT ?= 8090
ADDR ?= 127.0.0.1:$(PORT)
DEMO_PW ?= demo-password-123

# Real-mode settings (GLUCAVA_ADMIN_EMAIL, GLUCAVA_ADMIN_PASSWORD, CHROME_PATH,
# GLUCAVA_TRUSTED_PROXIES, ...) come from .env; copy .env.example. Plain KEY=value lines only.
-include .env
export

# Chrome for the Strava gateway and the browser tests. Set CHROME_PATH in .env when it is not on PATH.
CHROME_PATH ?= $(firstword $(shell command -v chromium chromium-browser google-chrome google-chrome-stable 2>/dev/null))
export CHROME_PATH

MOCK_DIR := .demo_data
REAL_DIR := .data
GATEWAY_BIN := strava-gateway
GATEWAY_DIR := gateway_data
GATEWAY_ADDR ?= 127.0.0.1:8091
DETAILS ?= 10
# Glucava (make run/dev) reaches Strava through a local gateway (make gateway).
# One GATEWAY_WRITE_TOKEN in .env is all the two need to share.
GLUCAVA_GATEWAY_URL ?= http://$(GATEWAY_ADDR)
GLUCAVA_GATEWAY_TOKEN ?= $(GATEWAY_WRITE_TOKEN)
GLUCAVA_GATEWAY_PUBLIC_URL ?= http://$(GATEWAY_ADDR)/strava

# Without a system Chrome, fall back to the one Playwright downloaded.
ifeq ($(strip $(CHROME_PATH)),)
CHROME_PATH := $(lastword $(sort $(wildcard $(HOME)/.cache/ms-playwright/chromium-*/chrome-linux*/chrome)))
endif

help: ## list the targets
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  make %-14s %s\n", $$1, $$2}'

## ---- run it -------------------------------------------------------------

mock: ## fake Strava/Dexcom data, nothing leaves the machine (login demo@example.test)
	env -u GLUCAVA_SECRET_KEY -u GLUCAVA_TRUSTED_PROXIES GLUCAVA_DEMO=1 GLUCAVA_ADMIN_EMAIL=demo@example.test GLUCAVA_ADMIN_PASSWORD=$(DEMO_PW) \
		go run ./cmd/glucava serve --dev=false --dir $(MOCK_DIR) --http $(ADDR)

demo: mock ## alias for mock

dev: ## REAL Strava/Dexcom, go run (rebuilds on each start), data in .data
	@test -n "$(GLUCAVA_ADMIN_EMAIL)" -o -d $(REAL_DIR) || { echo "first run needs GLUCAVA_ADMIN_EMAIL and GLUCAVA_ADMIN_PASSWORD in .env"; exit 1; }
	go run ./cmd/glucava serve --dev=false --dir $(REAL_DIR) --http $(ADDR)

run: build ## REAL Strava/Dexcom, built binary (closest to production), data in .data
	@test -n "$(GLUCAVA_ADMIN_EMAIL)" -o -d $(REAL_DIR) || { echo "first run needs GLUCAVA_ADMIN_EMAIL and GLUCAVA_ADMIN_PASSWORD in .env"; exit 1; }
	./$(BIN) serve --dev=false --dir $(REAL_DIR) --http $(ADDR)

## ---- talk to the real data dir (.data) without the server ----------------

cli: build ## any command: make cli ARGS="secrets status"
	./$(BIN) $(ARGS) --dir $(REAL_DIR)

token: build ## create a trigger token: make token NAME=phone
	@test -n "$(NAME)" || { echo "usage: make token NAME=<label>"; exit 1; }
	./$(BIN) token create $(NAME) --dir $(REAL_DIR)

dexcom: build ## store Dexcom login: make dexcom DEXCOM_USER=me REGION=ous  (password is prompted)
	@test -n "$(DEXCOM_USER)" -a -n "$(REGION)" || { echo "usage: make dexcom DEXCOM_USER=<name> REGION=us|ous|jp"; exit 1; }
	@read -rs -p "Dexcom password: " pw; echo; printf '%s\n' "$$pw" | ./$(BIN) dexcom set "$(DEXCOM_USER)" --region $(REGION) --dir $(REAL_DIR)

glucose-import: build ## import a CGM export: make glucose-import FILE=export.csv FORMAT=libre [SOURCE=libre]
	@test -n "$(FILE)" -a -n "$(FORMAT)" || { echo "usage: make glucose-import FILE=<path> FORMAT=libre|nightscout [SOURCE=label]"; exit 1; }
	./$(BIN) glucose import $(FILE) --format $(FORMAT) --source "$(if $(SOURCE),$(SOURCE),$(FORMAT))" --dir $(REAL_DIR)

shot: ## screenshots of a running mock into ./shots (needs CHROME_PATH); SHOTFLAGS=-matrix for every page x 2 widths x 2 themes
	go run ./tools/shot -url http://$(ADDR) -out shots -password $(DEMO_PW) $(SHOTFLAGS)

gateway-shot: ## screenshots of the gateway with made-up data into docs/img (needs CHROME_PATH)
	go run ./tools/gwshot -out docs/img

mailshot: ## render sample notification emails to docs/img (needs CHROME_PATH)
	go run ./tools/mailshot -out docs/img

site: ## preview the project site on http://127.0.0.1:8000 (docs/site + docs/img)
	rm -rf .site && mkdir .site && cp -r docs/site/. .site/ && cp -r docs/img .site/img
	@echo "http://127.0.0.1:8000"; cd .site && python3 -m http.server 8000 --bind 127.0.0.1

## ---- Strava gateway -------------------------------------------------------

gateway-build: ## compile ./strava-gateway
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.buildID=$$VERSION" -o $(GATEWAY_BIN) ./cmd/strava-gateway

gateway: gateway-build ## run the gateway and its web page on GATEWAY_ADDR
	./$(GATEWAY_BIN) serve --dir $(GATEWAY_DIR) --http $(GATEWAY_ADDR) --details $(DETAILS)

gateway-sync: gateway-build ## one sync now: make gateway-sync [DETAILS=10]
	./$(GATEWAY_BIN) sync --dir $(GATEWAY_DIR) --details $(DETAILS)

gateway-token: gateway-build ## new API token: make gateway-token [WRITE=1] [NAME=..]
	./$(GATEWAY_BIN) token $(if $(filter 1,$(WRITE)),--write) $(if $(NAME),--name "$(NAME)") --dir $(GATEWAY_DIR)

gateway-setup-code: ## print the first-run setup code
	@cat $(GATEWAY_DIR)/setup-code

gateway-cookies: gateway-build ## import cookies: make gateway-cookies FILE=cookies.json
	@test -n "$(FILE)" || { echo "usage: make gateway-cookies FILE=cookies.json"; exit 1; }
	./$(GATEWAY_BIN) cookies $(FILE) --dir $(GATEWAY_DIR)

gateway-check: gateway-build ## dry run, never saves: make gateway-check [ID=12345]
	./$(GATEWAY_BIN) check $(ID) --dir $(GATEWAY_DIR)

gateway-photo: gateway-build ## dry run of the photo upload, never saves: make gateway-photo ID=12345
	@test -n "$(ID)" || { echo "usage: make gateway-photo ID=<activity id>"; exit 1; }
	./$(GATEWAY_BIN) check $(ID) --photo --screenshot $(or $(SHOT),/tmp/glucava-photo.png) --dir $(GATEWAY_DIR)

gateway-probe: gateway-build ## which data does the web session serve? make gateway-probe [ID=12345]
	./$(GATEWAY_BIN) probe $(ID) --dir $(GATEWAY_DIR)

gateway-list: gateway-build ## raw recent-activities JSON
	./$(GATEWAY_BIN) list --raw --dir $(GATEWAY_DIR)

gateway-cookies-status: gateway-build ## stored cookie names and expiry
	./$(GATEWAY_BIN) status --dir $(GATEWAY_DIR)

gateway-secret: ## print a random value for GATEWAY_WRITE_TOKEN
	@openssl rand -base64 32

gateway-alone-up: ## run only the gateway in a container, without Glucava
	docker compose -f docker-compose.gateway.yml up -d --build

gateway-alone-down: ## stop it (its data volume stays)
	docker compose -f docker-compose.gateway.yml down

gateway-image: ## build the container image strava-gateway:dev
	docker build -f Dockerfile.gateway -t strava-gateway:dev .

gateway-up: ## run the gateway with docker compose
	docker compose up -d --build gateway

gateway-down: ## stop the compose gateway
	docker compose stop gateway

## ---- frontend (Tailwind) -------------------------------------------------
# Tailwind v4 standalone CLI, pinned and checksum-verified, kept in .bin/.
# The generated internal/web/static/app.css is committed, so go build, go run
# and the Dockerfile never need Tailwind. Run `make css` after changing
# input.css or any class string in internal/web/*.go.

TAILWIND_VERSION := v4.3.3
TAILWIND_ARCH := $(shell uname -s | tr A-Z a-z | sed 's/darwin/macos/')-$(shell uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/')
TAILWIND_SHA256_linux-x64 := dc61b3ac6b8c9ca874c0cc4c57b2409791a64c5540404ca5f5367360babc313a
TAILWIND_SHA256_linux-arm64 := 55fd0b241214eff3de1e8ee4f22796662f2d2e7a49bcfca7477cfd0bac398195
TAILWIND_SHA256_macos-arm64 := cdf646702987a743464dff4d9c60fd4480d1c1e73dd819a9a67f1078815dce9d
TAILWIND_SHA256_macos-x64 := 7922e0953f2110c05976e3bf58f14e643d90427575e766b7d433f5f80cbee7e1
TAILWIND_BIN := .bin/tailwindcss-$(TAILWIND_VERSION)-$(TAILWIND_ARCH)
CSS_IN := internal/web/static/input.css
CSS_OUT := internal/web/static/app.css

$(TAILWIND_BIN):
	@test -n "$(TAILWIND_ARCH)" || { echo "no Tailwind binary for this platform"; exit 1; }
	mkdir -p .bin
	curl -fsSL -o $@.tmp https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/tailwindcss-$(TAILWIND_ARCH)
	echo "$(TAILWIND_SHA256_$(TAILWIND_ARCH))  $@.tmp" | sha256sum -c - || { rm -f $@.tmp; exit 1; }
	chmod +x $@.tmp && mv $@.tmp $@

GATEWAY_CSS_IN := internal/gateway/ui/static/input.css
GATEWAY_CSS_OUT := internal/gateway/ui/static/app.css

css: $(TAILWIND_BIN) ## rebuild internal/web/static/app.css from input.css (Tailwind v4, commit the result)
	$(TAILWIND_BIN) -i $(CSS_IN) -o $(CSS_OUT) --minify

gateway-css: $(TAILWIND_BIN) ## rebuild the gateway's app.css (commit the result)
	$(TAILWIND_BIN) -i $(GATEWAY_CSS_IN) -o $(GATEWAY_CSS_OUT) --minify

css-check: css gateway-css ## fail if a committed app.css is stale (CI)
	@git diff --exit-code -- $(CSS_OUT) $(GATEWAY_CSS_OUT) || { echo "app.css is stale: run 'make css gateway-css' and commit it"; exit 1; }

## ---- quality ------------------------------------------------------------

build: ## compile ./glucava
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.buildID=$$VERSION" -o $(BIN) ./cmd/glucava

test: ## unit tests with the race detector
	go test -race -timeout 25m ./...

vet:
	go vet ./...

i18n-check: ## translation keys vs locale files (missing keys warn, everything else fails)
	go run ./tools/i18n check
	go run ./tools/i18n

fmt: ## gofmt everything
	gofmt -w .

lint:
	golangci-lint run

vuln: ## govulncheck
	go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...

check: vet test lint vuln ## everything CI runs

hooks: ## enable the tracked git hooks (pre-commit: fmt, vet, lint; pre-push: tests, govulncheck)
	git config core.hooksPath .githooks

## ---- cleanup ------------------------------------------------------------

reset-mock: ## delete the mock data dir
	rm -rf $(MOCK_DIR)

reset-real: ## delete the REAL data dir (needs CONFIRM=1)
	@test "$(CONFIRM)" = 1 || { echo "this deletes $(REAL_DIR), including stored credentials. Repeat with CONFIRM=1"; exit 1; }
	rm -rf $(REAL_DIR)

clean: ## remove build output, mock data and screenshots (keeps .data)
	rm -rf $(BIN) $(GATEWAY_BIN) $(MOCK_DIR) shots .bin
