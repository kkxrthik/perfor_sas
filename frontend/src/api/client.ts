import type {
  Application,
  ApplicationDetail,
  AuthResult,
  AuthType,
  DashboardSummary,
  DistributedWorkerJob,
  Endpoint,
  HttpMethod,
  SubmitTestRequest,
  TestComparisonResponse,
  TestConfigInput,
  TestConfiguration,
  TestConfigurationPreview,
  TestJob,
  TestResultResponse,
  User,
} from "../types/api";

export type TestSchedule = { id:string; test_config_id:string; test_config_name?:string; schedule_type:"ONCE"|"DAILY"|"WEEKLY"|"MONTHLY"; start_at:string; local_time:string; time_zone:string; weekdays?:number[]; end_date?:string; next_execution_at?:string; last_execution_at?:string; status:"ENABLED"|"PAUSED"|"COMPLETED"|"DELETED" };
export type ScheduleInput = Pick<TestSchedule,"test_config_id"|"schedule_type"|"time_zone"> & {start_at:string;weekdays?:number[];end_date?:string};
export type ScheduleExecution = {id:string;schedule_id:string;job_id?:string;scheduled_for:string;actual_execution_at:string;status:string;failure_reason?:string};
export type TestTemplate = {id:string;owner_id?:string;source_config_id?:string;name:string;description:string;category:string;configuration:TestConfigInput;visibility:"PLATFORM"|"PRIVATE";version:number;created_at:string;updated_at:string};
export type TestTemplateInput = {name:string;description:string;category:string;test_config_id:string};

const TOKEN_STORAGE_KEY = "pertaas_auth_token";
const DEFAULT_API_BASE_URL = "http://localhost:8080";

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export function getApiBaseUrl(): string {
  const configured = import.meta.env.VITE_API_BASE_URL?.trim();
  return (configured || DEFAULT_API_BASE_URL).replace(/\/+$/, "");
}

export function getStoredToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_STORAGE_KEY);
  } catch {
    return null;
  }
}

export function setStoredToken(token: string | null): void {
  try {
    if (token) {
      localStorage.setItem(TOKEN_STORAGE_KEY, token);
    } else {
      localStorage.removeItem(TOKEN_STORAGE_KEY);
    }
  } catch {
    // Ignore storage unavailability
  }
}

type UnauthorizedHandler = () => void;
let onUnauthorized: UnauthorizedHandler | null = null;

export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  onUnauthorized = handler;
}

async function request<T>(path: string, init: RequestInit = {}, auth = true): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  if (auth) {
    const token = getStoredToken();
    if (token) {
      headers.set("Authorization", `Bearer ${token}`);
    }
  }

  let response: Response;
  try {
    response = await fetch(`${getApiBaseUrl()}${path}`, {
      ...init,
      headers,
    });
  } catch {
    throw new ApiError(0, "Unable to reach the PerTaaS API server. Please check your connection.");
  }

  const text = await response.text();
  let parsed: Record<string, unknown> | null = null;
  if (text) {
    try {
      parsed = JSON.parse(text) as Record<string, unknown>;
    } catch {
      parsed = null;
    }
  }

  if (!response.ok) {
    const message =
      (parsed && typeof parsed.error === "string" && parsed.error) ||
      `Request failed with status ${response.status}`;
    if (response.status === 401 && auth && onUnauthorized) {
      onUnauthorized();
    }
    throw new ApiError(response.status, message);
  }

  return (parsed ?? {}) as T;
}

