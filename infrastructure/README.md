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

## Planned Components

- **Docker**: Container definitions for the React frontend, Go backend API, and k6 test runner workers.
- **PostgreSQL**: Backing relational database for test configurations, run metadata, and results.
- **Kubernetes**: Deployments, Services, Jobs (for ephemeral k6 load test runs), and ConfigMaps/Secrets templates.
