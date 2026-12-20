# Stage 1: Build React + Tailwind + shadcn/ui + i18n frontend
FROM node:22-alpine AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: Build Go single binary with embedded frontend
FROM golang:alpine AS backend
WORKDIR /src
ENV GOTOOLCHAIN=auto
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=frontend /src/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X github.com/Hemmin-AI/AI-Routing-server/internal/version.Version=${VERSION} -X github.com/Hemmin-AI/AI-Routing-server/internal/version.Commit=${COMMIT} -X github.com/Hemmin-AI/AI-Routing-server/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/ai-routing-server ./cmd/server

# Stage 3: Minimal non-root runtime
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 airouter
COPY --from=backend /out/ai-routing-server /usr/local/bin/ai-routing-server
USER airouter
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/ai-routing-server"]
