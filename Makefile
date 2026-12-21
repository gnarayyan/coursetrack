# coursetrack: build, test, run and release `ct`.
# Run `make` or `make help` to list the targets.

SHELL         := /bin/bash
.SHELLFLAGS   := -eu -o pipefail -c
.DEFAULT_GOAL := help
MAKEFLAGS     += --no-print-directory

# ---- configuration (override on the command line: make serve ADDR=0.0.0.0:9000) ----
BIN       ?= ct
BIN_DIR   ?= bin
DIST      ?= dist
PKG       := ./cmd/ct
DB        ?= $(or $(CT_DB),$(HOME)/.local/share/coursetrack/ct.db)
ADDR      ?= 127.0.0.1:8080
COURSE    ?=
ID        ?= all
FILE      ?= ct-backup.json
MAP       ?=
PLATFORMS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

# Version: from the latest v* tag (without the "v"), else the default in main.go.
VERSION   ?= $(shell v=$$(git describe --tags --match 'v[0-9]*' --dirty 2>/dev/null) && echo $${v\#v} || \
               sed -n 's/^const defaultVersion = "\(.*\)"/\1/p' cmd/ct/main.go)
MAINTAINER ?= $(or $(shell git config user.name 2>/dev/null),coursetrack)
NFPM      ?= go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2
LDFLAGS   := -s -w -X main.version=$(VERSION)
BUILD     := go build -trimpath -ldflags "$(LDFLAGS)"
export CGO_ENABLED ?= 0

GOBIN     := $(or $(shell go env GOBIN),$(shell go env GOPATH)/bin)
TARGET    := $(BIN_DIR)/$(BIN)
SOURCES   := go.mod go.sum $(shell find cmd internal -type f \( -name '*.go' -o -path '*/templates/*' -o -path '*/static/*' \))
CT        := ./$(TARGET) -db "$(DB)"

.PHONY: help build install run serve serve-lan test test-race cover cover-html fmt fmt-check vet lint tidy check \
        add rescan list show export import service-install service-uninstall service-status \
        icons release release-notes tag clean

help: ## Show this help
	@printf 'Usage: make \033[36m<target>\033[0m [VAR=value]\n'
	@awk 'BEGIN {FS = ":.*## "} /^## / {printf "\n\033[1m%s\033[0m\n", substr($$0, 4)} \
	     /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@printf '\nVariables: DB=%s ADDR=%s VERSION=%s\n' "$(DB)" "$(ADDR)" "$(VERSION)"

## Build

build: $(TARGET) ## Build bin/ct (only when sources changed)

$(TARGET): $(SOURCES)
	@mkdir -p $(BIN_DIR)
	$(BUILD) -o $@ $(PKG)
	@echo "built $@ ($(VERSION))"

install: ## Install ct into $GOBIN (go env GOPATH/bin)
	go install -trimpath -ldflags "$(LDFLAGS)" $(PKG)
	@echo "installed $(GOBIN)/$(BIN)"

icons: ## Regenerate the PWA PNG icons
	go run ./tools/icons

## Run

serve: build ## Web UI on localhost and open the browser
	$(CT) serve -addr $(ADDR) -open

run: serve ## Alias for serve

serve-lan: build ## Web UI reachable from your phone on the same Wi-Fi
	$(CT) serve -addr 0.0.0.0:$(lastword $(subst :, ,$(ADDR)))

## Courses

add: build ## Add a course: make add COURSE="/path/to/course"
	@test -n "$(COURSE)" || { echo 'usage: make add COURSE="/path/to/course"' >&2; exit 2; }
	$(CT) add "$(COURSE)"

rescan: build ## Rescan courses, keeping progress: make rescan [ID=1]
	$(CT) rescan $(ID)

list: build ## List courses with progress
	$(CT) list

show: build ## Show a course's sections and lectures: make show ID=1
	@test "$(ID)" != all || { echo 'usage: make show ID=<course id>' >&2; exit 2; }
	$(CT) show $(ID)

export: build ## Back up progress, notes and history: make export [FILE=ct-backup.json]
	$(CT) export -o "$(FILE)"

import: build ## Restore a backup: make import FILE=x.json [MAP=/old=/new]
	@test -f "$(FILE)" || { echo 'usage: make import FILE=backup.json [MAP=/old/prefix=/new/prefix]' >&2; exit 2; }
	$(CT) import $(if $(MAP),-map "$(MAP)") "$(FILE)"

## Autostart (systemd user service)

service-install: install ## Start the web UI at login (installs ct first)
	"$(GOBIN)/$(BIN)" -db "$(DB)" service install -addr $(ADDR)

service-uninstall: ## Remove the login service and launcher entry
	"$(GOBIN)/$(BIN)" service uninstall

service-status: ## Show the service status
	"$(GOBIN)/$(BIN)" service status

## Quality

test: ## Run all tests
	go test ./...

test-race: ## Run tests with the race detector (needs cgo)
	CGO_ENABLED=1 go test -race ./...

cover: ## Test coverage summary (writes coverage.out)
	go test -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | tail -1

cover-html: cover ## Open the coverage report in a browser
	go tool cover -html=coverage.out

fmt: ## Format all Go code
	gofmt -w cmd internal tools

fmt-check: ## Fail if any Go file is not gofmt-ed
	@out="$$(gofmt -l cmd internal tools)"; \
	if [ -n "$$out" ]; then echo "not gofmt-ed:"; echo "$$out"; exit 1; fi

vet: ## go vet
	go vet ./...

lint: fmt-check vet ## gofmt check, go vet, and staticcheck if installed
	@if command -v staticcheck >/dev/null; then staticcheck ./...; \
	else echo "staticcheck not installed (go install honnef.co/go/tools/cmd/staticcheck@latest); skipped"; fi

tidy: ## go mod tidy
	go mod tidy

check: lint test ## Everything CI should run

## Release

release: ## Cross-compile archives, Linux .deb/.rpm and SHA256SUMS into dist/
	@rm -rf $(DIST) && mkdir -p $(DIST)
	@for p in $(PLATFORMS); do \
	  os=$${p%/*}; arch=$${p#*/}; ext=; [ "$$os" = windows ] && ext=.exe; \
	  name=$(BIN)_$(VERSION)_$${os}_$${arch}; \
	  echo "  $$name"; \
	  GOOS=$$os GOARCH=$$arch $(BUILD) -o $(DIST)/$$name/$(BIN)$$ext $(PKG); \
	  cp README.md LICENSE CHANGELOG.md $(DIST)/$$name/; \
	  if [ "$$os" = windows ]; then (cd $(DIST) && zip -qr $$name.zip $$name); \
	  else tar -C $(DIST) -czf $(DIST)/$$name.tar.gz $$name; fi; \
	  if [ "$$os" = linux ]; then \
	    mkdir -p .nfpm && cp $(DIST)/$$name/$(BIN) .nfpm/ct; \
	    for fmt in deb rpm; do \
	      ARCH=$$arch VERSION=$(VERSION) MAINTAINER="$(MAINTAINER)" \
	        $(NFPM) package -f packaging/nfpm.yaml -p $$fmt -t $(DIST)/ >/dev/null; \
	    done; \
	  fi; \
	  rm -rf $(DIST)/$$name .nfpm; \
	done
	@cd $(DIST) && sha256sum -- * > SHA256SUMS && cat SHA256SUMS

release-notes: ## Print the GitHub Release notes for VERSION from CHANGELOG.md
	@scripts/release-notes.sh "$(VERSION)"

tag: ## Tag a release: make tag VERSION=X.Y.Z (checks changelog, version, clean tree)
	@[[ "$(VERSION)" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$$ ]] || { echo "usage: make tag VERSION=X.Y.Z" >&2; exit 2; }
	@test -z "$$(git status --porcelain)" || { echo "error: commit your changes first" >&2; exit 1; }
	@d="$$(sed -n 's/^const defaultVersion = "\(.*\)"/\1/p' cmd/ct/main.go)"; \
	  test "$$d" = "$(VERSION)" || { echo "error: defaultVersion in cmd/ct/main.go is $$d, not $(VERSION)" >&2; exit 1; }
	@scripts/release-notes.sh "$(VERSION)" >/dev/null
	git tag -a "v$(VERSION)" -m "coursetrack v$(VERSION)"
	@echo "now run: git push origin HEAD v$(VERSION)"

clean: ## Remove build output (never touches your database)
	rm -rf $(BIN_DIR) $(DIST) .nfpm coverage.out ./$(BIN)
