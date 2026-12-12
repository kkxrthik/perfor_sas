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

## k6 Worker Image and Docker Execution

### Requirements

- Docker Desktop (Windows/macOS with Linux containers enabled) or Docker Engine (Linux).
- Ensure the Docker daemon is running before starting the backend worker (`docker version` and `docker info` must succeed without errors).

### Build the Worker Image

Build the dedicated worker image from the repository root:

```bash
docker build -f infrastructure/docker/k6-worker/Dockerfile -t pertaas-k6-worker:local .
```

The image uses `grafana/k6:0.56.0`, pre-creates `/work` and `/out` owned by UID/GID `12345:12345`, runs as non-root `12345:12345`, and contains no application secrets or credentials.

### Environment Variables (`backend/.env`)

Copy `backend/.env.example` to `backend/.env` and verify the worker configuration (all values shown are defaults; never commit `backend/.env` or real credentials):

- `K6_EXECUTION_MODE=docker`: Default isolated Docker worker mode (`local` switches back to the host/WSL k6 runner).
- `DOCKER_BINARY=docker`: Docker CLI binary used by the backend.
- `K6_WORKER_IMAGE=pertaas-k6-worker:local`: Container image executed for each test job.
- `K6_WORKER_NETWORK=bridge`: Docker network attached to worker containers.
- `K6_WORKER_CPUS=1.0`: CPU quota enforced per worker container (`--cpus`).
- `K6_WORKER_MEMORY=512m`: Memory limit enforced per worker container (`--memory`).
- `K6_EXECUTION_GRACE_PERIOD=15s`: Shutdown grace buffer added on top of test duration + request timeout.
- `WORKER_ENABLED=true`: Enables the background PostgreSQL queue worker.
- `WORKER_POLL_INTERVAL=1s`: Queue poll interval when idle.
- `K6_BINARY_PATH=k6`, `K6_USE_WSL=auto`: Used only when `K6_EXECUTION_MODE=local`.

### How Docker Execution Works

1. The Go worker claims a `QUEUED` job via PostgreSQL `FOR UPDATE SKIP LOCKED`, decrypts any target credentials in memory, and re-validates the target URL and DNS resolution immediately before execution.
2. `DockerRunner` creates a private per-job temporary directory on the host with a read-only script directory (`work/test.js`) and a summary output directory (`out/`).
3. It runs one container per job with:
   - `--read-only` root filesystem and `--tmpfs /tmp:rw,noexec,nosuid,size=64m`
   - `--mount type=bind,src=<work>,dst=/work,readonly` and `--mount type=bind,src=<out>,dst=/out`
   - `--cap-drop ALL` and `--security-opt no-new-privileges:true`
   - `--user 12345:12345` (non-root)
   - `--cpus`, `--memory`, and `--pids-limit 128`
   - No Docker socket mount, no `--privileged`, and no credentials in container environment variables or CLI arguments
   - k6 `options.hosts` pinning for the validated hostname IP and `redirects: 0`
4. k6 writes metrics to `/out/summary.json`; stdout/stderr are redacted before persistence, and `DockerRunner` force-removes the container (`docker rm -f`) with a bounded timeout on completion, cancellation, timeout, failure, or graceful worker shutdown, and deletes the temporary host directory.

### Switching to Local Execution

Set `K6_EXECUTION_MODE=local` in `backend/.env` and restart the Go backend to run `k6` directly (or via `wsl.exe` on Windows when `K6_USE_WSL=auto`).

### Troubleshooting Docker Desktop & WSL2 Connectivity

- Verify the daemon and active context in Windows PowerShell:

  ```powershell
  docker context ls
  docker version
  docker info
  ```

- If `docker version` reports `npipe:////./pipe/docker_engine: Access is denied` or cannot connect to the daemon:
  1. Ensure **Docker Desktop** is running (`Start-Process "C:\Program Files\Docker\Docker\Docker Desktop.exe"` or open Docker Desktop and wait for Engine running status).
  2. In Docker Desktop **Settings -> General**, keep **Use the WSL 2 based engine** enabled; in **Settings -> Resources -> WSL Integration**, enable integration for your Ubuntu distro if running Linux/WSL commands.
  3. Confirm the current Windows user has permission to read `%USERPROFILE%\.docker\config.json` and access the `docker-users` group / Docker Desktop named pipe (`//./pipe/docker_engine`), and switch context if needed (`docker context use desktop-linux`).

### Remaining Production Security Requirements

- **Network-level egress filtering:** Docker's default `bridge` network does not prevent containers from reaching host, LAN, or cloud metadata IP addresses by itself. In production, attach workers via `K6_WORKER_NETWORK` to a dedicated isolated Docker network enforced by host firewall / `iptables` / `nftables` or network policy rules that block RFC1918 private ranges (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), loopback (`127.0.0.0/8`, `::1/128`), link-local and cloud metadata (`169.254.0.0/16`, `fe80::/10`), and CGNAT (`100.64.0.0/10`) while allowing public HTTP/HTTPS egress.
- **Control-plane / Docker socket isolation:** Keep the Docker daemon access restricted strictly to the backend worker host process (never mount the Docker socket into k6 worker containers).

## Kubernetes Job Orchestration (`K6_EXECUTION_MODE=kubernetes`)

