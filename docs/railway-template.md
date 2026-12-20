# Deploy and Host AI-Routing-server

AI-Routing-server is a self-hosted AI API gateway that exposes an OpenAI-compatible API and routes requests across multiple upstream AI providers. It includes an administrator console, API key management, usage metering, billing controls, and operational settings in a single Go binary with a bundled web UI.

## About Hosting

This template creates a Railway project with two services:

- **ai-routing-server** — built from the repository's root `Dockerfile` and connected to the bundled PostgreSQL service through `DATABASE_URL`.
- **Postgres** — a persistent PostgreSQL database with a volume for application data.

`MASTER_KEY` is generated automatically during deployment using a Railway template secret function, so no manual key generation is required. `SECURE_COOKIES` is enabled by default and the healthcheck path is set to `/readyz`, which verifies the database connection and schema migrations before a deployment is considered ready.

After the first deployment finishes, generate a public domain in **Settings → Networking** if Railway did not create one automatically. Open the public URL and register the first account; that account becomes the initial administrator. Provider credentials, API keys, SMTP settings, policies, and other application options are managed in the web console after deployment.

## Why Deploy

- One-click deployment of the application and its PostgreSQL database.
- Compatible with OpenAI-style clients, SDKs, and tools through the routed API.
- Built-in admin console for providers, models, users, API keys, quotas, billing, and audit logs.
- Automatic database backups and a signed, self-hosted update workflow are available in addition to Railway redeploys.
- No external mail server is required to start; configure SMTP or another delivery method later if email verification or invitations are needed.

## Common Use Cases

- Run a private gateway that centralizes access to one or more AI model providers.
- Give a team a single OpenAI-compatible endpoint with per-key quotas and usage visibility.
- Prototype AI applications without exposing provider credentials to each client.
- Self-host an internal AI routing and billing layer with an administrative console.

## Dependencies for AI-Routing-server

- A Railway account and workspace with permission to deploy the repository.
- PostgreSQL, provisioned automatically by this template.
- Optional DNS access for a custom domain.
- Optional SMTP credentials if you enable email verification or invitations.

### Deployment Dependencies

- Source repository: [Hemmin-AI/AI-Routing-server](https://github.com/Hemmin-AI/AI-Routing-server)
- Database service: [Railway PostgreSQL guide](https://docs.railway.com/guides/postgresql)
- Configuration reference: [Railway variables guide](https://docs.railway.com/guides/variables)

The deployed application exposes `/healthz` for liveness and `/readyz` for database and schema readiness. Keep the generated `MASTER_KEY` unchanged after first startup because it encrypts stored credentials and settings.
