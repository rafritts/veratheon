SHELL := /bin/bash
export PATH := $(HOME)/.local/go/bin:$(HOME)/go/bin:$(PATH)

.PHONY: check fmt vet size unit build test-all test-browser logs

check: fmt vet size unit

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

size:
	./scripts/check-file-size.sh 500

unit:
	go test ./internal/... ./cmd/... ./test/guard/... ./test/mcp/...

build:
	go build -o bin/veratheon ./cmd/veratheon
	go build -o bin/vthlog ./cmd/vthlog

test-browser: build
	node --test --test-timeout=180000 --test-concurrency=1 test/browser/*.test.mjs

test-all: check test-browser

logs: build
	./bin/vthlog errors --since 15m