PerTaaS can orchestrate each test execution as an isolated ephemeral Kubernetes `batch/v1` Job in a dedicated namespace (`pertaas-workers`).

### Apply Cluster Manifests

```bash
kubectl apply -k infrastructure/k8s
```

The manifests provision:

- **Namespace (`infrastructure/k8s/namespace.yaml`):** `pertaas-workers` with Pod Security Admission (`enforce: restricted`, `audit: restricted`, `warn: restricted`).
- **Least-Privilege RBAC (`infrastructure/k8s/rbac.yaml`):**
  - `pertaas-backend` ServiceAccount bound to a namespace-scoped `Role` (`jobs`, `pods`, `pods/log`, and `secrets` in `pertaas-workers` only).
  - `pertaas-k6-worker` ServiceAccount with `automountServiceAccountToken: false` and zero RBAC permissions.
- **NetworkPolicy (`infrastructure/k8s/networkpolicy.yaml`):** Blocks all ingress, allows DNS (`53/UDP`, `53/TCP` to `kube-system`), and allows public HTTP/HTTPS egress (`80/TCP`, `443/TCP`) while blocking RFC1918 private networks, loopback, link-local/metadata (`169.254.0.0/16`), and CGNAT (`100.64.0.0/10`).
- **Quota & Limits (`infrastructure/k8s/limits.yaml`):** Namespace `LimitRange` and `ResourceQuota`.

### Backend Configuration & Lifecycle

- Set `K6_EXECUTION_MODE=kubernetes` and configure `K8S_NAMESPACE`, `K8S_IN_CLUSTER`, `K8S_KUBECONFIG`, `K8S_CONTEXT`, `K8S_WORKER_IMAGE`, resource requests/limits (`K8S_WORKER_CPU_*`, `K8S_WORKER_MEMORY_*`), `K8S_JOB_TTL_SECONDS`, and `K8S_RECONCILE_INTERVAL` in `backend/.env`.
- Each claimed test creates an immutable Kubernetes `Secret` containing the deterministic generated k6 script (never raw user JS or Pod env/CLI credentials), launches a hardened `batch/v1` Job (`runAsNonRoot: true`, UID/GID `12345`, `readOnlyRootFilesystem: true`, dropped `ALL` capabilities, `seccompProfile: RuntimeDefault`, `backoffLimit: 0`, `activeDeadlineSeconds`), records `k8s_namespace`, `k8s_job_name`, and `k8s_pod_name` on `test_jobs`, collects redacted Pod logs and metrics, and cleans up Jobs, Pods, and Secrets on completion, failure, timeout, cancellation, or crash reconciliation.

## Prometheus Monitoring & Grafana Dashboards

PerTaaS separates platform infrastructure telemetry from user target application performance summaries:

- **Prometheus (time-series infrastructure metrics):** Scrapes `GET /metrics` on the Go backend (`pertaas-backend`) and container resource metrics from cAdvisor (`cadvisor:8080` locally, or kubelet cAdvisor via [prometheus-k8s.yml](prometheus/prometheus-k8s.yml) in Kubernetes).
- **PostgreSQL (final test summaries):** Stores final user test execution outputs and target HTTP metrics (`test_results`), never high-frequency platform monitoring samples.

### Collected Metrics (`GET /metrics`)

- `pertaas_backend_requests_total` (`method`, `route`, `status`)
- `pertaas_backend_request_duration_seconds` (`method`, `route`, `status`)
- `pertaas_backend_errors_total` (`method`, `route`, `status`, `error_class`)
- `pertaas_backend_in_flight_requests`
- `pertaas_active_test_jobs`, `pertaas_queued_test_jobs`, `pertaas_db_up`
- `pertaas_running_workers` (`execution_mode`)
- `pertaas_worker_failures_total` (`execution_mode`, `reason`)
- `pertaas_test_jobs_finished_total` (`execution_mode`, `status`)
- `pertaas_job_execution_duration_seconds` (`execution_mode`, `status`)
- `pertaas_worker_cpu_usage_percent`, `pertaas_worker_cpu_seconds_total`, `pertaas_worker_memory_usage_bytes`, `pertaas_worker_peak_memory_bytes` (`execution_mode`)
- Standard Go runtime (`go_*`) and process (`process_*`) metrics

### Start Monitoring Stack

```bash
cd infrastructure
docker compose up -d
```

- **Prometheus UI:** `http://localhost:9090` ([prometheus.yml](prometheus/prometheus.yml))
- **Grafana UI:** `http://localhost:3000` (default credentials configured via `GRAFANA_ADMIN_USER` / `GRAFANA_ADMIN_PASSWORD`)
- **Provisioned Dashboards** ([grafana/dashboards](grafana/dashboards)):
  1. `PerTaaS - Backend Health`
  2. `PerTaaS - Test Job Execution`
  3. `PerTaaS - Worker Resource Usage`
  4. `PerTaaS - Platform Performance`
  5. `PerTaaS - Distributed Load Generation` (parent activity, worker pod count/startup/execution/failures/completion, and cAdvisor worker memory)

## Planned Components

- **Docker**: Container definitions for the React frontend, Go backend API, and k6 test runner workers.
- **PostgreSQL**: Backing relational database for test configurations, run metadata, and results.
- **Kubernetes**: Deployments, Services, Jobs (for ephemeral k6 load test runs), and ConfigMaps/Secrets templates.
