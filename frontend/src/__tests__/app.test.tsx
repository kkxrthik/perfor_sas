import "@testing-library/jest-dom/vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { AppRoutes } from "../App";
import { AuthProvider } from "../context/AuthContext";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderAt(initialRoute: string) {
  return render(
    <AuthProvider>
      <MemoryRouter initialEntries={[initialRoute]}>
        <AppRoutes />
      </MemoryRouter>
    </AuthProvider>,
  );
}

describe("PerTaaS Frontend Dashboard", () => {
  beforeEach(() => {
    localStorage.clear();
    vi.restoreAllMocks();
  });

  it("redirects unauthenticated users to login and validates/submits login", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/auth/login")) {
        return jsonResponse(200, {
          token: "jwt-123",
          expires_at: "2026-12-07T00:00:00Z",
          user: {
            id: "u1",
            name: "Alice Dev",
            email: "alice@example.com",
            created_at: "2026-12-06T00:00:00Z",
            updated_at: "2026-12-06T00:00:00Z",
          },
        });
      }
      if (url.endsWith("/api/dashboard/summary")) {
        return jsonResponse(200, {
          total_tests: 4,
          completed_tests: 3,
          failed_tests: 1,
          running_tests: 0,
          queued_tests: 0,
          cancelled_tests: 0,
          average_latency: 18.45,
          average_error_rate: 0.025,
          recent_tests: [
            {
              id: "job-1",
              user_id: "u1",
              status: "COMPLETED",
              created_at: "2026-12-06T10:00:00Z",
              configuration: {
                name: "GET https://test.k6.io",
                url: "https://test.k6.io",
                method: "GET",
                virtual_users: 10,
                duration_seconds: 30,
                timeout_seconds: 10,
                headers: {},
                auth: { type: "none", has_secret: false },
              },
            },
          ],
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/");

    expect(await screen.findByRole("heading", { name: /Sign in to PerTaaS/i })).toBeInTheDocument();

    const user = userEvent.setup();
    await user.type(screen.getByLabelText(/Email/i), "alice@example.com");
    await user.type(screen.getByLabelText(/Password/i), "StrongPass123!");
    await user.click(screen.getByRole("button", { name: /Sign in/i }));

    expect(await screen.findByRole("heading", { name: /Dashboard Overview/i })).toBeInTheDocument();
    expect(await screen.findByText("18.45 ms")).toBeInTheDocument();
    expect(screen.getByText("2.50%")).toBeInTheDocument();
    expect(screen.getByText("GET https://test.k6.io")).toBeInTheDocument();
  });

  it("validates registration form password mismatch", async () => {
    vi.stubGlobal("fetch", vi.fn());
    renderAt("/register");

    const user = userEvent.setup();
    await user.type(screen.getByLabelText(/Full Name/i), "Bob Tester");
    await user.type(screen.getByLabelText(/^Email/i), "bob@example.com");
    await user.type(screen.getByLabelText(/^Password$/i), "Password123!");
    await user.type(screen.getByLabelText(/Confirm Password/i), "Different123!");
    await user.click(screen.getByRole("button", { name: /Create account/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Passwords do not match.");
  });

  it("supports test configuration preview and job submission", async () => {
    localStorage.setItem("pertaas_auth_token", "jwt-123");
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/auth/me")) {
        return jsonResponse(200, {
          user: { id: "u1", name: "Alice Dev", email: "alice@example.com", created_at: "", updated_at: "" },
        });
      }
      if (url.endsWith("/api/test-configs") && (!init?.method || init.method === "GET")) {
        return jsonResponse(200, { test_configurations: [] });
      }
      if (url.endsWith("/api/test-configs/preview")) {
        return jsonResponse(200, {
          preview: {
            valid: true,
            name: "GET https://test.k6.io",
            url: "https://test.k6.io",
            method: "GET",
            virtual_users: 10,
            duration_seconds: 30,
            timeout_seconds: 10,
            headers: {},
            auth: { type: "none", has_secret: false },
            has_body: false,
            body_size_bytes: 0,
            request_size_bytes: 0,
            platform_limits: {
              max_virtual_users: 100,
              max_test_duration_seconds: 300,
              max_request_timeout_seconds: 60,
              max_request_size_bytes: 1048576,
            },
          },
        });
      }
      if (url.endsWith("/api/tests") && init?.method === "POST") {
        return jsonResponse(201, {
          job: {
            id: "job-999",
            user_id: "u1",
            status: "QUEUED",
            created_at: "2026-12-06T10:00:00Z",
            configuration: {
              name: "GET https://test.k6.io",
              url: "https://test.k6.io",
              method: "GET",
              virtual_users: 10,
              duration_seconds: 30,
              timeout_seconds: 10,
              headers: {},
              auth: { type: "none", has_secret: false },
            },
          },
        });
      }
      if (url.endsWith("/api/tests/job-999")) {
        return jsonResponse(200, {
          job: {
            id: "job-999",
            user_id: "u1",
            status: "QUEUED",
            created_at: "2026-12-06T10:00:00Z",
            configuration: {
              name: "GET https://test.k6.io",
              url: "https://test.k6.io",
              method: "GET",
              virtual_users: 10,
              duration_seconds: 30,
              timeout_seconds: 10,
              headers: {},
              auth: { type: "none", has_secret: false },
            },
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/test-configs/new");
    const user = userEvent.setup();

    const urlInput = await screen.findByLabelText(/Target URL/i);
    await user.type(urlInput, "https://test.k6.io");
    await user.click(screen.getByRole("button", { name: /Preview Configuration/i }));

    expect(await screen.findByText(/Validated Configuration Preview/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Run Performance Test/i }));
    expect(await screen.findByRole("heading", { name: /Test Execution Status/i })).toBeInTheDocument();
  });

  it("renders all 4 performance charts and metrics on the results page", async () => {
    localStorage.setItem("pertaas_auth_token", "jwt-123");
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/auth/me")) {
        return jsonResponse(200, {
          user: { id: "u1", name: "Alice Dev", email: "alice@example.com", created_at: "", updated_at: "" },
        });
      }
      if (url.endsWith("/api/tests/job-77/results")) {
        return jsonResponse(200, {
          job_id: "job-77",
          job_status: "COMPLETED",
          execution_succeeded: true,
          thresholds_passed: true,
          results: {
            id: "res-77",
            job_id: "job-77",
            total_requests: 500,
            successful_requests: 495,
            failed_requests: 5,
            average_latency: 22.5,
            min_latency: 4.1,
            max_latency: 110.2,
            median_latency: 19.0,
            p90_latency: 45.0,
            p95_latency: 60.5,
            p99_latency: 95.3,
            requests_per_second: 125.4,
            error_rate: 0.01,
            total_iterations: 500,
            actual_virtual_users: 10,
            thresholds_passed: true,
            test_started_at: "2026-12-06T10:00:00Z",
            test_ended_at: "2026-12-06T10:00:04Z",
            created_at: "2026-12-06T10:00:04Z",
          },
        });
      }
      if (url.endsWith("/api/tests/job-77")) {
        return jsonResponse(200, {
          job: {
            id: "job-77",
            user_id: "u1",
            status: "COMPLETED",
            created_at: "2026-12-06T10:00:00Z",
            configuration: {
              name: "Orders API Load",
              url: "https://test.k6.io",
              method: "GET",
              virtual_users: 10,
              duration_seconds: 4,
              timeout_seconds: 5,
              headers: {},
              auth: { type: "none", has_secret: false },
            },
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/tests/job-77/results");

    expect(await screen.findByTestId("chart-response-time")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /Performance Result Report/i })).toBeInTheDocument();
    expect(screen.getByTestId("chart-percentile-latency")).toBeInTheDocument();
    expect(screen.getByTestId("chart-throughput")).toBeInTheDocument();
    expect(screen.getByTestId("chart-error-rate")).toBeInTheDocument();
    expect(screen.getByText("Thresholds Passed")).toBeInTheDocument();
    expect(screen.getByText("95.30 ms")).toBeInTheDocument();
  });

  it("allows creating an application and displays API errors cleanly", async () => {
    localStorage.setItem("pertaas_auth_token", "jwt-123");
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/auth/me")) {
        return jsonResponse(200, {
          user: { id: "u1", name: "Alice Dev", email: "alice@example.com", created_at: "", updated_at: "" },
        });
      }
      if (url.endsWith("/api/applications") && (!init?.method || init.method === "GET")) {
        return jsonResponse(200, { applications: [] });
      }
      if (url.endsWith("/api/applications") && init?.method === "POST") {
        return jsonResponse(201, {
          application: {
            id: "app-1",
            user_id: "u1",
            application_name: "Billing API",
            description: "Handles invoices",
            created_at: "2026-12-06T10:00:00Z",
            updated_at: "2026-12-06T10:00:00Z",
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/applications");

    expect(await screen.findByText(/No applications registered/i)).toBeInTheDocument();

    const user = userEvent.setup();
    await user.type(screen.getByLabelText(/Application Name/i), "Billing API");
    await user.type(screen.getByLabelText(/Description/i), "Handles invoices");
    await user.click(screen.getByRole("button", { name: /Create Application/i }));

    expect(await screen.findByText("Billing API")).toBeInTheDocument();
  });

  it("validates threshold inputs and submits thresholds on test configuration", async () => {
    localStorage.setItem("pertaas_auth_token", "jwt-123");
    const capturedPreviews: Array<Record<string, unknown>> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/auth/me")) {
        return jsonResponse(200, {
          user: { id: "u1", name: "Alice Dev", email: "alice@example.com", created_at: "", updated_at: "" },
        });
      }
      if (url.endsWith("/api/test-configs") && (!init?.method || init.method === "GET")) {
        return jsonResponse(200, { test_configurations: [] });
      }
      if (url.endsWith("/api/test-configs/preview")) {
        const parsed = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
        capturedPreviews.push(parsed);
        return jsonResponse(200, {
          preview: {
            valid: true,
            name: "Threshold Test",
            url: "https://test.k6.io",
            method: "GET",
            virtual_users: 10,
            duration_seconds: 30,
            timeout_seconds: 10,
            headers: {},
            auth: { type: "none", has_secret: false },
            has_body: false,
            body_size_bytes: 0,
            request_size_bytes: 0,
            thresholds: parsed.thresholds,
            platform_limits: {
              max_virtual_users: 100,
              max_test_duration_seconds: 300,
              max_request_timeout_seconds: 60,
              max_request_size_bytes: 1048576,
            },
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/test-configs/new");
    const user = userEvent.setup();

    await user.type(await screen.findByLabelText(/Target URL/i), "https://test.k6.io");
    await user.type(screen.getByLabelText(/Max P95 Latency \(ms\)/i), "500");
    await user.type(screen.getByLabelText(/Max P99 Latency \(ms\)/i), "300");
    await user.click(screen.getByRole("button", { name: /Preview Configuration/i }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      /Max P99 latency threshold must be greater than or equal to Max P95 latency/i,
    );

    await user.clear(screen.getByLabelText(/Max P99 Latency \(ms\)/i));
    await user.type(screen.getByLabelText(/Max P99 Latency \(ms\)/i), "1000");
    await user.type(screen.getByLabelText(/Max Error Rate \(%\)/i), "1");
    await user.type(screen.getByLabelText(/Min Throughput \(req\/s\)/i), "50");
    await user.click(screen.getByRole("button", { name: /Preview Configuration/i }));

    expect(await screen.findByText(/Validated Configuration Preview/i)).toBeInTheDocument();
    expect(capturedPreviews[capturedPreviews.length - 1]?.thresholds).toEqual({
      p95_latency_ms: 500,
      p99_latency_ms: 1000,
      max_error_rate: 1,
      min_requests_per_second: 50,
    });
  });

  it("displays passed and failed threshold conditions separately from execution status", async () => {
    localStorage.setItem("pertaas_auth_token", "jwt-123");
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/auth/me")) {
        return jsonResponse(200, {
          user: { id: "u1", name: "Alice Dev", email: "alice@example.com", created_at: "", updated_at: "" },
        });
      }
      if (url.endsWith("/api/tests/job-88/results")) {
        return jsonResponse(200, {
          job_id: "job-88",
          job_status: "COMPLETED",
          execution_succeeded: true,
          thresholds_passed: false,
          threshold_evaluation: {
            configured: true,
            passed: false,
            passed_count: 1,
            failed_count: 1,
            conditions: [
              {
                metric: "p95_latency_ms",
                label: "Max P95 Latency",
                operator: "<=",
                threshold: 500,
                actual: 320,
                unit: "ms",
                passed: true,
                delta: -180,
                message: "320.00 ms <= 500.00 ms",
              },
              {
                metric: "max_error_rate",
                label: "Max Error Rate",
                operator: "<=",
                threshold: 1,
                actual: 2.5,
                unit: "%",
                passed: false,
                delta: 1.5,
                message: "2.50% <= 1.00%",
              },
            ],
          },
          results: {
            id: "res-88",
            job_id: "job-88",
            total_requests: 200,
            successful_requests: 195,
            failed_requests: 5,
            average_latency: 150,
            min_latency: 25,
            max_latency: 700,
            median_latency: 140,
            p90_latency: 260,
            p95_latency: 320,
            p99_latency: 600,
            requests_per_second: 65,
            error_rate: 0.025,
            total_iterations: 200,
            actual_virtual_users: 10,
            thresholds_passed: false,
            test_started_at: "2026-12-10T10:00:00Z",
            test_ended_at: "2026-12-10T10:00:04Z",
            created_at: "2026-12-10T10:00:04Z",
          },
        });
      }
      if (url.endsWith("/api/tests/job-88")) {
        return jsonResponse(200, {
          job: {
            id: "job-88",
            user_id: "u1",
            status: "COMPLETED",
            created_at: "2026-12-10T10:00:00Z",
            configuration: {
              name: "Checkout Threshold Check",
              url: "https://api.example.com/checkout",
              method: "POST",
              virtual_users: 10,
              duration_seconds: 4,
              timeout_seconds: 5,
              headers: {},
              auth: { type: "none", has_secret: false },
            },
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/tests/job-88/results");

    expect(await screen.findByText("Thresholds Failed")).toBeInTheDocument();
    expect(screen.getByText("COMPLETED")).toBeInTheDocument();
    expect(screen.getByText(/Failed Conditions \(1\)/i)).toBeInTheDocument();
    expect(screen.getByText(/Passed Conditions \(1\)/i)).toBeInTheDocument();
    expect(screen.getByText("Max Error Rate")).toBeInTheDocument();
    expect(screen.getByText("Max P95 Latency")).toBeInTheDocument();
  });

  it("renders historical run comparison and possible regressions without claiming causation", async () => {
    localStorage.setItem("pertaas_auth_token", "jwt-123");
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/auth/me")) {
        return jsonResponse(200, {
          user: { id: "u1", name: "Alice Dev", email: "alice@example.com", created_at: "", updated_at: "" },
        });
      }
      if (url.endsWith("/api/tests")) {
        return jsonResponse(200, {
          jobs: [
            {
              id: "job-2",
              user_id: "u1",
              status: "COMPLETED",
              created_at: "2026-12-11T10:00:00Z",
              configuration: {
                name: "Candidate Run",
                url: "https://api.example.com/v1/items",
                method: "GET",
                virtual_users: 10,
                duration_seconds: 10,
                timeout_seconds: 5,
                headers: {},
                auth: { type: "none", has_secret: false },
              },
            },
            {
              id: "job-1",
              user_id: "u1",
              status: "COMPLETED",
              created_at: "2026-12-10T10:00:00Z",
              configuration: {
                name: "Baseline Run",
                url: "https://api.example.com/v1/items",
                method: "GET",
                virtual_users: 10,
                duration_seconds: 10,
                timeout_seconds: 5,
                headers: {},
                auth: { type: "none", has_secret: false },
              },
            },
          ],
        });
      }
      if (url.includes("/api/tests/compare?")) {
        return jsonResponse(200, {
          baseline: {
            job_id: "job-1",
            name: "Baseline Run",
            url: "https://api.example.com/v1/items",
            method: "GET",
            virtual_users: 10,
            duration_seconds: 10,
            job_status: "COMPLETED",
            execution_succeeded: true,
            thresholds_passed: true,
            created_at: "2026-12-10T10:00:00Z",
            results: {
              id: "r1",
              job_id: "job-1",
              total_requests: 1000,
              successful_requests: 995,
              failed_requests: 5,
              average_latency: 100,
              min_latency: 20,
              max_latency: 300,
              median_latency: 95,
              p90_latency: 180,
              p95_latency: 220,
              p99_latency: 280,
              requests_per_second: 100,
              error_rate: 0.005,
              total_iterations: 1000,
              actual_virtual_users: 10,
              thresholds_passed: true,
              test_started_at: "2026-12-10T10:00:00Z",
              test_ended_at: "2026-12-10T10:00:10Z",
              created_at: "2026-12-10T10:00:10Z",
            },
          },
          candidate: {
            job_id: "job-2",
            name: "Candidate Run",
            url: "https://api.example.com/v1/items",
            method: "GET",
            virtual_users: 10,
            duration_seconds: 10,
            job_status: "COMPLETED",
            execution_succeeded: true,
            thresholds_passed: false,
            created_at: "2026-12-11T10:00:00Z",
            results: {
              id: "r2",
              job_id: "job-2",
              total_requests: 700,
              successful_requests: 679,
              failed_requests: 21,
              average_latency: 210,
              min_latency: 40,
              max_latency: 900,
              median_latency: 195,
              p90_latency: 390,
              p95_latency: 550,
              p99_latency: 820,
              requests_per_second: 70,
              error_rate: 0.03,
              total_iterations: 700,
              actual_virtual_users: 10,
              thresholds_passed: false,
              test_started_at: "2026-12-11T10:00:00Z",
              test_ended_at: "2026-12-11T10:00:10Z",
              created_at: "2026-12-11T10:00:10Z",
            },
          },
          latency: {
            average: { metric: "average_latency", label: "Average Latency", unit: "ms", baseline: 100, candidate: 210, absolute_delta: 110, percent_change: 110, direction: "regressed" },
            median: { metric: "median_latency", label: "Median Latency", unit: "ms", baseline: 95, candidate: 195, absolute_delta: 100, percent_change: 105.26, direction: "regressed" },
            p90: { metric: "p90_latency", label: "P90 Latency", unit: "ms", baseline: 180, candidate: 390, absolute_delta: 210, percent_change: 116.67, direction: "regressed" },
            p95: { metric: "p95_latency", label: "P95 Latency", unit: "ms", baseline: 220, candidate: 550, absolute_delta: 330, percent_change: 150, direction: "regressed" },
            p99: { metric: "p99_latency", label: "P99 Latency", unit: "ms", baseline: 280, candidate: 820, absolute_delta: 540, percent_change: 192.86, direction: "regressed" },
            max: { metric: "max_latency", label: "Max Latency", unit: "ms", baseline: 300, candidate: 900, absolute_delta: 600, percent_change: 200, direction: "regressed" },
          },
          throughput: {
            requests_per_second: { metric: "requests_per_second", label: "Throughput", unit: "req/s", baseline: 100, candidate: 70, absolute_delta: -30, percent_change: -30, direction: "regressed" },
            total_requests_delta: -300,
          },
          error_rate: {
            error_rate_percent: { metric: "error_rate", label: "Error Rate", unit: "%", baseline: 0.5, candidate: 3, absolute_delta: 2.5, percent_change: 500, direction: "regressed" },
            failed_requests_delta: 16,
          },
          assessment: {
            overall_status: "possible_regression",
            possible_regressions: 5,
            improvements: 0,
            load_profile_matched: true,
            configuration_warnings: [],
            caveat: "Observed differences reflect metrics recorded in these two runs only; simple run comparison does not establish causation or identify the underlying root cause.",
            findings: [
              {
                category: "latency",
                metric: "p95_latency",
                classification: "regressed",
                severity: "high",
                summary: "Possible P95 Latency regression observed (+330.00 ms vs baseline).",
              },
            ],
          },
        });
      }
      return jsonResponse(404, { error: "not found" });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderAt("/tests/compare?baseline=job-1&candidate=job-2");

    expect(await screen.findByText("Possible Regression Observed")).toBeInTheDocument();
    expect(screen.getByText(/does not establish causation/i)).toBeInTheDocument();
    expect(screen.getByText(/Possible P95 Latency regression observed/i)).toBeInTheDocument();
    expect(screen.getByText("+150.00%")).toBeInTheDocument();
    expect(screen.getByText("-30.00%")).toBeInTheDocument();
    expect(screen.getByText("+2.50 pp")).toBeInTheDocument();
  });
});
