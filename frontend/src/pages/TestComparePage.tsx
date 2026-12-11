import { ArrowLeftRight, CheckCircle2, Info, ShieldAlert, TrendingDown, TrendingUp } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import { JobStatusBadge } from "../components/StatusBadge";
import type { MetricDelta, TestComparisonResponse, TestJob } from "../types/api";
import { formatDateTime, formatMs, formatNumber } from "../utils/format";

function formatMetricValue(value: number, unit: string): string {
  if (unit === "ms") return formatMs(value);
  if (unit === "%") return `${value.toFixed(2)}%`;
  if (unit === "req/s") return `${formatNumber(value, 2)} req/s`;
  return `${value} ${unit}`;
}

function formatDeltaValue(delta: MetricDelta): string {
  const sign = delta.absolute_delta > 0 ? "+" : "";
  if (delta.unit === "%") {
    return `${sign}${delta.absolute_delta.toFixed(2)} pp`;
  }
  return `${sign}${delta.absolute_delta.toFixed(2)} ${delta.unit}`;
}

function formatPctChange(pct?: number): string {
  if (pct === undefined) return "—";
  const sign = pct > 0 ? "+" : "";
  return `${sign}${pct.toFixed(2)}%`;
}

function assessmentBadge(status: TestComparisonResponse["assessment"]["overall_status"]) {
  switch (status) {
    case "possible_regression":
      return { label: "Possible Regression Observed", cls: "badge-danger" };
    case "mixed":
      return { label: "Mixed Performance Shifts", cls: "badge-warning" };
    case "improved":
      return { label: "Improved vs Baseline", cls: "badge-success" };
    default:
      return { label: "No Significant Change", cls: "badge-neutral" };
  }
}

