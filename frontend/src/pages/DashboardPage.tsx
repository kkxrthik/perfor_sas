import { Activity, AlertTriangle, CheckCircle2, Clock, Play, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import { JobStatusBadge, MethodBadge } from "../components/StatusBadge";
import type { DashboardSummary } from "../types/api";
import { formatDateTime, formatMs, formatNumber, formatPercent } from "../utils/format";

export function DashboardPage() {
  const [summary, setSummary] = useState<DashboardSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const loadSummary = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const data = await api.getDashboardSummary();
      setSummary(data);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load dashboard summary.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadSummary();
  }, [loadSummary]);

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <h1>Dashboard Overview</h1>
          <p className="muted-text">Real-time execution summary from your PerTaaS workspace</p>
        </div>
        <div className="header-actions">
          <button type="button" className="btn btn-secondary" onClick={() => void loadSummary()} disabled={loading}>
            <RefreshCw size={15} aria-hidden="true" />
            <span>Refresh</span>
          </button>
          <Link to="/test-configs/new" className="btn btn-primary">
            <Play size={15} aria-hidden="true" />
            <span>New Test</span>
          </Link>
        </div>
      </div>

      <ErrorBanner message={error} onRetry={() => void loadSummary()} />

      {loading && !summary ? (
        <LoadingState message="Loading dashboard metrics..." />
      ) : summary ? (
        <>
          <section className="kpi-grid" aria-label="Dashboard metrics">
            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Total Tests</span>
                <Activity size={17} className="muted-icon" aria-hidden="true" />
              </div>
              <div className="kpi-value">{formatNumber(summary.total_tests)}</div>
              <div className="kpi-sub">
                {formatNumber(summary.queued_tests)} queued · {formatNumber(summary.running_tests)} running
              </div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Completed Tests</span>
                <CheckCircle2 size={17} className="text-success" aria-hidden="true" />
              </div>
              <div className="kpi-value">{formatNumber(summary.completed_tests)}</div>
              <div className="kpi-sub">{formatNumber(summary.cancelled_tests)} cancelled</div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Failed Tests</span>
                <AlertTriangle size={17} className="text-danger" aria-hidden="true" />
              </div>
              <div className="kpi-value">{formatNumber(summary.failed_tests)}</div>
              <div className="kpi-sub">Includes execution failures & timeouts</div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Average Latency</span>
                <Clock size={17} className="text-accent" aria-hidden="true" />
              </div>
              <div className="kpi-value">{formatMs(summary.average_latency)}</div>
              <div className="kpi-sub">Mean across recorded test results</div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Average Error Rate</span>
                <AlertTriangle size={17} className="text-warning" aria-hidden="true" />
              </div>
              <div className="kpi-value">{formatPercent(summary.average_error_rate)}</div>
              <div className="kpi-sub">Mean HTTP failure rate</div>
            </div>
          </section>

          <section className="card">
            <div className="section-header">
              <h2>Recent Test Activity</h2>
              <Link to="/tests" className="text-link">
                View all history
              </Link>
            </div>

            {summary.recent_tests.length === 0 ? (
              <EmptyState
                title="No test runs yet"
                description="Configure your first k6 load test to start capturing latency and throughput metrics."
                action={
                  <Link to="/test-configs/new" className="btn btn-primary">
                    Configure a Test
                  </Link>
                }
              />
            ) : (
              <div className="table-wrap">
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>Test / Target</th>
                      <th>Method</th>
                      <th>Load</th>
                      <th>Status</th>
                      <th>Created</th>
                      <th>Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {summary.recent_tests.map((job) => (
                      <tr key={job.id}>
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
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </>
      ) : null}
    </div>
  );
}
