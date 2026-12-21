# AI-Routing-server

**English** | [한국어](README.ko.md)

Connect any AI client (Codex CLI, Claude Code, Gemini CLI, OpenWebUI, etc.) through a single Base URL and per-user router API keys. A **self-hosted LLM gateway** for managing users, policy groups, quotas, top-up balances, and metadata logs.

- [Full design documentation](./docs/README.md)

## Deploy on Railway

[![Deploy on Railway](https://railway.com/button.svg)](https://railway.com/new/template?template=https%3A%2F%2Fgithub.com%2FHemmin-AI%2FAI-Routing-server&plugins=postgresql&envs=MASTER_KEY&MASTER_KEYDesc=Generate+a+32-byte+key+with+openssl+rand+-base64+32)

Railway automatically detects the root `Dockerfile`. The server listens on `:$PORT` using the `PORT` environment variable injected by Railway (`LISTEN_ADDR` takes precedence if set).

1. Click **Deploy on Railway** above to create a project from the GitHub repository with a PostgreSQL service.
2. In the app service's **Variables**, set:
   - `DATABASE_URL` = `${{Postgres.DATABASE_URL}}` (use your PostgreSQL service's name if it differs)
   - `MASTER_KEY` = a 32-byte base64 key generated with `openssl rand -base64 32` (or a 64-character hex key)
   - `SECURE_COOKIES=true` recommended when serving over an HTTPS domain
3. Go to **Settings → Networking → Generate Domain** to create a public domain. Keep Railway's default target port setting (`PORT`), or set the healthcheck path to `/healthz` if needed.
4. After deployment finishes, open the public domain and sign up for the first account. The first user automatically becomes the top-level **Admin**.

## Remote Install (GitHub Releases)

You can install prebuilt binaries (linux/darwin, amd64/arm64) attached to GitHub Releases without cloning the repository. The installer verifies the SHA-256 checksum from `checksums.txt` before installing. On a root Linux host with systemd, it automatically configures local PostgreSQL if needed, provisions the `airouter` database, installs the systemd services (`ai-routing-server`, `ai-routing-updater`, daily backup timer), and starts the server.

**Install the latest release** (non-root users: `~/.local/bin`, root: `/usr/local/bin`)

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh
```

**Install a specific version**

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --version v0.1.0
```

**Install to a custom directory**

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --dir /opt/ai-routing-server/bin
```

### Automatic systemd setup (Linux, root)

When run as root on Linux with systemd, `install.sh` automatically:

1. Installs and starts local PostgreSQL via `apt-get` when PostgreSQL is not ready (or asks for an existing `DATABASE_URL` when interactive and declined).
2. Creates/updates the `airouter` role and database and writes a generated `DATABASE_URL` plus `MASTER_KEY` to `/etc/ai-routing-server/ai-routing-server.env` (mode `0600`).
3. Asks for the listen port when a terminal is available (default `8080`; non-interactive installs use `8080` or `PORT`/`LISTEN_ADDR`), then creates `airouter` user, `ai-routing-server.service`, `ai-routing-updater.service`, and `ai-routing-backup.timer`.
4. Starts the services, waits for `/readyz`, and prints the public URL. Open that URL and sign up for the first account — it automatically becomes the administrator.

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh
# Existing database example:
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh \
  | sudo env DATABASE_URL='postgres://airouter:pass@127.0.0.1:5432/airouter?sslmode=disable' PORT=8080 sh
# Binary-only install (no systemd/PostgreSQL setup):
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh -s -- --no-systemd
```

- An existing environment file is preserved. Add `--force` to overwrite it.
- Force systemd setup with `--systemd`; skip it with `--no-systemd`.
- Additional environment variables such as `ADMIN_LISTEN_ADDR`, `SECURE_COOKIES`, `TRUSTED_PROXY_CIDRS`, `PUBLIC_BASE_URL`, and `SHUTDOWN_TIMEOUT` can be passed with `sudo env VAR=value ...`, or edited in `/etc/ai-routing-server/ai-routing-server.env` after installation and applied with `systemctl restart ai-routing-server`.
- Behind a reverse proxy, set `TRUSTED_PROXY_CIDRS` to the proxy's IP/CIDR list (for example `127.0.0.1/32,10.0.0.0/8`) and `PUBLIC_BASE_URL` to the external URL. Without `TRUSTED_PROXY_CIDRS`, forwarded client IP headers are ignored and all proxied clients share one authentication rate-limit bucket.
- To update, run the same install script again, or use the admin UI update flow on systemd installs described below.

### Release Publishing

When a tag matching `v*` is pushed, `.github/workflows/release.yml` automatically builds the frontend, builds binaries for 4 platforms, and creates a GitHub Release with `install.sh`, the archives, `checksums.txt`, `manifest.json`, and (when signing is enabled) `manifest.json.sig` attached.

```bash
git tag v0.1.0
git push origin v0.1.0
```

Release signing is enabled by creating an Ed25519 key and storing the private key as the repository secret `RELEASE_SIGNING_KEY`. Release builds derive the public key and embed it into the binary; the updater then requires a valid `manifest.json` signature for future releases.

```bash
openssl genpkey -algorithm ED25519 -out release-signing-key.pem
gh secret set RELEASE_SIGNING_KEY < release-signing-key.pem
# Store release-signing-key.pem offline in a secure location; do not commit it.
```

Set `UPDATE_REQUIRE_SIGNATURE=true` to make the updater fail closed if no signing public key is embedded, or `UPDATE_SIGNING_PUBLIC_KEY` (base64-encoded PEM) to supply a key elsewhere. Releases built before signing was configured remain unsigned.

## System Updates

- `ai-routing-server --version` and `/api/version` expose the build version, commit, and build date. `/readyz` verifies database connectivity, the required migration is applied, system settings load, and an AES-GCM cipher round-trip succeeds.
- The server periodically checks GitHub Releases and shows results and release notes in the admin console under **System Settings → System Update**. Administrators can configure automatic checks, the check interval (1–168 hours), and the release channel (`stable` or `beta`) in the admin UI. Environment variables `UPDATE_CHECK_ENABLED`, `UPDATE_CHECK_INTERVAL`, `UPDATE_CHANNEL`, `UPDATE_REPO`, and `UPDATE_API_BASE_URL` override the stored settings when explicitly set.
- On native systemd installs created by `install.sh --systemd`, an independent root-owned `ai-routing-updater` service (separate `ai-routing-updater` binary) is available over a local Unix socket. Administrators with the `admin.update` permission can apply an update, view recent update history, and roll back to the previous binary from the same admin page.
  - Flow: download release → verify signed `manifest.json` (when the release embeds a signing public key), compatibility metadata, and archive SHA-256 → refuse downgrades unless `UPDATE_ALLOW_DOWNGRADE=true` and enforce `minimum_upgrade_from` → check free disk space (`UPDATE_MIN_FREE_MB`, default 256 MB) → stop the service and drain in-flight requests → create and verify a PostgreSQL backup with `pg_dump`/`pg_restore` → swap the binary → start the service → wait for `/readyz`.
  - `manifest.json` includes `channel`, `minimum_upgrade_from`, `schema_version`, `requires_migration`, `requires_restart`, `rollback_compatible`, and `security_update`. If a migration file contains `-- rollback-compatible: false`, automatic and manual binary rollback are disabled for that release.
  - Declaring `admin.update` for apply/rollback also requires re-entering the administrator password (step-up confirmation) and is recorded in the audit log.
  - During drain, `/readyz` reports `draining`, new `/v1/*`, `/v1beta/*`, and `/me/playground/chat` requests receive `503` with `Retry-After`, and already accepted requests finish up to `SHUTDOWN_TIMEOUT`. Startup reservation recovery only releases reservations older than 15 minutes, avoiding interference with overlapping instances.
  - If backup, install, startup, or readiness fails, the previous binary is restored automatically. The database is **not** restored automatically, to protect billing and usage records written after the backup. Manual rollback also restores only the binary.
  - Pre-update backup retention (1–50), update webhook/email notifications, and scheduled auto-apply (UTC `HH:MM`, at most once per day, disabled by default, systemd installs only) are configurable in the admin update settings. Webhooks receive a JSON POST and can trigger external CI/CD or platform deploy hooks.
  - Update checking only is available in container deployments. For Docker Compose image deployments, merge `docker-compose.ghcr.yml` and run `COMPOSE_FILE=docker-compose.yml:docker-compose.ghcr.yml scripts/docker-update.sh` on the Docker host (do not mount the Docker socket into the app); for Railway use a deploy hook or manual redeploy; for Kubernetes update the Deployment image through your GitOps/CD controller.

### Update Rehearsal

Before running an update on a production host, rehearse with the real signed release assets in a non-root sandbox (fake systemctl/pg_dump shims; no host service or database is touched):

```bash
TARGET_VERSION=v0.5.0 OLD_VERSION=v0.4.0 sh scripts/rehearsal-updater.sh
```

This downloads the real `ai-routing-server` and `ai-routing-updater` binaries, verifies the signed manifest, performs the update, then repeats the flow with a forced readiness failure to verify automatic rollback. On a staging systemd host, also verify `systemctl status ai-routing-server ai-routing-updater`, `journalctl -u ai-routing-updater`, backup files, admin update/rollback, and `restore-drill` against a copy of the database before using production.

## Backup and Restore

Backups use `pg_dump`/`pg_restore` (PostgreSQL 16 client tools must be installed where the command runs).

```bash
# Create and verify a custom-format backup with a .sha256 sidecar; keep the newest 5
DATABASE_URL='postgres://...' ai-routing-server backup --dir /var/backups/ai-routing-server --keep 5

# Restore (stop the service first; requires --confirm and verifies the sidecar)
sudo systemctl stop ai-routing-server
DATABASE_URL='postgres://...' ai-routing-server restore /var/backups/ai-routing-server/ai-routing-server_YYYYMMDDTHHMMSSZ.dump --confirm
sudo systemctl start ai-routing-server
```

Restore runs with `--clean --if-exists --single-transaction`. On systemd installs, `install.sh --systemd` also enables a daily `ai-routing-backup.timer` (03:00 local system time, 7 backups retained in `/var/lib/ai-routing-server/backups`).

```bash
# Restore rehearsal: restores into a temporary database on the same server, checks schema_migrations, and drops it
DATABASE_URL='postgres://...' ai-routing-server restore-drill /var/backups/ai-routing-server/ai-routing-server_YYYYMMDDTHHMMSSZ.dump
```

Back up the environment file and `MASTER_KEY` separately as a passphrase-encrypted file (AES-256-GCM + Argon2id). Store the passphrase outside the server/backup directory:

```bash
BACKUP_PASSPHRASE='a-long-passphrase' ai-routing-server backup-secrets \
  --env-file /etc/ai-routing-server/ai-routing-server.env \
  --out /secure/ai-routing-server-secrets.enc

# Restore (stop the service first; --confirm overwrites the env file)
sudo systemctl stop ai-routing-server
BACKUP_PASSPHRASE='a-long-passphrase' ai-routing-server restore-secrets \
  --in /secure/ai-routing-server-secrets.enc --out /etc/ai-routing-server/ai-routing-server.env --confirm
sudo systemctl start ai-routing-server
```

Losing `MASTER_KEY` makes encrypted provider keys, BYOK credentials, 2FA secrets, and stored bodies unrecoverable. Do not store plaintext `MASTER_KEY` alongside database backups.

## Quick Start (Docker Compose)

```bash
cp .env.example .env
# Set POSTGRES_PASSWORD and MASTER_KEY (openssl rand -base64 32) in the .env file.
docker compose up -d --build
```

Open `http://localhost:8080` in your browser and **sign up for the first account to automatically become the top-level Admin**. After that, all operational settings — providers, models, aliases, policy groups, currency, timezone, and more — can be configured directly from the admin web UI.

## Key Features (Phases 1–2)

- **Single binary (Go + React `//go:embed`)**: Built-in React + TypeScript + Vite + Tailwind CSS + shadcn/ui + i18n (Korean/English) UI
- **4+1 inbound protocol pass-through & real-time cross-protocol translation**:
  - OpenAI Chat Completions (`/v1/chat/completions`), Responses (`/v1/responses`), Embeddings (`/v1/embeddings`), Models (`/v1/models`)
  - Anthropic Messages (`/v1/messages`, `/v1/messages/count_tokens`) + automatic Claude Code `[1m]` suffix stripping and `anthropic-beta` merging
  - Google Gemini Native (`/v1beta/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens`, `:embedContent`, `:batchEmbedContents`, `/v1beta/models`)
  - Same-format requests pass through 100% unmodified; cross-format requests are translated via a canonical internal format (Canonical IR) with real-time streaming (SSE), parallel tool calls, `previous_response_id` conversation state restoration, embeddings, and token estimation (`/count_tokens`, `:countTokens`)
  - Model aliases/wildcard patterns, per-API-key forced default model (`forced_model`), and per-virtual-model policy for unsupported features (`error` / `strip`)
- **Conversation logging policies (①–⑥), sensitive data masking & automatic retention expiry**:
  - System defaults + per-policy-group overrides for ①–⑥, and a single «Data Sharing and Conversation Logging» onboarding toggle right after sign-up
  - AES-256-GCM encrypted body store (`BodyStore`), real-time upstream original preserved while stored bodies are masked (6 built-in presets + custom RE2 regexes and admin sample tests)
  - Automatic retention expiry worker (cost/token aggregation metadata is retained), user soft deletion, and admin audit log for body access
- **Terms of service and conversation logging notices (i18n templates)**:
  - Disabled by default on initial installation; admins can enable, edit Markdown, revise versions, and add documents from the admin web UI
  - The conversation logging notice includes an automatically generated summary of the server's current logging policy; when terms are revised or the logging policy changes, web re-consent is required (existing router API key calls continue without interruption)
  - > **Legal disclaimer:** The built-in Korean/English terms example templates are reference material for operational convenience and are **not legal advice**. Each operator must review and adapt them to the laws and organizational policies in their jurisdiction.
- **Accounts, policy groups, billing & localized currency display**:
  - First sign-up automatically becomes admin (concurrency-safe DB transaction); subsequent users join the default «User» group (initial quota `0` restricts chat)
  - `/v1/*` · `/v1beta/*` (API key only) ↔ `/me/*` (session + CSRF, enforces self-scope and prevents IDOR) ↔ `/admin/*` (fine-grained permission checks and optional separate-port isolation via `ADMIN_LISTEN_ADDR`)
  - nano-USD (`1e-9 USD`) precision ledger; group default quota is consumed first, then personal top-up balance; fixed/automatic exchange rate display
- **Admin model operations tools**:
  - Fetch provider model lists and bulk-register models; automatic OpenRouter price filling including tiered long-context pricing
  - Model playground (`/playground`, `self.playground` permission — included in the default «User» group): test real routing, fallback, and cross-protocol translation for allowed virtual models in a streaming chat (quota and request logging apply the same as regular API calls)

## Local Development and Testing

```bash
make build-web
make test-race
make build
```

## CI/CD

GitHub Actions workflows (`.github/workflows/ci-cd.yml`) automatically run on pull requests and `main` pushes:

- **CI**: Migration guardrails (`scripts/check-migrations.sh` rejects edits to released migrations and unreviewed destructive SQL), frontend (`web`) `npm ci` and production build, `go vet ./...`, full `go test -p 1 ./...` against an isolated PostgreSQL service container, single binary build and artifact upload
- **CD (`main` push)**: After CI succeeds, build a container image with the multi-stage Dockerfile and push it to GHCR (`ghcr.io/<owner>/<repo>:latest`, `sha-<commit>`)
- **Release (`v*` tag push)**: `.github/workflows/release.yml` attaches linux/darwin · amd64/arm64 binary archives, `install.sh`, and `checksums.txt` to a GitHub Release

To deploy the latest image on an operational server, run the following after merging to `main`:

```bash
docker pull ghcr.io/<owner>/<repo>:latest
# Update the image tag in docker compose or your deployment environment, then restart
```
