import { ArrowLeft, ArrowLeftRight, CheckCircle2, ShieldAlert } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { ResultsCharts } from "../components/ResultsCharts";
import { ErrorBanner, LoadingState } from "../components/StateFeedback";
import { JobStatusBadge } from "../components/StatusBadge";
import type { TestJob, TestResultResponse, ThresholdConditionResult } from "../types/api";
import { formatDateTime, formatMs, formatNumber, formatPercent } from "../utils/format";

function formatConditionValue(val: number, unit: string): string {
  if (unit === "ms") return formatMs(val);
  if (unit === "%") return `${val.toFixed(2)}%`;
  if (unit === "req/s") return `${formatNumber(val, 2)} req/s`;
  return `${val} ${unit}`;
}

export function TestResultsPage() {
  const { id } = useParams<{ id: string }>();

  const [report, setReport] = useState<TestResultResponse | null>(null);
  const [job, setJob] = useState<TestJob | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const loadReport = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    setError("");
    try {
      const [resData, jobData] = await Promise.all([api.getTestResults(id), api.getTest(id)]);
      setReport(resData);
      setJob(jobData.job);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load performance report.");
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void loadReport();
  }, [loadReport]);

  const evaluation = report?.threshold_evaluation ?? report?.results.threshold_evaluation;
  const passedConditions: ThresholdConditionResult[] =
    evaluation?.conditions.filter((c) => c.passed) ?? [];
  const failedConditions: ThresholdConditionResult[] =
    evaluation?.conditions.filter((c) => !c.passed) ?? [];

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <Link to={id ? `/tests/${id}` : "/tests"} className="back-link">
            <ArrowLeft size={15} aria-hidden="true" />
            <span>Back to Execution Status</span>
          </Link>
          <h1>Performance Result Report</h1>
          {job ? (
            <p className="muted-text">
              {job.configuration.name} · {job.configuration.url}
            </p>
          ) : null}
        </div>
        {report ? (
          <div className="header-actions">
            <JobStatusBadge status={report.job_status} />
            <span className={`badge ${report.thresholds_passed ? "badge-success" : "badge-warning"}`}>
              {report.thresholds_passed ? (
                <>
                  <CheckCircle2 size={14} aria-hidden="true" />
                  <span>Thresholds Passed</span>
                </>
              ) : (
                <>
                  <ShieldAlert size={14} aria-hidden="true" />
                  <span>Thresholds Failed</span>
                </>
              )}
            </span>
            <Link to={`/tests/compare?candidate=${report.job_id}`} className="btn btn-secondary btn-sm">
              <ArrowLeftRight size={14} aria-hidden="true" />
              <span>Compare With Another Run</span>
            </Link>
          </div>
        ) : null}
      </div>

      <ErrorBanner message={error} onRetry={() => void loadReport()} />

      {loading ? (
        <LoadingState message="Loading performance metrics..." />
      ) : report ? (
        <>
          <section className="kpi-grid" aria-label="Report summary metrics">
            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Total Requests</span>
              </div>
              <div className="kpi-value">{formatNumber(report.results.total_requests)}</div>
              <div className="kpi-sub">
                {formatNumber(report.results.successful_requests)} ok ·{" "}
                {formatNumber(report.results.failed_requests)} failed
              </div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Throughput</span>
              </div>
              <div className="kpi-value">
                {formatNumber(report.results.requests_per_second, 2)} req/s
              </div>
              <div className="kpi-sub">
                {formatNumber(report.results.total_iterations)} iterations ·{" "}
                {formatNumber(report.results.actual_virtual_users)} VUs
              </div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Average Latency</span>
              </div>
              <div className="kpi-value">{formatMs(report.results.average_latency)}</div>
              <div className="kpi-sub">Median {formatMs(report.results.median_latency)}</div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>P95 / P99 Latency</span>
              </div>
              <div className="kpi-value">{formatMs(report.results.p95_latency)}</div>
              <div className="kpi-sub">P99 {formatMs(report.results.p99_latency)}</div>
            </div>

            <div className="card kpi-card">
              <div className="kpi-head">
                <span>Error Rate</span>
              </div>
              <div className="kpi-value">{formatPercent(report.results.error_rate)}</div>
              <div className="kpi-sub">
                {report.execution_succeeded
                  ? `Execution ${report.job_status}`
                  : `Execution status: ${report.job_status}`}
              </div>
            </div>
          </section>

          <section className="card" aria-label="Performance threshold evaluation">
            <div className="section-header">
              <h2>Threshold Evaluation</h2>
              <div className="header-actions">
                <span className="pill">
                  Execution: {report.job_status}
                </span>
                <span className={`badge ${report.thresholds_passed ? "badge-success" : "badge-danger"}`}>
                  {evaluation?.configured
                    ? `${evaluation.passed_count} passed · ${evaluation.failed_count} failed`
                    : report.thresholds_passed
                      ? "No Custom Thresholds Configured"
                      : "k6 Built-in Threshold Failed"}
                </span>
              </div>
            </div>

            {evaluation?.configured && evaluation.conditions.length > 0 ? (
              <div className="threshold-groups">
                <div>
                  <h3 style={{ marginBottom: "0.5rem", fontSize: "0.9rem" }}>
                    Failed Conditions ({failedConditions.length})
                  </h3>
                  {failedConditions.length === 0 ? (
                    <p className="muted-text">No failed threshold conditions.</p>
                  ) : (
                    <div className="threshold-list">
                      {failedConditions.map((cond) => (
                        <div key={cond.metric} className="threshold-item threshold-item-failed">
                          <div>
                            <div className="cell-title">{cond.label}</div>
                            <div className="cell-mono">
                              Actual {formatConditionValue(cond.actual, cond.unit)} (expected {cond.operator}{" "}
                              {formatConditionValue(cond.threshold, cond.unit)})
                            </div>
                          </div>
                          <span className="badge badge-danger">Failed</span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                <div>
                  <h3 style={{ marginBottom: "0.5rem", fontSize: "0.9rem" }}>
                    Passed Conditions ({passedConditions.length})
                  </h3>
                  {passedConditions.length === 0 ? (
                    <p className="muted-text">No passed threshold conditions.</p>
                  ) : (
                    <div className="threshold-list">
                      {passedConditions.map((cond) => (
                        <div key={cond.metric} className="threshold-item threshold-item-passed">
                          <div>
                            <div className="cell-title">{cond.label}</div>
                            <div className="cell-mono">
                              Actual {formatConditionValue(cond.actual, cond.unit)} ({cond.operator}{" "}
                              {formatConditionValue(cond.threshold, cond.unit)})
                            </div>
                          </div>
                          <span className="badge badge-success">Passed</span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              </div>
            ) : (
              <p className="muted-text">
                No custom SLA thresholds were configured on this run. Add p95/p99 latency, error rate,
                or throughput targets in Test Configuration to evaluate pass/fail criteria automatically.
              </p>
            )}
          </section>

          <ResultsCharts results={report.results} />

          <section className="card">
            <h2>Execution Window & Percentiles</h2>
            <div className="preview-grid">
              <div>
                <span className="muted-text">Test Started</span>
                <div>{formatDateTime(report.results.test_started_at)}</div>
              </div>
              <div>
                <span className="muted-text">Test Ended</span>
                <div>{formatDateTime(report.results.test_ended_at)}</div>
              </div>
              <div>
                <span className="muted-text">Min / Max Latency</span>
                <div className="cell-mono">
                  {formatMs(report.results.min_latency)} / {formatMs(report.results.max_latency)}
                </div>
              </div>
              <div>
                <span className="muted-text">P90 / P95 / P99</span>
                <div className="cell-mono">
                  {formatMs(report.results.p90_latency)} / {formatMs(report.results.p95_latency)} /{" "}
                  {formatMs(report.results.p99_latency)}
                </div>
              </div>
            </div>
          </section>
        </>
      ) : null}
    </div>
  );
}
