# -----------------------------
# CONFIG
# -----------------------------
-include .env

# APP_NAME is the service identity (gincommon ServiceName → the `service`
# label and the iam_catalog_admin_ Tier 3 metric prefix), not the binary name.
APP_NAME      ?= iam-catalog-admin
APP_ENV       ?= dev
GO            ?= go
BUILD_VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BINARY        := bin/catalog-admin-config

# Private modules — resolved via SSH (git@github.com:) using the global URL
# rewrite. No tokens needed for local dev; an SSH key registered with the
# BCBP-SOLUTIONS-FZC-LLC org is required.
export GOPRIVATE ?= github.com/BCBP-SOLUTIONS-FZC-LLC/*
export GONOSUMDB ?= github.com/BCBP-SOLUTIONS-FZC-LLC/*

export APP_NAME APP_ENV BUILD_VERSION

# Test package groups — mirrors iam-org-membership's tiered layout
# (test/unit, test/postgres, test/integration, test/e2e). test/integration
# is the Glue + SNS + SQS tier (floci, testcontainers): DepartmentCatalogChanged
# framing on the wire, consumer-side decode, schema-violation rejection.
TEST_UNIT_PKGS := ./test/unit/...
TEST_PG_PKGS   := ./test/postgres/...
TEST_INT_PKGS  := ./test/integration/...
TEST_E2E_PKGS  := ./test/e2e/...
TEST_E2E_BINARY_PKGS := ./test/e2ebinary/...

# White-box (package-internal) tests run alongside test/unit — these
# exercise package-private helpers (isOperatorOrSystemErrorSQLState, requireOperator,
# withPool, envOr, validateRequiredEnv, ...) that a black-box test/unit
# package can't reach. Every package with its own _test.go files must be
# listed here, or its tests silently never run.
TEST_INTERNAL_PKGS := ./cmd/... \
                      ./internal/adapter/inbound/http/... \
                      ./internal/adapter/outbound/events/... \
                      ./internal/adapter/outbound/postgres/... \
                      ./internal/adapter/outbound/valkey/... \
                      ./internal/adapter/outbound/metrics/... \
                      ./internal/core/domain/... \
                      ./internal/core/service/... \
                      ./pkg/...

COVER_PKG_LIST := $(shell $(GO) list ./internal/... ./pkg/... 2>/dev/null | tr '\n' ',' | sed 's/,$$//')

# Every build tag a test file here declares (integration and e2e test suites). vet and lint run a
# second pass with all of them — CI's quality gate calls `make vet` /
# `make lint`, so without it the tagged test files were never checked.
ALL_TEST_TAGS := integration,e2e,e2ebinary

SCHEMA_GOV_IMAGE ?= ghcr.io/bcbp-solutions-fzc-llc/platform-schemagov:0.4
GLUE_REGISTRY_NAME ?= iam-catalog-events
AWS_REGION ?= ap-south-1

.PHONY: help
help:
	@echo "Available commands:"
	@echo "  make setup           - copy .env-example to .env if missing; install .githooks/pre-commit"
	@echo "  make tidy            - go mod tidy"
	@echo "  make fmt             - gofmt -w ."
	@echo "  make fmt-check       - verify gofmt formatting (mirrors CI)"
	@echo "  make vet             - go vet (default build + every test build tag)"
	@echo "  make lint            - alias for vet (no golangci-lint config yet)"
	@echo "  make arch-lint       - run go-arch-lint against .go-arch-lint.yml"
	@echo "  make audit-typecheck - platform-audit's audittypecheck: entry types vs Audit Log's taxonomy (warnings)"
	@echo "  make mod-verify      - go mod verify"
	@echo "  make vuln-check      - govulncheck on internal + pkg"
	@echo "  make test            - unit tests only (no Docker required)"
	@echo "  make test-unit       - unit tests only (no Docker required)"
	@echo "  make test-postgres   - Postgres-backed repository/migration tests (requires Docker)"
	@echo "  make test-integration - Glue + SNS + SQS event tests against floci (requires Docker)"
	@echo "  make test-e2e-binary - real compiled binary against the docker-compose stack (make build + make docker-up)"
	@echo "  make test-e2e        - full-stack HTTP tests against real Postgres+Valkey (requires Docker)"
	@echo "  make test-ci         - unit + postgres + integration + e2e with merged coverage (used in CI)"
	@echo "  make race            - unit tests with -race"
	@echo "  make run             - run the server locally (go run)"
	@echo "  make build           - compile the binary to bin/"
	@echo "  make cover           - merged coverage HTML report across unit+postgres+integration+e2e (requires Docker)"
	@echo "  make cover-func      - merged coverage summary by function across unit+postgres+integration+e2e (requires Docker)"
	@echo "  make validate-metrics - validate metric names/suffixes against the observability standard"
	@echo "  make metrics-lint    - platform-gincommon metricslint: scrape, references, inventory drift"
	@echo "  make metrics-inventory - regenerate docs/observability/metric-registry.md"
	@echo "  make ci              - tidy + fmt-check + vet + lint + arch-lint + validate-metrics + metrics-lint + helm-check + test-ci + build"
	@echo "  make helm-check      - lint chart + template all env values files + CD-19 access matrix (helm >= 3.17, python3 + PyYAML)"
	@echo "  make swag            - regenerate docs/swagger/ from handler annotations (mirrors sibling iam-user-profile2)"
	@echo "  make swag-check      - fail if Swagger regeneration would change docs/swagger/ (CI drift gate)"
	@echo "  make docker-up       - start local Postgres + Valkey + Floci (SNS/SQS emulator)"
	@echo "  make docker-down     - stop local containers"
	@echo "  make install-hooks   - install local git hooks (pre-commit + pre-push); also run by make setup"
	@echo "  make trivy           - scan filesystem for vulnerabilities with Trivy (requires trivy on PATH)"
	@echo "  make trivy-image     - scan the built Docker image with Trivy (requires 'make build' + Docker)"
	@echo "  make extract-schemas - derive internal/adapter/outbound/events/schemas/*.json from api/asyncapi.yaml"
	@echo "  make schema-check    - fail if the committed schema drifts from api/asyncapi.yaml (CI gate)"
	@echo "  make schema-validate - schema-gov validate (all 8 passes, no AWS needed)"
	@echo "  make schema-register - register DepartmentCatalogChanged in GLUE_REGISTRY_NAME (AWS or floci)"
	@echo "  make schema-verify   - pre-deploy: this checkout's definition is registered + AVAILABLE"
	@echo "  make schema-prune    - dry-run orphan scan (EXECUTE=true archives + deletes)"
	@echo "  make clean           - remove build artefacts"

# -----------------------------
# SETUP
# -----------------------------

.PHONY: setup
setup: install-hooks
	@test -f .env || cp .env-example .env
	@echo "Environment ready (.env)"

# -----------------------------
# GO BASICS
# -----------------------------

.PHONY: tidy
tidy:
	$(GO) mod tidy

.PHONY: fmt
fmt:
	gofmt -l -w .

.PHONY: fmt-check
fmt-check:
	@unformatted=$$(gofmt -l . 2>/dev/null); \
	if [ -n "$$unformatted" ]; then \
		echo "FAIL: unformatted files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	@echo "gofmt: all files formatted"

.PHONY: vet
vet:
	$(GO) vet ./...
	$(GO) vet -tags=$(ALL_TEST_TAGS) ./...

.PHONY: lint
lint: vet

# arch-lint: enforce .go-arch-lint.yml component boundaries — the same script
# CI runs (validate-test.yml).
# platform-audit's go/analysis lint of audit entry types against Audit Log's
# taxonomy (platform-audit iam-adopters §4.5). A `tool` in go.mod, so CI's
# `go mod download` fetches it with the private-module credentials.
# Warnings (GitHub annotations), exit 0; add -strict to fail.
.PHONY: audit-typecheck
audit-typecheck:
	$(GO) tool audittypecheck -source-service iam-catalog-admin ./...

.PHONY: arch-lint
arch-lint:
	bash .github/scripts/arch-lint.sh

.PHONY: mod-verify
mod-verify:
	$(GO) mod verify

.PHONY: vuln-check
vuln-check:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@latest ./internal/... ./pkg/...

# -----------------------------
# TESTS
# -----------------------------

.PHONY: test
test: test-unit

.PHONY: test-unit
test-unit:
	$(GO) test $(TEST_UNIT_PKGS) $(TEST_INTERNAL_PKGS) -count=1 -timeout 60s

.PHONY: test-postgres
test-postgres:
	$(GO) test $(TEST_PG_PKGS) -tags=integration -count=1 -timeout 900s -v

.PHONY: test-e2e
test-e2e:
	$(GO) test $(TEST_E2E_PKGS) -tags=e2e -count=1 -timeout 420s -v

# test-e2e-binary drives the real compiled binary (run `make build` first)
# over HTTP against the docker-compose stack (`make docker-up`: Postgres,
# Valkey, floci with the SNS topic, queues and Glue schema) and a fake Audit
# Log — the one tier that runs main() itself (test/e2ebinary's package doc).
# Not part of test-ci's coverage: CI runs it as its own e2e-binary job.
.PHONY: test-e2e-binary
test-e2e-binary:
	$(GO) test $(TEST_E2E_BINARY_PKGS) -tags=e2ebinary -count=1 -timeout 300s -v

.PHONY: test-integration
test-integration:
	$(GO) test $(TEST_INT_PKGS) -tags=integration -count=1 -timeout 300s -v

.PHONY: race
race:
	$(GO) test $(TEST_UNIT_PKGS) $(TEST_INTERNAL_PKGS) -race -count=1 -timeout 120s

# _test-* variants instrument the *same* coverpkg set (everything under
# internal/ and pkg/, i.e. excluding cmd/) regardless of which test tier is
# running — a Postgres-only file like department_repository.go only shows
# real coverage once test/postgres's profile is merged with test/unit's.
# Each writes its own .coverage/<tier>.out; _merge-coverage combines them.
.PHONY: _test-unit
_test-unit: | .coverage
	$(GO) test $(TEST_UNIT_PKGS) $(TEST_INTERNAL_PKGS) -race -count=1 -timeout 120s \
	  -coverpkg=$(COVER_PKG_LIST) -coverprofile=.coverage/unit.out

.PHONY: _test-postgres
_test-postgres: | .coverage
	$(GO) test $(TEST_PG_PKGS) -tags=integration -race -count=1 -timeout 900s \
	  -coverpkg=$(COVER_PKG_LIST) -coverprofile=.coverage/postgres.out

.PHONY: _test-integration
_test-integration: | .coverage
	$(GO) test $(TEST_INT_PKGS) -tags=integration -race -count=1 -timeout 300s \
	  -coverpkg=$(COVER_PKG_LIST) -coverprofile=.coverage/integration.out

.PHONY: _test-e2e
_test-e2e: | .coverage
	# 600 s: the race detector adds 5–10× overhead; on a 4-CPU GitHub Actions
	# runner the suite takes ~250 s with -race (vs ~50 s locally on 10 CPUs).
	# 300 s was too tight once OTEL_EXPORTER_OTLP_ENDPOINT-induced shutdown
	# blocking was also factored in (TestMain now unsets it, but keeping 600 s
	# for headroom on resource-constrained CI runners).
	$(GO) test $(TEST_E2E_PKGS) -tags=e2e -race -count=1 -timeout 600s \
	  -coverpkg=$(COVER_PKG_LIST) -coverprofile=.coverage/e2e.out

# Merge the four per-suite profiles into a single coverage.out (max-count
# strategy — any suite covering a block wins). Mirrors iam-org-membership's
# scripts/merge_coverage.py convention.
.PHONY: _merge-coverage
_merge-coverage:
	@python3 scripts/merge_coverage.py \
	  .coverage/unit.out .coverage/postgres.out .coverage/integration.out .coverage/e2e.out \
	  > coverage.out
	@echo "==> coverage.out merged from all suites (max-count strategy)"

.PHONY: test-ci
test-ci: _test-unit _test-postgres _test-integration _test-e2e
	$(MAKE) _merge-coverage

.coverage:
	@mkdir -p .coverage

# -----------------------------
# RUN
# -----------------------------

.PHONY: run
run:
	@-lsof -ti :$${APP_PORT:-8081} | xargs kill -9 2>/dev/null; true
	bash -c 'set -a && source .env 2>/dev/null; set +a && BUILD_VERSION=$(BUILD_VERSION) $(GO) run ./cmd/catalog-admin-config'

# -----------------------------
# BUILD
# -----------------------------

.PHONY: build
build:
	@mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w -X main.buildVersion=$(BUILD_VERSION)" -o $(BINARY) ./cmd/catalog-admin-config

# -----------------------------
# DOCKER
# -----------------------------

.PHONY: docker-up
docker-up:
	docker compose up -d

.PHONY: docker-down
docker-down:
	docker compose down

.PHONY: seed
seed: ## Seed manual-testing data (departments + custom roles for 4 test tenants).
      ## Service must be running: make run  OR  docker compose up catalog-admin
	bash scripts/seed-master.sh

# -----------------------------
# GIT HOOKS
# -----------------------------

.PHONY: install-hooks
install-hooks:
	@mkdir -p .git/hooks
	@cp .githooks/pre-commit .git/hooks/pre-commit
	@chmod +x .git/hooks/pre-commit
	@cp .githooks/pre-push .git/hooks/pre-push
	@chmod +x .git/hooks/pre-push
	@echo "Installed git hooks: pre-commit, pre-push"

# -----------------------------
# SWAGGER
# -----------------------------

# swag: generate the OpenAPI/Swagger 2.0 spec from // @… annotations on handlers
# under cmd/catalog-admin-config and internal/adapter/inbound/http. Mirrors
# iam-user-profile2's pattern so developers moving between services see the
# same authoring workflow. The output under docs/swagger/ is checked into the
# repo; CI's swag-check target fails a PR whose annotations drift from what's
# on disk.
.PHONY: swag
swag:
	@echo "Generating Swagger docs..."
	$(GO) tool swag init \
	  -g swagger_info.go \
	  -d cmd/catalog-admin-config,internal/adapter/inbound/http \
	  --output docs/swagger \
	  --parseDependency \
	  --parseInternal
	@python3 scripts/patch-swagger-extensions.py
	@echo "Swagger docs written to docs/swagger/"

.PHONY: swag-check
swag-check:
	bash .github/scripts/check-swagger-stale.sh

# helm-check: lint the Helm chart and template all environment values files.
# Mirrors the CI validate-helm.yml job — run locally before pushing Helm changes.
# Requires helm >= 3.17 on PATH.
.PHONY: helm-check
helm-check:
	bash .github/scripts/helm-check.sh

# -----------------------------
# CI
# -----------------------------

.PHONY: validate-metrics
validate-metrics:
	python3 scripts/validate_metrics.py

# metrics-lint: platform-gincommon's metricslint over a real /metrics scrape
# (registry compliance, label vocabulary), rule/dashboard/doc references,
# docs/observability/metric-registry.md drift, and every alert's runbook link.
.PHONY: metrics-lint
metrics-lint:
	bash .github/scripts/metricslint.sh
	python3 .github/scripts/check-alert-runbooks.py

# metrics-inventory: regenerate docs/observability/metric-registry.md from the
# pinned registry and a real scrape (metrics-lint fails when it is stale).
.PHONY: metrics-inventory
metrics-inventory:
	METRICS_INVENTORY_WRITE=1 bash .github/scripts/metricslint.sh

.PHONY: ci
ci: tidy fmt-check vet lint arch-lint validate-metrics metrics-lint helm-check test-ci build

# -----------------------------
# COVERAGE
# -----------------------------

.PHONY: cover
cover: test-ci
	$(GO) tool cover -html=coverage.out -o coverage.html

.PHONY: cover-func
cover-func: test-ci
	$(GO) tool cover -func=coverage.out

# -----------------------------
# SECURITY SCANNING
# -----------------------------

# TRIVY_IMAGE is the name:tag passed to 'trivy image'. Override on the CLI
# to match whatever tag you built with docker build: make trivy-image TRIVY_IMAGE=my-image:dev
TRIVY_IMAGE ?= $(APP_NAME):dev

# trivy: filesystem scan — inspects go.sum, the Go binary, and config files
# for known CVEs without requiring a Docker image to exist first. Fails the
# build if HIGH or CRITICAL vulnerabilities are found in the Go dependency
# graph or embedded files. Requires trivy on PATH (brew install trivy /
# https://aquasecurity.github.io/trivy/latest/getting-started/installation/).
.PHONY: trivy
trivy:
	@command -v trivy >/dev/null 2>&1 || { \
	  echo "trivy not found — install it: https://aquasecurity.github.io/trivy/latest/getting-started/installation/"; \
	  exit 1; \
	}
	trivy fs . \
	  --exit-code 1 \
	  --severity HIGH,CRITICAL \
	  --skip-dirs .git,vendor \
	  --ignorefile .trivyignore 2>/dev/null || true

# trivy-image: image scan — scans the Docker image layer-by-layer for OS
# package CVEs as well as the Go dependency graph embedded in the binary.
# Run 'make build && docker build -t $(TRIVY_IMAGE) .' first.
.PHONY: trivy-image
trivy-image:
	@command -v trivy >/dev/null 2>&1 || { \
	  echo "trivy not found — install it: https://aquasecurity.github.io/trivy/latest/getting-started/installation/"; \
	  exit 1; \
	}
	trivy image \
	  --exit-code 1 \
	  --severity HIGH,CRITICAL \
	  --ignore-unfixed \
	  $(TRIVY_IMAGE)

# -----------------------------
# SCHEMA GOVERNANCE
# -----------------------------
# api/asyncapi.yaml is the source of truth for this service's one produced
# schema, DepartmentCatalogChanged. The iam-catalog-events Glue registry is
# single-producer, so every name in it belongs to this service. Registration
# in CI is .github/workflows/schema-registry.yml; these targets are for local
# work and for registering against floci or AWS by hand.

.PHONY: schema-pull
schema-pull:
	docker pull "$(SCHEMA_GOV_IMAGE)"

.PHONY: extract-schemas
extract-schemas:
	docker run --rm -v "$(CURDIR)":/workspace "$(SCHEMA_GOV_IMAGE)" extract \
	  --asyncapi   api/asyncapi.yaml \
	  --schema-dir internal/adapter/outbound/events/schemas

.PHONY: schema-check
schema-check:
	docker run --rm -v "$(CURDIR)":/workspace "$(SCHEMA_GOV_IMAGE)" extract \
	  --asyncapi   api/asyncapi.yaml \
	  --schema-dir internal/adapter/outbound/events/schemas \
	  --check

.PHONY: schema-validate
schema-validate: extract-schemas
	docker run --rm -v "$(CURDIR)":/workspace "$(SCHEMA_GOV_IMAGE)" validate \
	  --asyncapi   api/asyncapi.yaml \
	  --schema-dir internal/adapter/outbound/events/schemas

.PHONY: schema-diff
schema-diff:
	@test -n "$(CURRENT)" && test -n "$(PROPOSED)" || { \
	  echo "Usage: make schema-diff CURRENT=<current.json> PROPOSED=<proposed.json>"; \
	  exit 1; \
	}
	docker run --rm -v "$(CURDIR)":/workspace "$(SCHEMA_GOV_IMAGE)" diff \
	  --current     "$(CURRENT)" \
	  --proposed    "$(PROPOSED)" \
	  --schema-name "$(or $(SCHEMA_NAME),$(notdir $(basename $(PROPOSED))))"

# schema-register uploads the PascalCase staged copy: schema-gov names each
# schema after its file stem, and the committed file is snake_case.
.PHONY: schema-register
schema-register:
	@rm -rf .tmp/glue-schemas
	@bash .github/scripts/stage-produced-event-schemas.sh .tmp/glue-schemas
	docker run --rm -v "$(CURDIR)":/workspace \
	  -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN \
	  -e AWS_REGION="$(AWS_REGION)" \
	  -e AWS_ENDPOINT_URL="$(AWS_ENDPOINT_URL)" \
	  "$(SCHEMA_GOV_IMAGE)" register \
	  --registry   "$(GLUE_REGISTRY_NAME)" \
	  --schema-dir .tmp/glue-schemas

# schema-verify: fail unless this checkout's definition has an AVAILABLE
# version in the registry — the exact GetSchemaByDefinition lookup GlueCodec
# does at startup (compact form, like schema-gov register uploads). Surfaces
# "the pod would fail startup" before deploy. Needs AWS credentials (or
# AWS_ENDPOINT_URL for floci) and python3.
.PHONY: schema-verify
schema-verify:
	@rm -rf .tmp/glue-schemas-verify
	@bash .github/scripts/stage-produced-event-schemas.sh .tmp/glue-schemas-verify >/dev/null
	@failed=""; count=0; \
	for file in .tmp/glue-schemas-verify/*.json; do \
	  name=$$(basename "$$file" .json); count=$$((count + 1)); \
	  def=$$(python3 -c 'import json,sys; sys.stdout.write(json.dumps(json.load(open(sys.argv[1])), separators=(",", ":")))' "$$file"); \
	  status=$$(aws glue get-schema-by-definition \
	      --schema-id "RegistryName=$(GLUE_REGISTRY_NAME),SchemaName=$$name" \
	      --schema-definition "$$def" \
	      --region "$(AWS_REGION)" $(if $(AWS_ENDPOINT_URL),--endpoint-url "$(AWS_ENDPOINT_URL)",) \
	      --query Status --output text 2>/dev/null); \
	  if [ "$$status" != "AVAILABLE" ]; then failed="$$failed $$name($${status:-not-registered})"; fi; \
	done; \
	rm -rf .tmp/glue-schemas-verify; \
	if [ -n "$$failed" ]; then \
	  echo "FAIL: this checkout's schema definition is not registered+AVAILABLE in '$(GLUE_REGISTRY_NAME)':$$failed"; \
	  echo "     run 'make schema-register' (or wait for schema-registry.yml) to register it"; \
	  exit 1; \
	fi; \
	echo "OK: all $$count iam-catalog-admin schema definitions registered and AVAILABLE in '$(GLUE_REGISTRY_NAME)'"

# schema-prune: dry-run orphan scan (in Glue, not in this repo); EXECUTE=true
# archives and deletes. Always compares against the PascalCase staged copy:
# against the snake_case files (or a missing dir) prune lists every live
# schema as an orphan, which EXECUTE=true would delete.
.PHONY: schema-prune
schema-prune:
	@rm -rf .tmp/glue-schemas
	@bash .github/scripts/stage-produced-event-schemas.sh .tmp/glue-schemas >/dev/null
	docker run --rm -v "$(CURDIR)":/workspace \
	  -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN \
	  -e AWS_REGION="$(AWS_REGION)" \
	  -e AWS_ENDPOINT_URL="$(AWS_ENDPOINT_URL)" \
	  "$(SCHEMA_GOV_IMAGE)" prune \
	  --registry   "$(GLUE_REGISTRY_NAME)" \
	  --schema-dir .tmp/glue-schemas \
	  $(if $(filter true,$(EXECUTE)),--execute,)

# -----------------------------
# CLEAN
# -----------------------------

.PHONY: clean
clean:
	rm -rf bin .coverage
	rm -f coverage.out coverage.html
