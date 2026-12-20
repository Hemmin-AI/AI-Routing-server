#!/bin/sh
# AI-Routing-server installer
# Downloads a prebuilt release binary from GitHub Releases, verifies its
# SHA-256 checksum, installs it, and optionally registers a systemd service.

set -eu

REPO="${AIR_ROUTING_REPO:-Hemmin-AI/AI-Routing-server}"
BIN_NAME="ai-routing-server"
UPDATER_BIN_NAME="ai-routing-updater"
SERVICE_NAME="ai-routing-server"
VERSION="${VERSION:-latest}"
INSTALL_DIR="${INSTALL_DIR:-}"
ENV_FILE="${ENV_FILE:-/etc/ai-routing-server/ai-routing-server.env}"
USE_SYSTEMD=0
FORCE=0

info() { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'USAGE'
Usage: install.sh [options]

Options:
  --version <tag|latest>   Release tag to install (default: latest, e.g. v1.0.0)
  --dir <path>             Binary install directory (default: /usr/local/bin as root,
                           otherwise $HOME/.local/bin)
  --systemd                Install/update a systemd service (requires root)
  --force                  Overwrite an existing systemd environment file
  -h, --help               Show this help

Environment variables:
  VERSION                  Same as --version
  INSTALL_DIR              Same as --dir
  DATABASE_URL             Required with --systemd when creating the env file
  MASTER_KEY               Optional with --systemd (generated when omitted)
  LISTEN_ADDR              Listen address written to env file (default: :8080)
  ADMIN_LISTEN_ADDR        Optional admin listener address
  SECURE_COOKIES           Optional boolean for HTTPS deployments
  SHUTDOWN_TIMEOUT         Optional graceful shutdown timeout (default: 30s)
  UPDATE_CHECK_ENABLED     Optional automatic release check toggle (default: true)
  UPDATE_CHECK_INTERVAL    Optional release check interval (default: 24h)
  UPDATE_CHANNEL           Optional release channel: stable | beta
  UPDATE_REQUIRE_SIGNATURE Require signed release manifest (true/false)
  UPDATE_SIGNING_PUBLIC_KEY Optional base64 PEM Ed25519 public key override
  ENV_FILE                 Systemd environment file path
  AIR_ROUTING_REPO         GitHub owner/repo override
  AIR_ROUTING_DOWNLOAD_BASE_URL  Mirrors/download base URL override

Examples:
  curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh
  curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --version v0.1.0
  curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sudo env DATABASE_URL='postgres://user:pass@localhost:5432/airouter?sslmode=disable' sh -s -- --systemd
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      [ $# -ge 2 ] || die "--version requires a value"
      VERSION="$2"
      shift 2
      ;;
    --version=*)
      VERSION="${1#*=}"
      shift
      ;;
    --dir)
      [ $# -ge 2 ] || die "--dir requires a value"
      INSTALL_DIR="$2"
      shift 2
      ;;
    --dir=*)
      INSTALL_DIR="${1#*=}"
      shift
      ;;
    --systemd)
      USE_SYSTEMD=1
      shift
      ;;
    --force)
      FORCE=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die "unknown option: $1 (use --help)"
      ;;
  esac
done

[ -n "$VERSION" ] || die "VERSION must not be empty"

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$OS" in
  linux|darwin) ;;
  *) die "unsupported operating system: $OS (supported: linux, darwin)" ;;
esac

RAW_ARCH=$(uname -m)
case "$RAW_ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) die "unsupported CPU architecture: $RAW_ARCH (supported: x86_64/amd64, aarch64/arm64)" ;;
esac

if [ -z "$INSTALL_DIR" ]; then
  if [ "$(id -u)" -eq 0 ]; then
    INSTALL_DIR="/usr/local/bin"
  else
    INSTALL_DIR="${HOME:-/tmp}/.local/bin"
  fi
fi

if [ "$USE_SYSTEMD" -eq 1 ]; then
  [ "$(id -u)" -eq 0 ] || die "--systemd requires root privileges (run with sudo)"
  command -v systemctl >/dev/null 2>&1 || die "systemctl not found; omit --systemd for a binary-only install"
