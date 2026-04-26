BINARY      := aerodis
BIN_DIR     := bin
COVERAGE    := coverage.out
COVERAGE_HTML := coverage.html
PKG         := ./...
CONFIG      := configs/aerodis.example.yaml

DC := docker compose
DEV := $(DC) run --rm dev

GOLANGCI_LINT_VERSION := v1.62.0
GOIMPORTS_VERSION     := latest

.DEFAULT_GOAL := help

.PHONY: help setup build test test-integration test-all smoke e2e bench lint fmt cover run clean tools release-snapshot

help: ## Affiche cette aide
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Build le container de dev & Télécharge les modules
	$(DC) build dev
	$(DEV) go mod download

build: ## Compile le binaire dans bin/aerodis
	$(DEV) go build -trimpath -o $(BIN_DIR)/$(BINARY) ./cmd/aerodis

test: ## Tests unitaires (rapides, < 30s)
	$(DEV) go test -timeout 30s $(PKG)

test-integration: ## Tests d'intégration (Docker requis, tag 'integration')
	$(DEV) go test -tags=integration ./test/integration/...

smoke: ## Smoke test phpredis end-to-end (Docker requis)
	cd test/smoke && $(DC) up --build --abort-on-container-exit --exit-code-from php
	cd test/smoke && $(DC) down -v

e2e: ## End-to-end Laravel (phpredis + artisan aerodis:smoke)
	cd test/e2e && $(DC) up --build --abort-on-container-exit --exit-code-from php
	cd test/e2e && $(DC) down -v

bench: ## Bench Aerodis vs Redis natif (Docker requis ; cf. bench/README.md)
	./bench/run.sh

release-snapshot: ## Build une release goreleaser snapshot dans dist/ (pas de tag requis)
	$(DEV) sh -c "go install github.com/goreleaser/goreleaser/v2@latest && goreleaser release --snapshot --clean --skip=publish"

test-all: test test-integration smoke e2e ## Run all tests

lint: ## golangci-lint run
	$(DEV) golangci-lint run

fmt: ## gofmt + goimports
	$(DEV) sh -c "gofmt -s -w . && goimports -w ."

cover: ## Génère coverage.out et coverage.html
	$(DEV) go test -coverprofile=$(COVERAGE) -covermode=atomic $(PKG)
	$(DEV) go tool cover -html=$(COVERAGE) -o $(COVERAGE_HTML)
	@echo ">> rapport: $(COVERAGE_HTML)"

run: ## Lance le binaire avec la config d'exemple
	$(DC) --profile run up --build aerodis

shell: ## Accede au terminal du container de dev
	$(DEV) sh

clean:  ## Nettoie bin/, dist/, coverage
	rm -rf dist/ bin/ coverage.out coverage.html
	$(DC) down -v