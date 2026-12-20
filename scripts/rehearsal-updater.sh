#!/bin/sh
# Sandbox update rehearsal against a real signed GitHub Release.
# Runs the real ai-routing-updater binary as a non-root process with fake
# systemctl/pg_dump/pg_restore shims to verify the full update and rollback flow
# without touching the host's systemd service or database.
set -eu

REPO="${AIR_ROUTING_REPO:-Hemmin-AI/AI-Routing-server}"
TARGET_VERSION="${TARGET_VERSION:-}"
OLD_VERSION="${OLD_VERSION:-v0.4.0}"
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH_RAW=$(uname -m)
case "$ARCH_RAW" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "error: unsupported architecture $ARCH_RAW" >&2; exit 1 ;;
esac
case "$OS" in linux|darwin) ;; *) echo "error: unsupported OS $OS" >&2; exit 1 ;; esac

if [ -z "$TARGET_VERSION" ]; then
  TARGET_VERSION=$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | python3 -c 'import json,sys; print(json.load(sys.stdin)["tag_name"])')
fi
echo "==> Rehearsal target: ${TARGET_VERSION} (from fake previous ${OLD_VERSION})"

ROOT=$(mktemp -d)
cleanup() {
  if [ -n "${UPDATER_PID:-}" ]; then kill "$UPDATER_PID" 2>/dev/null || true; fi
  if [ -f "$ROOT/health.pid" ]; then kill "$(cat "$ROOT/health.pid")" 2>/dev/null || true; fi
  rm -rf "$ROOT"
}
trap cleanup EXIT HUP INT TERM

ARCHIVE="ai-routing-server_${OS}_${ARCH}.tar.gz"
curl -fsSL "https://github.com/${REPO}/releases/download/${TARGET_VERSION}/${ARCHIVE}" -o "$ROOT/${ARCHIVE}"
mkdir -p "$ROOT/target"
tar -xzf "$ROOT/${ARCHIVE}" -C "$ROOT/target"
[ -x "$ROOT/target/ai-routing-updater" ] || { echo "error: release does not include ai-routing-updater" >&2; exit 1; }

cat > "$ROOT/fake_server.py" <<'PY'
import http.server, pathlib, sys
port = int(sys.argv[1])
mode_file = pathlib.Path(sys.argv[2])
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/readyz":
            self.send_response(404); self.end_headers(); return
        try:
            mode = mode_file.read_text().strip()
        except OSError:
            mode = "fail"
        self.send_response(200 if mode == "ok" else 503)
        self.end_headers()
        self.wfile.write(b'{"status":"ready"}' if mode == "ok" else b'{"status":"not_ready"}')
    def log_message(self, *args):
        pass
http.server.HTTPServer(("127.0.0.1", port), H).serve_forever()
PY

run_scenario() {
  scenario="$1"
  fail_version="$2"
  expect_state="$3"
  expect_version="$4"
  S="$ROOT/$scenario"
  mkdir -p "$S/bin" "$S/backups"
  PORT=$(( 19000 + $(od -An -N2 -tu2 /dev/urandom | tr -d ' ') % 1000 ))
  cp "$ROOT/target/ai-routing-updater" "$S/updater"
  chmod +x "$S/updater"
  cat > "$S/bin/ai-routing-server" <<EOF
#!/bin/sh
echo "ai-routing-server ${OLD_VERSION}"
EOF
  chmod +x "$S/bin/ai-routing-server"
  printf 'DATABASE_URL=postgres://rehearsal:rehearsal@127.0.0.1:1/rehearsal?sslmode=disable\nLISTEN_ADDR=127.0.0.1:%s\n' "$PORT" > "$S/server.env"
  cat > "$S/bin/pg_dump" <<'EOF'
#!/bin/sh
while [ $# -gt 0 ]; do
  if [ "$1" = "--file" ]; then printf 'FAKE-PG-DUMP\n' > "$2"; shift 2; continue; fi
  shift
done
exit 0
EOF
  cat > "$S/bin/pg_restore" <<'EOF'
#!/bin/sh
for a in "$@"; do
  if [ "$a" = "--list" ]; then echo "Archive TOC (fake)"; exit 0; fi
done
exit 0
EOF
  chmod +x "$S/bin/pg_dump" "$S/bin/pg_restore"
  cat > "$S/bin/systemctl" <<EOF
#!/bin/sh
cmd="\$1"
case "\$cmd" in
  stop)
    if [ -f "$S/health.pid" ]; then kill "\$(cat "$S/health.pid")" 2>/dev/null || true; rm -f "$S/health.pid"; fi
    ;;
  start)
    ver="\$("$S/bin/ai-routing-server" --version 2>/dev/null | awk 'NR==1{print \$2}')"
    if [ "\$ver" = "$fail_version" ]; then echo fail > "$S/mode"; else echo ok > "$S/mode"; fi
    nohup python3 "$ROOT/fake_server.py" "$PORT" "$S/mode" >/dev/null 2>&1 &
    echo \$! > "$S/health.pid"
    sleep 0.3
    ;;