fi

if command -v sha256sum >/dev/null 2>&1; then
  SHA_TOOL="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  SHA_TOOL="shasum"
else
  die "sha256sum or shasum is required for checksum verification"
fi

compute_sha256() {
  if [ "$SHA_TOOL" = "sha256sum" ]; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

fetch() {
  url="$1"
  out="$2"
  if [ -n "${AIR_ROUTING_DOWNLOAD_BASE_URL:-}" ]; then
    curl -fsSL "$url" -o "$out"
  else
    curl --proto '=https' --tlsv1.2 -fsSL "$url" -o "$out"
  fi
}

ARCHIVE="${BIN_NAME}_${OS}_${ARCH}.tar.gz"
if [ -n "${AIR_ROUTING_DOWNLOAD_BASE_URL:-}" ]; then
  BASE_URL="${AIR_ROUTING_DOWNLOAD_BASE_URL%/}"
elif [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

TMP_DIR=$(mktemp -d 2>/dev/null || mktemp -d -t airouter-install)
cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT HUP INT TERM

info "Downloading ${ARCHIVE} (${VERSION})..."
fetch "${BASE_URL}/${ARCHIVE}" "${TMP_DIR}/${ARCHIVE}"
fetch "${BASE_URL}/checksums.txt" "${TMP_DIR}/checksums.txt"

EXPECTED_SHA=$(awk -v file="$ARCHIVE" '$2 == file { print $1; exit }' "${TMP_DIR}/checksums.txt")
[ -n "$EXPECTED_SHA" ] || die "checksum for ${ARCHIVE} was not found in checksums.txt"
ACTUAL_SHA=$(compute_sha256 "${TMP_DIR}/${ARCHIVE}")
[ "$EXPECTED_SHA" = "$ACTUAL_SHA" ] || die "checksum verification failed for ${ARCHIVE}"

tar -xzf "${TMP_DIR}/${ARCHIVE}" -C "${TMP_DIR}"
[ -f "${TMP_DIR}/${BIN_NAME}" ] || die "archive did not contain ${BIN_NAME}"

if [ ! -d "$INSTALL_DIR" ]; then
  mkdir -p "$INSTALL_DIR" 2>/dev/null || die "cannot create install directory ${INSTALL_DIR} (run as root or pass --dir)"
fi
BIN_PATH="${INSTALL_DIR%/}/${BIN_NAME}"
TMP_BIN="${BIN_PATH}.tmp.$$"
if ! cp "${TMP_DIR}/${BIN_NAME}" "$TMP_BIN" 2>/dev/null; then
  die "cannot write to ${INSTALL_DIR} (run as root or pass --dir)"
fi
chmod 0755 "$TMP_BIN"
mv -f "$TMP_BIN" "$BIN_PATH"
info "Installed ${BIN_NAME} to ${BIN_PATH}"

UPDATER_EXEC=""
if [ -f "${TMP_DIR}/${UPDATER_BIN_NAME}" ]; then
  UPDATER_BIN_PATH="${INSTALL_DIR%/}/${UPDATER_BIN_NAME}"
  UPDATER_TMP="${UPDATER_BIN_PATH}.tmp.$$"
  if cp "${TMP_DIR}/${UPDATER_BIN_NAME}" "$UPDATER_TMP" 2>/dev/null; then
    chmod 0755 "$UPDATER_TMP"
    mv -f "$UPDATER_TMP" "$UPDATER_BIN_PATH"
    UPDATER_EXEC="$UPDATER_BIN_PATH"
    info "Installed ${UPDATER_BIN_NAME} to ${UPDATER_BIN_PATH}"
  else
    rm -f "$UPDATER_TMP"
    warn "failed to install ${UPDATER_BIN_NAME}; falling back to '${BIN_NAME} updater'"
  fi
fi
if [ -z "$UPDATER_EXEC" ]; then
  UPDATER_EXEC="${BIN_PATH} updater"
fi

if [ "$USE_SYSTEMD" -eq 1 ]; then
  STATE_DIR="/var/lib/${SERVICE_NAME}"
  CONFIG_DIR=$(dirname "$ENV_FILE")
  SERVICE_USER="airouter"

  if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    if command -v useradd >/dev/null 2>&1; then
      useradd --system --home-dir "$STATE_DIR" --create-home --shell /usr/sbin/nologin "$SERVICE_USER"
    else
      die "useradd is required to create the ${SERVICE_USER} service user"
    fi
  fi
  mkdir -p "$STATE_DIR" "$CONFIG_DIR"
  chown "$SERVICE_USER:$SERVICE_USER" "$STATE_DIR" 2>/dev/null || true

  if [ ! -f "$ENV_FILE" ] || [ "$FORCE" -eq 1 ]; then
    [ -n "${DATABASE_URL:-}" ] || die "DATABASE_URL is required to create ${ENV_FILE}; pass DATABASE_URL=postgres://..."
    if [ -z "${MASTER_KEY:-}" ]; then
      if command -v openssl >/dev/null 2>&1; then
        MASTER_KEY=$(openssl rand -base64 32 | tr -d '\n')
      else
        MASTER_KEY=$(dd if=/dev/urandom bs=32 count=1 2>/dev/null | base64 | tr -d '\n')
      fi
      warn "MASTER_KEY was not provided; generated a new key for ${ENV_FILE}"
    fi
    OLD_UMASK=$(umask)
    umask 077
    {
      printf 'DATABASE_URL=%s\n' "$DATABASE_URL"
      printf 'MASTER_KEY=%s\n' "$MASTER_KEY"
      printf 'LISTEN_ADDR=%s\n' "${LISTEN_ADDR:-:8080}"
      if [ -n "${ADMIN_LISTEN_ADDR:-}" ]; then
        printf 'ADMIN_LISTEN_ADDR=%s\n' "$ADMIN_LISTEN_ADDR"
      fi
      if [ -n "${SECURE_COOKIES:-}" ]; then
        printf 'SECURE_COOKIES=%s\n' "$SECURE_COOKIES"
      fi
      if [ -n "${SHUTDOWN_TIMEOUT:-}" ]; then
        printf 'SHUTDOWN_TIMEOUT=%s\n' "$SHUTDOWN_TIMEOUT"
      fi
      if [ -n "${UPDATE_CHECK_ENABLED:-}" ]; then
        printf 'UPDATE_CHECK_ENABLED=%s\n' "$UPDATE_CHECK_ENABLED"
      fi
      if [ -n "${UPDATE_CHECK_INTERVAL:-}" ]; then
        printf 'UPDATE_CHECK_INTERVAL=%s\n' "$UPDATE_CHECK_INTERVAL"
      fi
      if [ -n "${UPDATE_CHANNEL:-}" ]; then
        printf 'UPDATE_CHANNEL=%s\n' "$UPDATE_CHANNEL"
      fi
      if [ -n "${UPDATE_REQUIRE_SIGNATURE:-}" ]; then
        printf 'UPDATE_REQUIRE_SIGNATURE=%s\n' "$UPDATE_REQUIRE_SIGNATURE"
      fi
      if [ -n "${UPDATE_SIGNING_PUBLIC_KEY:-}" ]; then
        printf 'UPDATE_SIGNING_PUBLIC_KEY=%s\n' "$UPDATE_SIGNING_PUBLIC_KEY"
      fi
    } > "$ENV_FILE"
    umask "$OLD_UMASK"
    chmod 0600 "$ENV_FILE"
    info "Created environment file ${ENV_FILE}"
  else
    info "Using existing environment file ${ENV_FILE} (pass --force to overwrite)"
  fi

  UPDATER_SERVICE="ai-routing-updater"
  UPDATER_STATE_DIR="/var/lib/${UPDATER_SERVICE}"
  mkdir -p "$UPDATER_STATE_DIR"

  UPDATER_UNIT_PATH="/etc/systemd/system/${UPDATER_SERVICE}.service"
  cat > "$UPDATER_UNIT_PATH" <<UNIT
[Unit]
Description=AI-Routing-server Updater
After=network-online.target
Wants=network-online.target
Before=${SERVICE_NAME}.service

[Service]
Type=simple
ExecStart=${UPDATER_EXEC} --bin ${BIN_PATH} --env-file ${ENV_FILE} --service ${SERVICE_NAME} --backup-dir ${STATE_DIR}/backups --state-file ${UPDATER_STATE_DIR}/state.json
Restart=always
RestartSec=5
RuntimeDirectory=ai-routing-updater
RuntimeDirectoryMode=0755
PrivateTmp=true

[Install]
WantedBy=multi-user.target
UNIT
  chmod 0644 "$UPDATER_UNIT_PATH"

  BACKUP_SERVICE="ai-routing-backup"
  BACKUP_SERVICE_PATH="/etc/systemd/system/${BACKUP_SERVICE}.service"
  BACKUP_TIMER_PATH="/etc/systemd/system/${BACKUP_SERVICE}.timer"
  cat > "$BACKUP_SERVICE_PATH" <<UNIT
[Unit]
Description=AI-Routing-server Scheduled Backup
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
EnvironmentFile=${ENV_FILE}
ExecStart=${BIN_PATH} backup --dir ${STATE_DIR}/backups --keep 7
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=${STATE_DIR}
UNIT
  cat > "$BACKUP_TIMER_PATH" <<UNIT
[Unit]
Description=Daily AI-Routing-server Backup

[Timer]
OnCalendar=*-*-* 03:00:00
Persistent=true
RandomizedDelaySec=15m
Unit=${BACKUP_SERVICE}.service

[Install]
WantedBy=timers.target
UNIT
  chmod 0644 "$BACKUP_SERVICE_PATH" "$BACKUP_TIMER_PATH"

  UNIT_PATH="/etc/systemd/system/${SERVICE_NAME}.service"
  cat > "$UNIT_PATH" <<UNIT
[Unit]
Description=AI-Routing-server
After=network-online.target ${UPDATER_SERVICE}.service
Wants=network-online.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
EnvironmentFile=${ENV_FILE}
ExecStart=${BIN_PATH}
WorkingDirectory=${STATE_DIR}
Restart=on-failure
RestartSec=5
TimeoutStopSec=330
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=${STATE_DIR}

[Install]
WantedBy=multi-user.target
UNIT
  chmod 0644 "$UNIT_PATH"
  systemctl daemon-reload
  systemctl enable "$UPDATER_SERVICE" >/dev/null
  systemctl restart "$UPDATER_SERVICE"
  systemctl enable "$BACKUP_SERVICE.timer" >/dev/null
  systemctl start "$BACKUP_SERVICE.timer"
  systemctl enable "$SERVICE_NAME" >/dev/null
  systemctl restart "$SERVICE_NAME"
  info "systemd services '${SERVICE_NAME}', '${UPDATER_SERVICE}' and backup timer '${BACKUP_SERVICE}.timer' enabled and started"
  info "Status: systemctl status ${SERVICE_NAME} | Logs: journalctl -u ${SERVICE_NAME} -f"
  info "Scheduled backups: systemctl list-timers ${BACKUP_SERVICE}.timer | Logs: journalctl -u ${BACKUP_SERVICE}.service"
  info "Edit ${ENV_FILE}, then run: systemctl restart ${SERVICE_NAME}"
else
  case ":${PATH:-}:" in
    *":${INSTALL_DIR}:"*) ;;
    *) warn "${INSTALL_DIR} is not in your PATH; add it or run the binary with its full path" ;;
  esac
  info "Installation complete."
  printf '\nStart the server with PostgreSQL and a master key:\n\n'
  printf '  DATABASE_URL=postgres://airouter:airouter@127.0.0.1:5432/airouter?sslmode=disable \\\n'
  printf '  MASTER_KEY="$(openssl rand -base64 32)" \\\n'
  printf '  LISTEN_ADDR=":8080" \\\n'
  printf '  %s\n\n' "$BIN_PATH"
  printf 'For a systemd service, re-run as root with --systemd and DATABASE_URL set.\n'
fi
