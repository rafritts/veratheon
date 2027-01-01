SHELL := /bin/bash
export PATH := $(HOME)/.local/go/bin:$(HOME)/go/bin:$(PATH)

APP_VERSION := $(shell tr -d '[:space:]' < VERSION 2>/dev/null || echo 0.1.0)
VERSION ?= $(APP_VERSION)
VER_CLEAN := v$(VERSION:v%=%)
GIT_REV := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
GIT_COMMIT_AT := $(shell git show -s --format=%ct HEAD 2>/dev/null || echo 0)
BUILD_AT := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.buildVersion=$(VER_CLEAN) -X main.buildGit=$(GIT_REV) -X main.buildDate=$(BUILD_AT) -X main.buildCommittedAt=$(GIT_COMMIT_AT)
TRAY_LDFLAGS := -s -w -X main.buildVersion=$(VER_CLEAN) -X main.buildGit=$(GIT_REV)

.PHONY: check fmt vet size unit check-sync check-cloud build build-server build-tray sync-cloud install release

check: fmt vet size unit

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...
	cd cmd/veratheon-tray && go vet ./...

size:
	./scripts/check-file-size.sh 500

unit:
	go test ./internal/... ./cmd/... ./web/... ./test/guard/...
	cd cmd/veratheon-tray && go test ./...

build: build-server build-tray

build-server:
	mkdir -p bin
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/veratheon ./cmd/veratheon

build-tray:
	mkdir -p bin
	cd cmd/veratheon-tray && go build -trimpath -ldflags "$(TRAY_LDFLAGS)" -o ../../bin/veratheon-tray .

sync-cloud:
	node scripts/sync-cloud-mux.mjs

check-sync:
	node scripts/sync-cloud-mux.mjs
	@if [ -n "$$(git status --porcelain cloud/web/public/mux cloud/web/lib/mux-template.ts)" ]; then \
		echo "error: cloud/web mux assets are out of sync with web/assets (run make sync-cloud)" >&2; \
		git status -s cloud/web/public/mux cloud/web/lib/mux-template.ts >&2; \
		exit 1; \
	fi

check-cloud:
	cd cloud/web && npm run typecheck && npm test

install: build
	./scripts/install.sh

release:
	./scripts/tag-release.sh "$(VERSION)"