esac
exit 0
EOF
  chmod +x "$S/bin/systemctl"
  PATH="$S/bin:$PATH" UPDATER_ALLOW_NON_ROOT=1 UPDATE_MIN_FREE_MB=0 \
    "$S/updater" --socket "$S/updater.sock" --state-file "$S/state.json" \
    --bin "$S/bin/ai-routing-server" --env-file "$S/server.env" --service "rehearsal" \
    --backup-dir "$S/backups" --backup-keep 2 --health-timeout 2s > "$S/updater.log" 2>&1 &
  UPDATER_PID=$!
  for _ in $(seq 1 50); do [ -S "$S/updater.sock" ] && break; sleep 0.1; done
  [ -S "$S/updater.sock" ] || { echo "error: updater socket not created" >&2; cat "$S/updater.log" >&2; exit 1; }

  curl -fsS --unix-socket "$S/updater.sock" -X POST -H 'Content-Type: application/json' \
    -d "{\"version\":\"${TARGET_VERSION}\"}" http://localhost/update >/dev/null
  state=""
  for _ in $(seq 1 180); do
    body=$(curl -fsS --unix-socket "$S/updater.sock" http://localhost/status || true)
    state=$(printf '%s' "$body" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("state",""))' 2>/dev/null || true)
    running=$(printf '%s' "$body" | python3 -c 'import json,sys; print(str(json.load(sys.stdin).get("running",False)).lower())' 2>/dev/null || true)
    [ "$running" = "false" ] && [ -n "$state" ] && [ "$state" != "downloading" ] && break
    sleep 0.5
  done
  installed=$("$S/bin/ai-routing-server" --version 2>/dev/null | awk 'NR==1{print $2}')
  echo "[$scenario] state=${state} installed=${installed} backup_files=$(ls "$S/backups" | tr '\n' ' ')"
  if [ "$state" != "$expect_state" ]; then
    echo "error: scenario $scenario expected state $expect_state, got $state" >&2
    cat "$S/updater.log" >&2
    exit 1
  fi
  if [ "$expect_version" != "any" ] && [ "$installed" != "$expect_version" ]; then
    echo "error: scenario $scenario expected installed $expect_version, got $installed" >&2
    exit 1
  fi
  kill "$UPDATER_PID" 2>/dev/null || true
  wait "$UPDATER_PID" 2>/dev/null || true
  UPDATER_PID=""
  if [ -f "$S/health.pid" ]; then kill "$(cat "$S/health.pid")" 2>/dev/null || true; rm -f "$S/health.pid"; fi
}

run_scenario "success" "__never__" "completed" "$TARGET_VERSION"
run_scenario "rollback" "$TARGET_VERSION" "rolled_back" "$OLD_VERSION"
echo "==> Sandbox updater rehearsal passed (signed release update + automatic rollback)"