export const api = {
  // Authentication
  register(payload: { name: string; email: string; password: string }): Promise<AuthResult> {
    return request<AuthResult>("/api/auth/register", {
      method: "POST",
      body: JSON.stringify(payload),
    }, false);
  },

  login(payload: { email: string; password: string }): Promise<AuthResult> {
    return request<AuthResult>("/api/auth/login", {
      method: "POST",
      body: JSON.stringify(payload),
    }, false);
  },

  logout(): Promise<{ message: string }> {
    return request<{ message: string }>("/api/auth/logout", {
      method: "POST",
    });
  },

  me(): Promise<{ user: User }> {
    return request<{ user: User }>("/api/auth/me");
  },

  // Dashboard
  getDashboardSummary(): Promise<DashboardSummary> {
    return request<DashboardSummary>("/api/dashboard/summary");
  },

  // Applications & Endpoints
  listApplications(): Promise<{ applications: Application[] }> {
    return request<{ applications: Application[] }>("/api/applications");
  },

  createApplication(payload: { application_name: string; description: string }): Promise<{ application: Application }> {
    return request<{ application: Application }>("/api/applications", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  getApplicationDetails(id: string): Promise<ApplicationDetail> {
    return request<ApplicationDetail>(`/api/applications/${encodeURIComponent(id)}`);
  },

  updateApplication(
    id: string,
    payload: { application_name: string; description: string },
  ): Promise<{ application: Application }> {
    return request<{ application: Application }>(`/api/applications/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    });
  },

  deleteApplication(id: string): Promise<{ message: string }> {
    return request<{ message: string }>(`/api/applications/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  },

  listEndpoints(applicationId: string): Promise<{ endpoints: Endpoint[] }> {
    return request<{ endpoints: Endpoint[] }>(
      `/api/applications/${encodeURIComponent(applicationId)}/endpoints`,
    );
  },

  registerEndpoint(
    applicationId: string,
    payload: { endpoint_url: string; http_method: HttpMethod; auth_type: AuthType },
  ): Promise<{ endpoint: Endpoint }> {
    return request<{ endpoint: Endpoint }>(
      `/api/applications/${encodeURIComponent(applicationId)}/endpoints`,
      {
        method: "POST",
        body: JSON.stringify(payload),
      },
    );
  },

  updateEndpoint(
    endpointId: string,
    payload: { endpoint_url: string; http_method: HttpMethod; auth_type: AuthType },
  ): Promise<{ endpoint: Endpoint }> {
    return request<{ endpoint: Endpoint }>(`/api/endpoints/${encodeURIComponent(endpointId)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    });
  },

  deleteEndpoint(endpointId: string): Promise<{ message: string }> {
    return request<{ message: string }>(`/api/endpoints/${encodeURIComponent(endpointId)}`, {
      method: "DELETE",
    });
  },

  // Test Configurations
  previewTestConfig(payload: TestConfigInput): Promise<{ preview: TestConfigurationPreview }> {
    return request<{ preview: TestConfigurationPreview }>("/api/test-configs/preview", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  listTestConfigs(): Promise<{ test_configurations: TestConfiguration[] }> {
    return request<{ test_configurations: TestConfiguration[] }>("/api/test-configs");
  },

  createTestConfig(payload: TestConfigInput): Promise<{ test_configuration: TestConfiguration }> {
    return request<{ test_configuration: TestConfiguration }>("/api/test-configs", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  deleteTestConfig(id: string): Promise<{ message: string }> {
    return request<{ message: string }>(`/api/test-configs/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  },

  // Test Jobs & Results
  submitTest(payload: SubmitTestRequest): Promise<{ job: TestJob }> {
    return request<{ job: TestJob }>("/api/tests", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },

  listTests(): Promise<{ jobs: TestJob[] }> {
    return request<{ jobs: TestJob[] }>("/api/tests");
  },

  getTest(id: string): Promise<{ job: TestJob }> {
    return request<{ job: TestJob }>(`/api/tests/${encodeURIComponent(id)}`);
  },

  getTestWorkers(id:string):Promise<{workers:DistributedWorkerJob[]}>{return request(`/api/tests/${encodeURIComponent(id)}/workers`);},

  stopTest(id: string): Promise<{ job: TestJob }> {
    return request<{ job: TestJob }>(`/api/tests/${encodeURIComponent(id)}/stop`, {
      method: "POST",
    });
  },

  getTestResults(id: string): Promise<TestResultResponse> {
    return request<TestResultResponse>(`/api/tests/${encodeURIComponent(id)}/results`);
  },

  compareTests(baselineId: string, candidateId: string): Promise<TestComparisonResponse> {
    const params = new URLSearchParams({
      baseline: baselineId,
      candidate: candidateId,
    });
    return request<TestComparisonResponse>(`/api/tests/compare?${params.toString()}`);
  },

  listSchedules(): Promise<{schedules:TestSchedule[]}>{return request("/api/schedules");},
  createSchedule(payload:ScheduleInput):Promise<{schedule:TestSchedule}>{return request("/api/schedules",{method:"POST",body:JSON.stringify(payload)});},
  updateSchedule(id:string,payload:ScheduleInput):Promise<{schedule:TestSchedule}>{return request(`/api/schedules/${encodeURIComponent(id)}`,{method:"PUT",body:JSON.stringify(payload)});},
  deleteSchedule(id:string):Promise<{status:string}>{return request(`/api/schedules/${encodeURIComponent(id)}`,{method:"DELETE"});},
  pauseSchedule(id:string):Promise<{status:string}>{return request(`/api/schedules/${encodeURIComponent(id)}/pause`,{method:"POST"});},
  resumeSchedule(id:string):Promise<{status:string}>{return request(`/api/schedules/${encodeURIComponent(id)}/resume`,{method:"POST"});},
  scheduleHistory(id:string):Promise<{executions:ScheduleExecution[]}>{return request(`/api/schedules/${encodeURIComponent(id)}/history`);},

  listTemplates(filters:{category?:string;type?:"built_in"|"custom"}={}):Promise<{templates:TestTemplate[]}>{const params=new URLSearchParams();if(filters.category)params.set("category",filters.category);if(filters.type)params.set("type",filters.type);const query=params.toString();return request(`/api/templates${query?`?${query}`:""}`);},
  getTemplate(id:string):Promise<{template:TestTemplate}>{return request(`/api/templates/${encodeURIComponent(id)}`);},
  useTemplate(id:string):Promise<{configuration:TestConfigInput}>{return request(`/api/templates/${encodeURIComponent(id)}/use`,{method:"POST"});},
  createTemplate(payload:TestTemplateInput):Promise<{template:TestTemplate}>{return request("/api/templates",{method:"POST",body:JSON.stringify(payload)});},
  updateTemplate(id:string,payload:TestTemplateInput):Promise<{template:TestTemplate}>{return request(`/api/templates/${encodeURIComponent(id)}`,{method:"PUT",body:JSON.stringify(payload)});},
  deleteTemplate(id:string):Promise<{status:string}>{return request(`/api/templates/${encodeURIComponent(id)}`,{method:"DELETE"});},
};
