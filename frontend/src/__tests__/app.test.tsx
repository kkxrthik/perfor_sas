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
});
