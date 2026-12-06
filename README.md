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

### 1. Frontend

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

### 2. Backend

```bash
cd backend
cp .env.example .env
go run ./cmd/server
```

Verify the health endpoint:

```bash
curl http://localhost:8080/healthz
```

Build the backend binary:

```bash
cd backend
go build ./...
```
