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

You can install prebuilt binaries (linux/darwin, amd64/arm64) attached to GitHub Releases without cloning the repository. The installer verifies the SHA-256 checksum from `checksums.txt` before installing.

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

### Install as a systemd service (Linux, root)

On a server with PostgreSQL ready, the following installs the binary and creates the `airouter` system user, `/etc/ai-routing-server/ai-routing-server.env`, and `/etc/systemd/system/ai-routing-server.service`, then enables and starts the service. If `MASTER_KEY` is not provided, a secure random key is generated and written to the environment file.

```bash
curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh \
  | sudo env DATABASE_URL='postgres://airouter:airouter@127.0.0.1:5432/airouter?sslmode=disable' \
      LISTEN_ADDR=':8080' sh -s -- --systemd
```

- An existing environment file is preserved. Add `--force` to overwrite it.
- Additional environment variables such as `ADMIN_LISTEN_ADDR` and `SECURE_COOKIES` can be passed with `sudo env VAR=value ...`, or edited in `/etc/ai-routing-server/ai-routing-server.env` after installation and applied with `systemctl restart ai-routing-server`.
- To update, run the same install script again.

### Release Publishing

When a tag matching `v*` is pushed, `.github/workflows/release.yml` automatically builds the frontend, builds binaries for 4 platforms, and creates a GitHub Release with `install.sh`, the archives, and `checksums.txt` attached.

```bash
git tag v0.1.0
git push origin v0.1.0
```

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

- **CI**: Frontend (`web`) `npm ci` and production build, `go vet ./...`, full `go test -p 1 ./...` against an isolated PostgreSQL service container, single binary build and artifact upload
- **CD (`main` push)**: After CI succeeds, build a container image with the multi-stage Dockerfile and push it to GHCR (`ghcr.io/<owner>/<repo>:latest`, `sha-<commit>`)
- **Release (`v*` tag push)**: `.github/workflows/release.yml` attaches linux/darwin · amd64/arm64 binary archives, `install.sh`, and `checksums.txt` to a GitHub Release

To deploy the latest image on an operational server, run the following after merging to `main`:

```bash
docker pull ghcr.io/<owner>/<repo>:latest
# Update the image tag in docker compose or your deployment environment, then restart
```
