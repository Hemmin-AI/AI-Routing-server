.PHONY: build-web build test test-race dev-server docker-build docker-up docker-down

VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_LDFLAGS := -X github.com/Hemmin-AI/AI-Routing-server/internal/version.Version=$(VERSION) -X github.com/Hemmin-AI/AI-Routing-server/internal/version.Commit=$(COMMIT) -X github.com/Hemmin-AI/AI-Routing-server/internal/version.BuildDate=$(BUILD_DATE)

build-web:
	cd web && npx tsc --noEmit && npm run build

build: build-web
	CGO_ENABLED=0 go build -trimpath -ldflags="$(VERSION_LDFLAGS)" -o bin/ai-routing-server ./cmd/server
	CGO_ENABLED=0 go build -trimpath -ldflags="$(VERSION_LDFLAGS)" -o bin/ai-routing-updater ./cmd/updater

test:
	go test -v -p 1 ./...

test-race:
	CGO_ENABLED=1 go test -v -race -p 1 ./...

dev-server: build
	LISTEN_ADDR="$${LISTEN_ADDR:-127.0.0.1:8091}" ./bin/ai-routing-server

docker-build:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) -t ai-routing-server:latest .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down
