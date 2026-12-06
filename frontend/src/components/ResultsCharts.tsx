import type { TestResult } from "../types/api";
import { formatMs, formatNumber, formatPercent } from "../utils/format";

interface BarPoint {
  label: string;
  value: number;
  formatted: string;
  color: string;
}

function HorizontalBarChart({
  title,
  subtitle,
  points,
  testId,
}: {
  title: string;
  subtitle: string;
  points: BarPoint[];
  testId: string;
}) {
  const maxValue = Math.max(...points.map((p) => p.value), 0.0001);

  return (
    <section className="card chart-card" data-testid={testId}>
      <div className="chart-header">
        <h3>{title}</h3>
        <span className="muted-text">{subtitle}</span>
      </div>
      <svg
        viewBox={`0 0 460 ${points.length * 42 + 12}`}
        className="chart-svg"
        role="img"
        aria-label={title}
      >
        {points.map((pt, idx) => {
          const y = idx * 42 + 10;
          const barWidth = Math.max((pt.value / maxValue) * 250, pt.value > 0 ? 4 : 0);
          return (
            <g key={pt.label} transform={`translate(0, ${y})`}>
              <text x="0" y="18" className="chart-label">
                {pt.label}
              </text>
              <rect x="86" y="4" width="250" height="20" rx="5" className="chart-track" />
              <rect
                x="86"
                y="4"
                width={barWidth}
                height="20"
                rx="5"
                fill={pt.color}
              />
              <text x="346" y="18" className="chart-value">
                {pt.formatted}
              </text>
            </g>
          );
        })}
      </svg>
    </section>
  );
}

export function ResultsCharts({ results }: { results: TestResult }) {
  const responseTimePoints: BarPoint[] = [
    { label: "Min", value: results.min_latency, formatted: formatMs(results.min_latency), color: "#38bdf8" },
    { label: "Median", value: results.median_latency, formatted: formatMs(results.median_latency), color: "#0ea5e9" },
    { label: "Average", value: results.average_latency, formatted: formatMs(results.average_latency), color: "#6366f1" },
    { label: "Max", value: results.max_latency, formatted: formatMs(results.max_latency), color: "#a855f7" },
  ];

  const percentilePoints: BarPoint[] = [
    { label: "P90", value: results.p90_latency, formatted: formatMs(results.p90_latency), color: "#22d3ee" },
    { label: "P95", value: results.p95_latency, formatted: formatMs(results.p95_latency), color: "#f59e0b" },
    { label: "P99", value: results.p99_latency, formatted: formatMs(results.p99_latency), color: "#f97316" },
  ];

  const throughputPoints: BarPoint[] = [
    {
      label: "Req/sec",
      value: results.requests_per_second,
      formatted: `${formatNumber(results.requests_per_second, 2)} /s`,
      color: "#10b981",
    },
    {
      label: "Total Req",
      value: results.total_requests,
      formatted: formatNumber(results.total_requests),
      color: "#38bdf8",
    },
    {
      label: "Iterations",
      value: results.total_iterations,
      formatted: formatNumber(results.total_iterations),
      color: "#818cf8",
    },
  ];

  const total = Math.max(results.total_requests, 1);
  const successPct = Math.min(100, Math.max(0, (results.successful_requests / total) * 100));
  const failPct = Math.min(100, Math.max(0, results.error_rate * 100));
  const circumference = 2 * Math.PI * 44;
  const failArc = (failPct / 100) * circumference;

  return (
    <div className="charts-grid">
      <HorizontalBarChart
        title="Response Time"
        subtitle="Min / Median / Average / Max (ms)"
        points={responseTimePoints}
        testId="chart-response-time"
      />
      <HorizontalBarChart
        title="Percentile Latency"
        subtitle="P90 / P95 / P99 tail latency"
        points={percentilePoints}
        testId="chart-percentile-latency"
      />
      <HorizontalBarChart
        title="Throughput"
        subtitle="Requests per second & volume"
        points={throughputPoints}
        testId="chart-throughput"
      />

      <section className="card chart-card" data-testid="chart-error-rate">
        <div className="chart-header">
          <h3>Error Rate</h3>
          <span className="muted-text">Successful vs Failed requests</span>
        </div>
        <div className="donut-layout">
          <svg viewBox="0 0 120 120" className="donut-svg" role="img" aria-label="Error Rate">
            <circle cx="60" cy="60" r="44" fill="none" stroke="#10b981" strokeWidth="14" />
            {failArc > 0 ? (
              <circle
                cx="60"
                cy="60"
                r="44"
                fill="none"
                stroke="#ef4444"
                strokeWidth="14"
                strokeDasharray={`${failArc} ${circumference}`}
                transform="rotate(-90 60 60)"
              />
            ) : null}
            <text x="60" y="57" textAnchor="middle" className="donut-center-value">
              {formatPercent(results.error_rate)}
            </text>
            <text x="60" y="73" textAnchor="middle" className="donut-center-label">
              error rate
            </text>
          </svg>
          <div className="donut-legend">
            <div className="legend-row">
              <span className="legend-dot dot-success" />
              <span>Successful</span>
              <strong>
                {formatNumber(results.successful_requests)} ({successPct.toFixed(1)}%)
              </strong>
            </div>
            <div className="legend-row">
              <span className="legend-dot dot-danger" />
              <span>Failed</span>
              <strong>{formatNumber(results.failed_requests)}</strong>
            </div>
            <div className="legend-row">
              <span className="legend-dot dot-neutral" />
              <span>Virtual Users</span>
              <strong>{formatNumber(results.actual_virtual_users)}</strong>
            </div>
          </div>
        </div>
      </section>
    </div>
  );
}
