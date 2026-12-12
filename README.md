# PerTaaS

**Performance Testing as a Service** — a cloud-native platform for configuring, orchestrating, and analyzing performance and load tests powered by **k6**.

## Technology Stack

- **Frontend:** React + TypeScript + Vite
- **Backend:** Go
- **Database:** PostgreSQL
- **Performance Engine:** k6
- **Containerization:** Docker
- **Orchestration:** Kubernetes

## Repository Structure

```text
perTaas/
├── frontend/         # React + TypeScript + Vite web application
├── backend/          # Go API and test orchestration service
├── infrastructure/   # Docker and Kubernetes deployment configurations
├── docs/             # Architecture and technical documentation
├── .gitignore
└── README.md
```

For a high-level overview of how components interact, see [docs/architecture.md](docs/architecture.md).

## Getting Started

The frontend and backend are independent services and can be started separately.

### Prerequisites

- Node.js (v20+ recommended) and npm
- Go (v1.22+ recommended)
- Docker & Docker Compose (for local PostgreSQL)

### 1. Database (PostgreSQL)

```bash
cd infrastructure
cp .env.example .env
# Edit infrastructure/.env with local database credentials
docker compose up -d
```

Run SQL migrations from `backend/`:

```bash
cd backend
go run ./cmd/migrate up
```

### 2. Frontend

```bash
cd frontend
cp .env.example .env
npm install
npm run dev
```

Build for production:

```bash
cd frontend
npm run build
```

- **Build the isolated k6 worker Docker image** (default execution mode `K6_EXECUTION_MODE=docker`):

```bash
docker build -f infrastructure/docker/k6-worker/Dockerfile -t pertaas-k6-worker:local .
```

See [infrastructure/README.md](infrastructure/README.md) for Docker worker environment variables, CPU/memory limits, `K6_EXECUTION_MODE=local` fallback, WSL2 troubleshooting, and production egress firewall requirements.

### 3. Backend

```bash
cd backend
cp .env.example .env
# Configure DB_HOST, DB_PORT, DB_NAME, DB_USER, DB_PASSWORD, DB_SSLMODE
go run ./cmd/server
```

Verify liveness and database readiness endpoints:

```bash
curl http://localhost:8080/health
curl http://localhost:8080/health/ready
```

Build the backend binaries:

```bash
cd backend
go build ./...
```
# GitHub Actions CI

See [GitHub Actions CI integration](docs/github-actions.md) for creating a scoped CI token, configuring GitHub Secrets, and using the sample workflow in `docs/examples/github-actions/pertaas.yml`.

## Scheduled performance tests

PerTaaS supports one-time, daily, weekly and monthly test schedules in a selected timezone. See [Scheduled testing](docs/scheduled-testing.md) for setup, API endpoints, limits, daylight-saving behavior and the downtime catch-up policy.

Reusable test templates are available in the dashboard's **Template Library**. See [Reusable test templates](docs/test-templates.md) for built-in profiles, safe reuse, ownership, and API details.
