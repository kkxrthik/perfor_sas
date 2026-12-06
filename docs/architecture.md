# PerTaaS Architecture

## Overview

PerTaaS (Performance Testing as a Service) provides a web control plane and distributed execution pipeline for running automated load and stress tests with k6.

## Core Components

1. **Frontend (`frontend/`)**
   - Built with React, TypeScript, and Vite.
   - Serves as the user-facing dashboard for configuring test plans, monitoring test runs, and inspecting latency/throughput metrics.
   - Communicates with the backend over HTTP/REST using `VITE_API_BASE_URL`.

2. **Backend (`backend/`)**
   - Built with Go.
   - Exposes the control-plane API, validates test definitions, schedules k6 test executions, and persists run metadata to PostgreSQL.

3. **Database (PostgreSQL)**
   - Stores projects, test scripts/scenarios, run history, and aggregated result summaries.

4. **Performance Engine (k6)**
   - Executes load test scripts as isolated processes or containerized Kubernetes Jobs.

5. **Infrastructure (`infrastructure/`)**
   - Houses Docker images and Kubernetes manifests for deploying the control plane and scaling ephemeral k6 runner pods.