export function TestComparePage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const initialBaseline = searchParams.get("baseline") ?? "";
  const initialCandidate = searchParams.get("candidate") ?? "";

  const [jobs, setJobs] = useState<TestJob[]>([]);
  const [baselineId, setBaselineId] = useState(initialBaseline);
  const [candidateId, setCandidateId] = useState(initialCandidate);

  const [loadingJobs, setLoadingJobs] = useState(true);
  const [comparing, setComparing] = useState(false);
  const [comparison, setComparison] = useState<TestComparisonResponse | null>(null);
  const [error, setError] = useState("");

  const completedJobs = useMemo(
    () => jobs.filter((job) => job.status === "COMPLETED"),
    [jobs],
  );

  const loadJobs = useCallback(async () => {
    setLoadingJobs(true);
    try {
      const res = await api.listTests();
      const loaded = res.jobs ?? [];
      setJobs(loaded);
      const completed = loaded.filter((j) => j.status === "COMPLETED");
      if (!initialBaseline && !initialCandidate && completed.length >= 2) {
        setBaselineId((prev) => prev || completed[1].id);
        setCandidateId((prev) => prev || completed[0].id);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load test runs.");
    } finally {
      setLoadingJobs(false);
    }
  }, [initialBaseline, initialCandidate]);

  useEffect(() => {
    void loadJobs();
  }, [loadJobs]);

  const runComparison = useCallback(
    async (base: string, cand: string) => {
      if (!base || !cand) {
        setError("Please select both a baseline run and a candidate run.");
        return;
      }
      if (base === cand) {
        setError("Baseline and candidate must be two different test runs.");
        return;
      }
      setError("");
      setComparing(true);
      try {
        const res = await api.compareTests(base, cand);
        setComparison(res);
      } catch (err) {
        setComparison(null);
        setError(err instanceof ApiError ? err.message : "Failed to compare test runs.");
      } finally {
        setComparing(false);
      }
    },
    [],
  );

  useEffect(() => {
    if (initialBaseline && initialCandidate && initialBaseline !== initialCandidate) {
      void runComparison(initialBaseline, initialCandidate);
    }
  }, [initialBaseline, initialCandidate, runComparison]);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setSearchParams(
      {
        ...(baselineId ? { baseline: baselineId } : {}),
        ...(candidateId ? { candidate: candidateId } : {}),
      },
      { replace: true },
    );
    void runComparison(baselineId, candidateId);
  };

  const latencyRows: MetricDelta[] = comparison
    ? [
        comparison.latency.average,
        comparison.latency.median,
        comparison.latency.p90,
        comparison.latency.p95,
        comparison.latency.p99,
        comparison.latency.max,
      ]
    : [];

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <h1>Historical Run Comparison</h1>
          <p className="muted-text">
            Compare latency, throughput, error rate, and threshold results across two completed runs
          </p>
        </div>
        <Link to="/tests" className="btn btn-secondary">
          Back to Test History
        </Link>
      </div>

      <section className="card">
        <form onSubmit={handleSubmit} className="form-grid">
          <div className="field">
            <label htmlFor="cmp-baseline">Baseline Run</label>
            <select
              id="cmp-baseline"
              value={baselineId}
              onChange={(e) => setBaselineId(e.target.value)}
              disabled={loadingJobs}
            >
              <option value="">Select baseline run...</option>
              {completedJobs.map((job) => (
                <option key={job.id} value={job.id}>
                  {job.configuration.name} ({formatDateTime(job.created_at)})
                </option>
              ))}
            </select>
          </div>

          <div className="field">
            <label htmlFor="cmp-candidate">Candidate Run</label>
            <select
              id="cmp-candidate"
              value={candidateId}
              onChange={(e) => setCandidateId(e.target.value)}
              disabled={loadingJobs}
            >
              <option value="">Select candidate run...</option>
              {completedJobs.map((job) => (
                <option key={job.id} value={job.id}>
                  {job.configuration.name} ({formatDateTime(job.created_at)})
                </option>
              ))}
            </select>
          </div>

          <div className="form-actions-inline">
            <button type="submit" className="btn btn-primary" disabled={comparing || loadingJobs}>
              <ArrowLeftRight size={15} aria-hidden="true" />
              <span>{comparing ? "Comparing..." : "Compare Runs"}</span>
            </button>
          </div>
        </form>
      </section>

      <ErrorBanner message={error} />

      {loadingJobs || comparing ? (
        <LoadingState message={comparing ? "Comparing performance metrics..." : "Loading test runs..."} />
      ) : completedJobs.length < 2 && !comparison ? (
        <EmptyState
          title="At least two completed runs are required"
          description="Execute two performance tests to compare latency, throughput, error rate, and possible regressions."
          action={
            <Link to="/test-configs/new" className="btn btn-primary">
              Configure a Test
            </Link>
          }
        />
      ) : comparison ? (
        <>
          <section className="card" aria-label="Regression assessment">
            <div className="section-header">
              <h2>Regression Assessment</h2>
              <span className={`badge ${assessmentBadge(comparison.assessment.overall_status).cls}`}>
                {assessmentBadge(comparison.assessment.overall_status).label}
              </span>
            </div>

            <div className="info-banner" style={{ marginBottom: "0.9rem" }}>
              <Info size={14} aria-hidden="true" style={{ verticalAlign: "text-bottom", marginRight: 6 }} />
              {comparison.assessment.caveat}
            </div>

            {comparison.assessment.configuration_warnings?.length > 0 ? (
              <div className="warning-banner" style={{ marginBottom: "0.9rem" }}>
                <strong>Configuration Difference Notice:</strong>{" "}
                {comparison.assessment.configuration_warnings.join(" ")}
              </div>
            ) : null}

            {comparison.assessment.findings.length === 0 ? (
              <p className="muted-text">
                Metrics stayed within expected baseline variance across latency, throughput, and error rate.
              </p>
            ) : (
              <div className="threshold-list">
                {comparison.assessment.findings.map((finding, idx) => (
                  <div
                    key={`${finding.metric}-${idx}`}
                    className={`threshold-item ${
                      finding.classification === "regressed"
                        ? "threshold-item-failed"
                        : "threshold-item-passed"
                    }`}
                  >
                    <div>
                      <div className="cell-title">
                        {finding.classification === "regressed" ? (
                          <TrendingUp size={14} style={{ marginRight: 6, verticalAlign: "text-bottom" }} />
                        ) : (
                          <TrendingDown size={14} style={{ marginRight: 6, verticalAlign: "text-bottom" }} />
                        )}
                        {finding.summary}
                      </div>
                      {finding.percent_change !== undefined ? (
                        <div className="cell-mono">
                          Delta: {formatPctChange(finding.percent_change)}
                        </div>
                      ) : null}
                    </div>
                    <span
                      className={`badge ${
                        finding.classification === "regressed" ? "badge-danger" : "badge-success"
                      }`}
                    >
                      {finding.classification === "regressed" ? `Possible Regression (${finding.severity})` : "Improved"}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="cards-grid">
            {[
              { role: "Baseline Run", run: comparison.baseline },
              { role: "Candidate Run", run: comparison.candidate },
            ].map(({ role, run }) => (
              <div key={role} className="card">
                <div className="section-header">
                  <h2>{role}</h2>
                  <div className="header-actions">
                    <JobStatusBadge status={run.job_status} />
                    <span className={`badge ${run.thresholds_passed ? "badge-success" : "badge-warning"}`}>
                      {run.thresholds_passed ? (
                        <>
                          <CheckCircle2 size={13} aria-hidden="true" />
                          <span>Thresholds Passed</span>
                        </>
                      ) : (
                        <>
                          <ShieldAlert size={13} aria-hidden="true" />
                          <span>Thresholds Failed</span>
                        </>
                      )}
                    </span>
                  </div>
                </div>
                <div className="cell-title">{run.name}</div>
                <div className="cell-mono" style={{ marginBottom: "0.5rem" }}>
                  {run.method} {run.url}
                </div>
                <div className="muted-text">
                  {run.virtual_users} VUs · {run.duration_seconds}s · {formatDateTime(run.created_at)}
                </div>
              </div>
            ))}
          </section>

          <section className="card">
            <h2>Latency Changes</h2>
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Metric</th>
                    <th>Baseline</th>
                    <th>Candidate</th>
                    <th>Change</th>
                    <th>% Change</th>
                    <th>Observed Shift</th>
                  </tr>
                </thead>
                <tbody>
                  {latencyRows.map((row) => (
                    <tr key={row.metric}>
                      <td className="cell-title">{row.label}</td>
                      <td className="cell-mono">{formatMetricValue(row.baseline, row.unit)}</td>
                      <td className="cell-mono">{formatMetricValue(row.candidate, row.unit)}</td>
                      <td className={`cell-mono delta-${row.direction}`}>{formatDeltaValue(row)}</td>
                      <td className={`cell-mono delta-${row.direction}`}>{formatPctChange(row.percent_change)}</td>
                      <td>
                        <span
                          className={`badge ${
                            row.direction === "regressed"
                              ? "badge-danger"
                              : row.direction === "improved"
                                ? "badge-success"
                                : "badge-neutral"
                          }`}
                        >
                          {row.direction}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section className="card">
            <h2>Throughput &amp; Error-Rate Changes</h2>
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>Metric</th>
                    <th>Baseline</th>
                    <th>Candidate</th>
                    <th>Change</th>
                    <th>% Change</th>
                    <th>Observed Shift</th>
                  </tr>
                </thead>
                <tbody>
                  {[comparison.throughput.requests_per_second, comparison.error_rate.error_rate_percent].map((row) => (
                    <tr key={row.metric}>
                      <td className="cell-title">{row.label}</td>
                      <td className="cell-mono">{formatMetricValue(row.baseline, row.unit)}</td>
                      <td className="cell-mono">{formatMetricValue(row.candidate, row.unit)}</td>
                      <td className={`cell-mono delta-${row.direction}`}>{formatDeltaValue(row)}</td>
                      <td className={`cell-mono delta-${row.direction}`}>{formatPctChange(row.percent_change)}</td>
                      <td>
                        <span
                          className={`badge ${
                            row.direction === "regressed"
                              ? "badge-danger"
                              : row.direction === "improved"
                                ? "badge-success"
                                : "badge-neutral"
                          }`}
                        >
                          {row.direction}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        </>
      ) : null}
    </div>
  );
}
