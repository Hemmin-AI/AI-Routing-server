.PHONY: build-web build test test-race dev-server docker-build docker-up docker-down

build-web:
	cd web && npx tsc --noEmit && npm run build

build: build-web
	CGO_ENABLED=0 go build -trimpath -o bin/ai-routing-server ./cmd/server

test:
	go test -v -p 1 ./...

test-race:
	CGO_ENABLED=1 go test -v -race -p 1 ./...

dev-server: build
	LISTEN_ADDR="$${LISTEN_ADDR:-127.0.0.1:8091}" ./bin/ai-routing-server

docker-build:
	docker build -t ai-routing-server:latest .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down
