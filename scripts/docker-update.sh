#!/bin/sh
# Update an image-based Docker Compose deployment from the container registry.
# Run this on the Docker host (never expose the Docker socket to the app container).
set -eu

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.yml}"
SERVICE="${1:-${SERVICE:-server}}"

command -v docker >/dev/null 2>&1 || { echo "error: docker is required" >&2; exit 1; }
[ -f "$COMPOSE_FILE" ] || { echo "error: compose file not found: $COMPOSE_FILE" >&2; exit 1; }

echo "==> Pulling latest image for service '${SERVICE}'"
docker compose -f "$COMPOSE_FILE" pull "$SERVICE"
echo "==> Recreating service '${SERVICE}' (PostgreSQL data volume is preserved)"
docker compose -f "$COMPOSE_FILE" up -d --no-deps "$SERVICE"
echo "==> Docker Compose service '${SERVICE}' updated"
