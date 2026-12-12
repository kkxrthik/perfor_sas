import { ArrowLeft, BarChart3, RefreshCw, Square } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { ErrorBanner, LoadingState } from "../components/StateFeedback";
import { JobStatusBadge, MethodBadge } from "../components/StatusBadge";
import type { DistributedWorkerJob, TestJob } from "../types/api";
import { formatDateTime } from "../utils/format";

export function TestExecutionPage() {
  const { id } = useParams<{ id: string }>();

  const [job, setJob] = useState<TestJob | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [stopping, setStopping] = useState(false);
  const [workers,setWorkers]=useState<DistributedWorkerJob[]>([]);

  const loadJob = useCallback(async (silent = false) => {
    if (!id) return;
    if (!silent) setLoading(true);
    try {
      const res = await api.getTest(id);
      setJob(res.job);
      if(res.job.configuration.distributed){const workerRes=await api.getTestWorkers(id);setWorkers(workerRes.workers)}else{setWorkers([])}
      setError("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load test job status.");
    } finally {
      if (!silent) setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void loadJob(false);
  }, [loadJob]);

  useEffect(() => {
    if (!job || (job.status !== "QUEUED" && job.status !== "RUNNING")) {
      return;
    }
    const timer = window.setInterval(() => {
      void loadJob(true);
    }, 2000);
    return () => window.clearInterval(timer);
  }, [job, loadJob]);

  const handleStop = async () => {
    if (!id) return;
    setStopping(true);
    setError("");
    try {
      const res = await api.stopTest(id);
      setJob(res.job);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to stop test job.");
    } finally {
      setStopping(false);
    }
  };

  const canStop = job?.status === "QUEUED" || job?.status === "RUNNING";

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <Link to="/tests" className="back-link">
            <ArrowLeft size={15} aria-hidden="true" />
            <span>Back to Test History</span>
          </Link>
          <h1>Test Execution Status</h1>
        </div>

        <div className="header-actions">
          <button type="button" className="btn btn-secondary" onClick={() => void loadJob(false)}>
            <RefreshCw size={15} aria-hidden="true" />
            <span>Refresh</span>
          </button>
          {canStop ? (
            <button
              type="button"
              className="btn btn-danger"
              disabled={stopping}
              onClick={() => void handleStop()}
            >
              <Square size={14} aria-hidden="true" />
              <span>{stopping ? "Stopping..." : "Stop Test"}</span>
            </button>
          ) : null}
          {job?.status === "COMPLETED" ? (
            <Link to={`/tests/${job.id}/results`} className="btn btn-primary">
              <BarChart3 size={15} aria-hidden="true" />
              <span>View Report</span>
            </Link>
          ) : null}
        </div>
      </div>

      <ErrorBanner message={error} onRetry={() => void loadJob(false)} />

      {loading && !job ? (
        <LoadingState message="Fetching execution status..." />
      ) : job ? (
        <>
          <section className="card">
            <div className="section-header">
              <div>
                <h2>{job.configuration.name}</h2>
                <div className="cell-mono">{job.id}</div>
              </div>
              <JobStatusBadge status={job.status} />
            </div>

            {job.error_message ? (
              <div className="error-banner" role="alert">
                <span>{job.error_message}</span>
              </div>
            ) : null}

            <div className="preview-grid">
              <div>
                <span className="muted-text">Endpoint</span>
                <div className="inline-meta">
                  <MethodBadge method={job.configuration.method} />
                  <span className="cell-mono">{job.configuration.url}</span>
                </div>
              </div>
              <div>
                <span className="muted-text">Load Parameters</span>
                <div>
                  {job.configuration.virtual_users} VUs · {job.configuration.duration_seconds}s · timeout{" "}
                  {job.configuration.timeout_seconds}s
                </div>
              </div>
              <div>
                <span className="muted-text">Created</span>
                <div>{formatDateTime(job.created_at)}</div>
              </div>
              <div>
                <span className="muted-text">Started</span>
                <div>{formatDateTime(job.started_at)}</div>
              </div>
              <div>
                <span className="muted-text">Completed</span>
                <div>{formatDateTime(job.completed_at)}</div>
              </div>
              <div>
                <span className="muted-text">Exit Code</span>
                <div className="cell-mono">{job.exit_code ?? "—"}</div>
              </div>
            </div>
          </section>

          {job.configuration.distributed ? <section className="card"><h2>Distributed workers</h2><p>{job.configuration.distributed.worker_count} workers · allocation {job.configuration.distributed.allocations.join(" + ")} VUs · common planned start {formatDateTime(job.configuration.distributed.start_at)}</p><div className="table-wrap"><table className="data-table"><thead><tr><th>Worker</th><th>VUs</th><th>Status</th><th>Requests</th><th>Avg / P95 / P99</th></tr></thead><tbody>{workers.map(worker=><tr key={worker.id}><td>{worker.worker_index}</td><td>{worker.virtual_users}</td><td><JobStatusBadge status={worker.status}/></td><td>{worker.metrics?.total_requests.toLocaleString()??"—"}</td><td>{worker.metrics?`${worker.metrics.average_latency.toFixed(1)} / ${worker.metrics.p95_latency.toFixed(1)} / ${worker.metrics.p99_latency.toFixed(1)} ms`:"—"}</td></tr>)}</tbody></table></div></section>:null}

          <section className="card">
            <h2>k6 Execution Logs</h2>
            <div className="logs-grid">
              <div>
                <h3>Stdout</h3>
                <pre className="log-box">{job.stdout || "No stdout output recorded yet."}</pre>
              </div>
              <div>
                <h3>Stderr</h3>
                <pre className="log-box">{job.stderr || "No stderr output recorded."}</pre>
              </div>
            </div>
          </section>
        </>
      ) : null}
    </div>
  );
}
