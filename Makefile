GO ?= go
BUILD ?= dev

.PHONY: build test validate

build:
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -ldflags="-s -w -X main.build=$(BUILD)" -o bin/home-keep ./cmd/server

test:
	$(GO) test -mod=vendor -count=1 ./...

validate: test build
	$(GO) vet -mod=vendor ./...
