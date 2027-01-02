SHELL := /bin/bash
.DEFAULT_GOAL := help

MISE := $(or $(shell command -v mise 2>/dev/null),$(firstword $(wildcard $(HOME)/.local/bin/mise $(HOME)/.local/share/mise/bin/mise)))
MISE_BIN_PATHS := $(if $(MISE),$(strip $(shell $(MISE) bin-paths 2>/dev/null)))
ifneq ($(MISE_BIN_PATHS),)
export PATH := $(subst $(eval) ,:,$(MISE_BIN_PATHS)):$(PATH)
endif

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X example.com/packhouse/internal/buildinfo.Version=$(VERSION) -X example.com/packhouse/internal/buildinfo.Commit=$(COMMIT)

DOCKER_CANDIDATES := $(HOME)/.orbstack/bin/docker /Applications/OrbStack.app/Contents/MacOS/xbin/docker \
	/usr/local/bin/docker /opt/homebrew/bin/docker /Applications/Docker.app/Contents/Resources/bin/docker
DOCKER_ON_PATH := $(shell command -v docker 2>/dev/null)
DOCKER := $(or $(DOCKER_ON_PATH),$(firstword $(wildcard $(DOCKER_CANDIDATES))))
ifneq ($(DOCKER),)
ifeq ($(DOCKER_ON_PATH),)
export PATH := $(PATH):$(patsubst %/,%,$(dir $(DOCKER)))
endif
endif
DEPS ?= $(if $(DOCKER),compose,native)
DB ?=
DEV_DB := $(or $(DB),postgres)
INTEGRATION_DBS := $(or $(DB),postgres mysql)
DEV_MYSQL_DSN := packhouse:packhouse@tcp(127.0.0.1:3306)/packhouse
FORMAT ?=
FORMATS := $(if $(FORMAT),$(FORMAT),$(notdir $(wildcard test/e2e/formats/*)))
DEV_CONFIG ?= dev/packhouse.dev.yaml
BOOTSTRAP_ADMIN_PASSWORD ?= admin-dev-password

export PKG_TEST_POSTGRES_DSN ?= postgres://packhouse:packhouse@127.0.0.1:5432/postgres?sslmode=disable
export PKG_TEST_S3_ENDPOINT ?= http://127.0.0.1:8333
export PKG_TEST_S3_ACCESS_KEY ?= packhouse
export PKG_TEST_S3_SECRET_KEY ?= packhouse-dev-secret
export PKG_TEST_MYSQL_DSN ?= packhouse:packhouse@tcp(127.0.0.1:3306)/

GO_COVERPKG := ./internal/...
BIN := bin/packhouse
PACKHOUSE_ENV := $(if $(filter mysql,$(DEV_DB)),PKG_DATABASE_DRIVER=mysql PKG_DATABASE_DSN='$(DEV_MYSQL_DSN)')
PACKHOUSE := $(PACKHOUSE_ENV) go run ./cmd/packhouse --config $(DEV_CONFIG)

.PHONY: help setup dev deps-up down reset gen fmt lint lint-go lint-web test test-go test-web \
	test-integration test-e2e test-e2e-ci test-upgrade test-rolling-upgrade test-deploy test-plans test-faults test-nexus test-portal-e2e try cover cover-unit cover-integration cover-report verify verify-push check build build-web build-go migrate-new list-formats \
	migrate bootstrap gen-check tidy-check api-compat lint-shell lint-workflows lint-monitoring vulncheck release release-snapshot

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

setup: ## Install pinned tools and dependencies, install git hooks
	@test -n "$(MISE)" || { echo "mise is required: curl -fsSL https://mise.run | sh" >&2; exit 1; }
	$(MISE) trust --quiet
	$(MISE) install
	$(MISE) exec -- go mod download
	$(MISE) exec -- pnpm install --frozen-lockfile
	$(MISE) exec -- lefthook install

deps-up: ## Start PostgreSQL, MySQL and SeaweedFS (DEPS=compose|native)
ifeq ($(DEPS),compose)
	$(DOCKER) compose up -d --wait
else
	@echo "docker not found, starting native databases and SeaweedFS (DEPS=native); install OrbStack or Docker Desktop to use compose.yaml instead" >&2
	DB=$(DEV_DB) dev/native.sh up
endif

down: ## Stop development dependencies
ifeq ($(DEPS),compose)
	$(DOCKER) compose down
else
	dev/native.sh down
endif

reset: ## Wipe development data and start again
ifeq ($(DEPS),compose)
	$(DOCKER) compose down -v
	$(DOCKER) compose up -d --wait
else
	DB=$(DEV_DB) dev/native.sh reset
endif

migrate: ## Apply database migrations to the development database
	$(PACKHOUSE) migrate

bootstrap: ## Create buckets, the admin account and sample repositories
	PKG_BOOTSTRAP_ADMIN_PASSWORD=$(BOOTSTRAP_ADMIN_PASSWORD) $(PACKHOUSE) bootstrap --create-buckets --default-repositories

dev: deps-up migrate bootstrap ## Start the full development environment
	@trap 'kill 0' EXIT; \
	$(PACKHOUSE) serve & \
	pnpm --dir web dev & \
	wait

gen: ## Generate server and client code from the OpenAPI spec
	go tool oapi-codegen -config internal/api/gen/config.yaml api/openapi.yaml
	pnpm --dir web gen

gen-check: gen ## Verify generated code is up to date
	git diff --exit-code -- internal/api/gen web/src/api

tidy-check: ## Verify go.mod and go.sum are tidy
	go mod tidy -diff

fmt: ## Format Go and frontend code
	golangci-lint fmt ./...
	pnpm --dir web fmt

lint: lint-go lint-web lint-shell lint-workflows lint-monitoring ## Run all static checks
	go run ./tools/commentlint .

lint-shell: ## shellcheck the deployment, test and development scripts
	shellcheck -x $$(git ls-files '*.sh')

lint-workflows: ## actionlint the GitHub Actions workflows
	actionlint

lint-monitoring: ## promtool checks for the Prometheus configuration, alert rules and their tests
	promtool check config deploy/monitoring/prometheus.yml
	promtool check rules deploy/monitoring/alerts.yml
	promtool test rules deploy/monitoring/alerts_test.yml

lint-go:
	golangci-lint run --build-tags integration ./...

lint-web:
	pnpm --dir web lint

test: test-go test-web ## Unit tests for backend and frontend

test-go:
	go test -race -shuffle=on ./...

test-web:
	pnpm --dir web test

test-integration: ## Integration tests against S3 and both databases (DB=postgres|mysql for one)
	@set -e; for db in $(INTEGRATION_DBS); do echo "== $$db"; PKG_TEST_DB=$$db go test -race -tags integration -count=1 ./...; done

test-e2e: ## Protocol end-to-end tests against a running server (FORMAT=...)
	@for f in $(FORMATS); do echo "== $$f"; test/e2e/formats/$$f/run.sh || exit 1; done

test-e2e-ci: ## Start bin/packhouse on a fresh database (DB=postgres|mysql) and run the end-to-end scenarios (FORMAT=...)
	DB=$(DEV_DB) FORMAT="$(FORMAT)" test/e2e/ci.sh

test-upgrade: ## Serve an older release, publish, migrate with bin/packhouse, switch binaries and verify (DB= FORMAT= UPGRADE_FROM=)
	DB=$(DEV_DB) FORMAT="$(FORMAT)" UPGRADE_FROM="$(UPGRADE_FROM)" test/upgrade/run.sh

test-rolling-upgrade: ## Two replicas of an older release, migrate, replace them one by one under download and publish traffic (DB= UPGRADE_FROM=)
	DB=$(DEV_DB) UPGRADE_FROM="$(UPGRADE_FROM)" test/upgrade/rolling.sh

test-plans: ## Fill about 100k rows and fail on request path queries that scan a large table (DB=postgres|mysql for one, FORMAT=...)
	@set -e; for db in $(INTEGRATION_DBS); do echo "== $$db"; PKG_TEST_DB=$$db PKG_TEST_PLANS=1 go test -tags integration -count=1 -timeout 30m -run TestQueryPlans $(if $(FORMAT),$(foreach f,$(FORMAT),./internal/adapter/$(if $(filter go,$(f)),gomod,$(f))/),./internal/adapter/...); done

test-faults: ## Database, S3, upstream, SSO and replica failures against in-process replicas (DB=postgres|mysql for one)
	@set -e; for db in $(INTEGRATION_DBS); do echo "== $$db"; PKG_TEST_DB=$$db PKG_TEST_FAULTS=1 go test -race -tags integration -count=1 -run 'TestFault|TestReplicas' ./internal/app/; done

test-nexus: ## Seed a real Nexus container, then check passthrough, migration jobs, dual read, local and rollback with bin/packhouse (DB= NEXUS_IMAGE= NEXUS_URL= NEXUS_KEEP=1)
	DB=$(DEV_DB) test/nexus/run.sh

test-portal-e2e: ## Start bin/packhouse on a fresh database and run the Playwright portal tests in Chromium (needs make build and playwright install chromium)
	DB=$(DEV_DB) test/portal/run.sh

test-deploy: ## Install, upgrade and roll back the dist/ package with systemd in a container (needs Docker and make release-snapshot)
	DOCKER="$(DOCKER)" test/deploy/run.sh

api-compat: ## Fail on incompatible /api/v1 changes since BASE (default: merge base with origin/main) unless a commit is marked breaking
	BASE="$(BASE)" dev/api-compat.sh

vulncheck: ## Scan Go and portal dependencies for known vulnerabilities
	go tool govulncheck ./...
	osv-scanner scan source --lockfile go.mod --lockfile pnpm-lock.yaml

try: ## Upload sample packages and resolve them like an application (FORMAT= COUNT= PUBLIC= RUNNER= PKG_URL=)
	@DOCKER="$(DOCKER)" FORMAT="$(FORMAT)" COUNT="$(COUNT)" PUBLIC="$(PUBLIC)" RUNNER="$(RUNNER)" dev/try/run.sh

cover: ## Unit and integration tests with coverage, merged and checked against coverage.thresholds
	rm -rf coverage
	$(MAKE) cover-unit cover-integration cover-report

cover-unit: ## Go unit tests with -race and coverage, then frontend tests with coverage
	rm -rf coverage/unit && mkdir -p coverage/unit
	go test -race -shuffle=on -cover -coverpkg=$(GO_COVERPKG) ./... -args -test.gocoverdir=$(CURDIR)/coverage/unit
	pnpm --dir web test:cover

cover-integration: ## Integration tests with coverage (DB=postgres|mysql for one)
	@set -e; for db in $(INTEGRATION_DBS); do echo "== $$db"; rm -rf coverage/integration-$$db && mkdir -p coverage/integration-$$db; \
		PKG_TEST_DB=$$db go test -count=1 -tags integration -cover -covermode=atomic -coverpkg=$(GO_COVERPKG) ./... -args -test.gocoverdir=$(CURDIR)/coverage/integration-$$db; done

cover-report: ## Merge the coverage directories under coverage/ and check coverage.thresholds
	go tool covdata textfmt -i=$$(ls -d coverage/unit coverage/integration-* | paste -sd, -) -o coverage/go.out
	go run ./tools/covercheck coverage/go.out coverage.thresholds

verify: ## Check only what changed since origin/main: lint, unit and integration tests of affected packages (DB= BASE= DEPENDENTS=0)
	@DB="$(or $(DB),mysql)" BASE="$(BASE)" DEPENDENTS="$(DEPENDENTS)" dev/verify.sh

verify-push: ## Fast check run by the pre-push hook: lint and unit tests of changed packages, portal tests related to the change, no integration tests
	@BASE="$(BASE)" DEPENDENTS=0 INTEGRATION=0 WEB_TESTS=changed dev/verify.sh

check: tidy-check gen-check lint cover ## Everything CI runs on push

build: build-web build-go ## Build the single binary with the embedded portal

build-web:
	pnpm --dir web build

build-go:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/packhouse

release: ## Cut a release on main: check CI, version and CHANGELOG with git-cliff, tag, build dist/ with GoReleaser (VERSION= FORCE=1)
	@RELEASE_VERSION="$(if $(filter command line,$(origin VERSION)),$(VERSION))" FORCE="$(FORCE)" dev/release.sh release

release-snapshot: ## Build the deployment packages and checksums into dist/ without tagging
	dev/release.sh snapshot

migrate-new: ## Create an empty migration in every database directory (NAME=...)
	@test -n "$(NAME)" || { echo "NAME is required" >&2; exit 1; }
	@n=$$(ls migrations/postgres | sed -n 's/^\([0-9]\{5\}\)_.*/\1/p' | sort | tail -1); \
	next=$$(printf '%05d' $$((10#$${n:-0} + 1))); \
	for d in migrations/*/; do \
	  printf -- '-- +goose Up\n\n-- +goose Down\n' > "$$d$${next}_$(NAME).sql"; \
	  echo "created $$d$${next}_$(NAME).sql"; \
	done

list-formats: ## List protocol formats that have end-to-end tests
	@for f in $(FORMATS); do echo $$f; done
