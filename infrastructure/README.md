# Infrastructure

This directory holds containerization, local service orchestration, and Kubernetes deployment manifests for PerTaaS.

## Planned Components

- **Docker**: Container definitions for the React frontend, Go backend API, and k6 test runner workers.
- **PostgreSQL**: Backing relational database for test configurations, run metadata, and results.
- **Kubernetes**: Deployments, Services, Jobs (for ephemeral k6 load test runs), and ConfigMaps/Secrets templates.
