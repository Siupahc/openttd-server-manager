# OpenTTD Server Manager - developer tasks. Run "make help" for the list.

GO          ?= go
NPM         ?= npm
DOCKER      ?= docker
COMPOSE     ?= $(DOCKER) compose
IMAGE       ?= openttd-manager:dev
APP_VERSION ?= 0.1.0-dev

# Evaluated lazily, so targets that do not need Go work without it.
BINARY = bin/openttd-manager$(shell $(GO) env GOEXE)

# npm writes this file on every install; it marks node_modules as up to date.
NODE_STAMP = web/node_modules/.package-lock.json

.DEFAULT_GOAL := help
.PHONY: help dev-backend dev-frontend build-frontend build-backend build \
	test test-race vet check-frontend test-frontend check docker-build docker-up docker-down

help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(firstword $(MAKEFILE_LIST))

dev-backend: ## Run the Go server on :8979
	$(GO) run ./cmd/server

dev-frontend: $(NODE_STAMP) ## Run the Vite dev server on :5173 (proxies /api to :8979)
	cd web && $(NPM) run dev

$(NODE_STAMP): web/package.json web/package-lock.json
	cd web && $(NPM) ci

build-frontend: $(NODE_STAMP) ## Build the SPA into web/dist
	cd web && $(NPM) run build

build-backend: export CGO_ENABLED = 0
build-backend: ## Build the static Go binary (embeds the current web/dist)
	$(GO) build -trimpath -ldflags="-s -w -X main.version=$(APP_VERSION)" -o $(BINARY) ./cmd/server

# Recursive call: the SPA must be built before it is embedded, even with -j.
build: build-frontend ## Build the SPA and then the binary that embeds it
	"$(MAKE)" build-backend

test: ## Run the Go tests
	$(GO) test ./...

test-race: export CGO_ENABLED = 1
test-race: ## Run the Go tests with the race detector (needs a C compiler)
	$(GO) test -race ./...

vet: ## Run go vet
	$(GO) vet ./...

check-frontend: $(NODE_STAMP) ## Type-check the frontend
	cd web && $(NPM) run check

test-frontend: $(NODE_STAMP) ## Run the frontend unit tests
	cd web && $(NPM) run test

check: vet test check-frontend test-frontend build-frontend ## Run every verification step

docker-build: ## Build the Docker image (override the tag with IMAGE=...)
	$(DOCKER) build --build-arg APP_VERSION=$(APP_VERSION) -t $(IMAGE) .

docker-up: ## Build and start the stack in the background
	$(COMPOSE) up -d --build

docker-down: ## Stop and remove the stack
	$(COMPOSE) down
