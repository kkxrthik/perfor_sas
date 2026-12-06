# Infrastructure

This directory holds containerization, local service orchestration, and Kubernetes deployment manifests for PerTaaS.

## Local PostgreSQL (Docker Compose)

1. Create a local environment file from the template (never commit `.env`):

   ```bash
   cp .env.example .env
   ```

2. Update `POSTGRES_USER` and `POSTGRES_PASSWORD` in `infrastructure/.env`.

3. Start PostgreSQL:

   ```bash
   cd infrastructure
   docker compose up -d
   ```

4. Check container health:

   ```bash
   docker compose ps
   ```

## k6 Worker Image

Build the dedicated worker image from the repository root:

```bash
docker build -f infrastructure/docker/k6-worker/Dockerfile -t pertaas-k6-worker:local .
```

Set `K6_EXECUTION_MODE=docker` in `backend/.env` to run each job in its own
container. The backend invokes the Docker CLI; only a private, read-only job
script directory is mounted. Each container runs as UID 12345 with a read-only
root filesystem, no Linux capabilities, no-new-privileges, a PID cap, and CPU
and memory limits. Output and the k6 summary are collected before the container
is force-removed. `K6_EXECUTION_MODE=local` keeps the existing local k6 runner
available for development.

The worker network is configured by `K6_WORKER_NETWORK`. The default `bridge`
supports local development. In production, set it to a dedicated Docker network
whose host firewall blocks private, loopback, link-local, metadata, and other
internal ranges while permitting the public internet. Docker does not provide
per-container egress filtering on its default bridge. The backend also resolves
and validates each destination, pins k6 to that validated address, and disables
redirects to reduce DNS rebinding and redirect based SSRF.

## Planned Components

- **Docker**: Container definitions for the React frontend, Go backend API, and k6 test runner workers.
- **PostgreSQL**: Backing relational database for test configurations, run metadata, and results.
- **Kubernetes**: Deployments, Services, Jobs (for ephemeral k6 load test runs), and ConfigMaps/Secrets templates.
