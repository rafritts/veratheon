SHELL := /bin/bash
export PATH := $(HOME)/.local/go/bin:$(HOME)/go/bin:$(PATH)

GIT_REV := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
GIT_COMMIT_AT := $(shell git show -s --format=%ct HEAD 2>/dev/null || echo 0)
BUILD_AT := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.buildVersion=$(GIT_REV) -X main.buildGit=$(GIT_REV) -X main.buildDate=$(BUILD_AT) -X main.buildCommittedAt=$(GIT_COMMIT_AT)

.PHONY: check fmt vet size unit build build-tray sync-cloud install logs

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

build: build-tray
	mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/veratheon ./cmd/veratheon
	go build -ldflags "-s -w" -o bin/vthlog ./cmd/vthlog

build-tray:
	mkdir -p bin
	cd cmd/veratheon-tray && go build -ldflags "-s -w" -o ../../bin/veratheon-tray .

sync-cloud:
	node scripts/sync-cloud-mux.mjs

install: build
	./scripts/install.sh

logs: build
	./bin/vthlog errors --since 15m
