import { ArrowLeftRight, Play, RefreshCw, Square } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import { JobStatusBadge, MethodBadge } from "../components/StatusBadge";
import type { JobStatus, TestJob } from "../types/api";
import { formatDateTime, formatDurationSeconds } from "../utils/format";

const STATUS_FILTERS: Array<"ALL" | JobStatus> = [
  "ALL",
  "QUEUED",
  "RUNNING",
  "COMPLETED",
  "FAILED",
  "CANCELLED",
  "TIMED_OUT",
];

export function TestHistoryPage() {
  const navigate = useNavigate();
  const [jobs, setJobs] = useState<TestJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [statusFilter, setStatusFilter] = useState<"ALL" | JobStatus>("ALL");
  const [search, setSearch] = useState("");
  const [selectedForCompare, setSelectedForCompare] = useState<string[]>([]);

  const loadJobs = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await api.listTests();
      setJobs(res.jobs ?? []);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load test history.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadJobs();
  }, [loadJobs]);

  const handleStop = async (id: string) => {
    setError("");
    try {
      const res = await api.stopTest(id);
      setJobs((prev) => prev.map((j) => (j.id === id ? res.job : j)));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to stop test job.");
    }
  };

  const toggleCompareSelection = (id: string) => {
    setSelectedForCompare((prev) => {
      if (prev.includes(id)) {
        return prev.filter((item) => item !== id);
      }
      if (prev.length >= 2) {
        return [prev[1], id];
      }
      return [...prev, id];
    });
  };

  const filteredJobs = useMemo(() => {
    const q = search.trim().toLowerCase();
    return jobs.filter((job) => {
      if (statusFilter !== "ALL" && job.status !== statusFilter) {
        return false;
      }
      if (!q) return true;
      return (
        job.configuration.name.toLowerCase().includes(q) ||
        job.configuration.url.toLowerCase().includes(q) ||
        job.id.toLowerCase().includes(q)
      );
    });
  }, [jobs, statusFilter, search]);

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <h1>Test History</h1>
          <p className="muted-text">Track queued, active, and completed k6 executions</p>
        </div>
        <div className="header-actions">
          {selectedForCompare.length === 2 ? (
            <button
              type="button"
              className="btn btn-primary"
              onClick={() =>
                navigate(
                  `/tests/compare?baseline=${encodeURIComponent(selectedForCompare[0])}&candidate=${encodeURIComponent(selectedForCompare[1])}`,
                )
              }
            >
              <ArrowLeftRight size={15} aria-hidden="true" />
              <span>Compare Selected (2)</span>
            </button>
          ) : (
            <Link to="/tests/compare" className="btn btn-secondary">
              <ArrowLeftRight size={15} aria-hidden="true" />
              <span>Compare Runs</span>
            </Link>
          )}
          <button type="button" className="btn btn-secondary" onClick={() => void loadJobs()} disabled={loading}>
            <RefreshCw size={15} aria-hidden="true" />
            <span>Refresh</span>
          </button>
          <Link to="/test-configs/new" className="btn btn-primary">
            <Play size={15} aria-hidden="true" />
            <span>New Test</span>
          </Link>
        </div>
      </div>

      <section className="card filter-bar">
        <input
          type="search"
          placeholder="Search by job ID, name, or URL..."
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          aria-label="Search tests"
        />
        <select
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value as "ALL" | JobStatus)}
          aria-label="Filter by status"
        >
          {STATUS_FILTERS.map((st) => (
            <option key={st} value={st}>
              {st === "ALL" ? "All Statuses" : st}
            </option>
          ))}
        </select>
      </section>

      <ErrorBanner message={error} onRetry={() => void loadJobs()} />

      {loading ? (
        <LoadingState message="Loading test history..." />
      ) : filteredJobs.length === 0 ? (
        <EmptyState
          title="No matching tests found"
          description={
            jobs.length === 0
              ? "Run your first load test from Test Configuration to see execution history here."
              : "Adjust your search query or status filter to see tests."
          }
          action={
            jobs.length === 0 ? (
              <Link to="/test-configs/new" className="btn btn-primary">
                Run First Test
              </Link>
            ) : undefined
          }
        />
      ) : (
        <section className="card">
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Compare</th>
                  <th>Name / Target</th>
                  <th>Method</th>
                  <th>Load</th>
                  <th>Status</th>
                  <th>Run Time</th>
                  <th>Created</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {filteredJobs.map((job) => (
                  <tr key={job.id}>
                    <td>
                      {job.status === "COMPLETED" ? (
                        <input
                          type="checkbox"
                          checked={selectedForCompare.includes(job.id)}
                          onChange={() => toggleCompareSelection(job.id)}
                          aria-label={`Select ${job.configuration.name} for comparison`}
                          style={{ width: "auto" }}
                        />
                      ) : (
                        <span className="muted-text">—</span>
                      )}
                    </td>
                    <td>
                      <div className="cell-title">{job.configuration.name}</div>
                      <div className="cell-mono">{job.configuration.url}</div>
                    </td>
                    <td>
                      <MethodBadge method={job.configuration.method} />
                    </td>
                    <td className="cell-mono">
                      {job.configuration.virtual_users} VUs · {job.configuration.duration_seconds}s
                    </td>
                    <td>
                      <JobStatusBadge status={job.status} />
                    </td>
                    <td className="cell-mono">
                      {formatDurationSeconds(job.started_at, job.completed_at)}
                    </td>
                    <td className="muted-text">{formatDateTime(job.created_at)}</td>
                    <td>
                      <div className="table-actions">
                        <Link to={`/tests/${job.id}`} className="btn btn-secondary btn-sm">
                          Status
                        </Link>
                        {job.status === "COMPLETED" ? (
                          <Link to={`/tests/${job.id}/results`} className="btn btn-primary btn-sm">
                            Report
                          </Link>
                        ) : null}
                        {job.status === "QUEUED" || job.status === "RUNNING" ? (
                          <button
                            type="button"
                            className="btn btn-danger btn-sm"
                            onClick={() => void handleStop(job.id)}
                          >
                            <Square size={12} aria-hidden="true" />
                            <span>Stop</span>
                          </button>
                        ) : null}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
    </div>
  );
}
