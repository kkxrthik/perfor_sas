export type HttpMethod = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
export type AuthType = "none" | "bearer" | "api_key" | "basic";
export type JobStatus =
  | "QUEUED"
  | "RUNNING"
  | "COMPLETED"
  | "FAILED"
  | "CANCELLED"
  | "TIMED_OUT";

export interface User {
  id: string;
  name: string;
  email: string;
  created_at: string;
  updated_at: string;
}

export interface AuthResult {
  token: string;
  expires_at: string;
  user: User;
}

export interface Application {
  id: string;
  user_id: string;
  application_name: string;
  description: string;
  created_at: string;
  updated_at: string;
}

export interface Endpoint {
  id: string;
  application_id: string;
  endpoint_url: string;
  http_method: HttpMethod;
  auth_type: AuthType;
  created_at: string;
  updated_at: string;
}

export interface ApplicationDetail {
  application: Application;
  endpoints: Endpoint[];
}

export interface TestAuthInput {
  type: AuthType;
  token?: string;
  header_name?: string;
  api_key?: string;
  username?: string;
  password?: string;
}

export interface TestAuthPreview {
  type: AuthType;
  header_name?: string;
  username?: string;
  has_secret: boolean;
  secret_masked?: string;
}

export interface TestConfigInput {
  name?: string;
  url: string;
  method: HttpMethod;
  virtual_users: number;
  duration_seconds: number;
  timeout_seconds: number;
  headers?: Record<string, string>;
  auth?: TestAuthInput;
  body?: string;
}

export interface TestConfiguration {
  id: string;
  user_id: string;
  name: string;
  url: string;
  method: HttpMethod;
  virtual_users: number;
  duration_seconds: number;
  timeout_seconds: number;
  headers: Record<string, string>;
  auth: TestAuthPreview;
  body?: string;
  created_at: string;
  updated_at: string;
}

export interface TestPlatformLimits {
  max_virtual_users: number;
  max_test_duration_seconds: number;
  max_request_timeout_seconds: number;
  max_request_size_bytes: number;
}

export interface TestConfigurationPreview {
  valid: boolean;
  name: string;
  url: string;
  method: HttpMethod;
  virtual_users: number;
  duration_seconds: number;
  timeout_seconds: number;
  headers: Record<string, string>;
  auth: TestAuthPreview;
  has_body: boolean;
  body_size_bytes: number;
  request_size_bytes: number;
  body?: string;
  platform_limits: TestPlatformLimits;
}

export interface TestJobConfigSnapshot {
  name: string;
  url: string;
  method: HttpMethod;
  virtual_users: number;
  duration_seconds: number;
  timeout_seconds: number;
  headers: Record<string, string>;
  auth: TestAuthPreview;
  body?: string;
}

export interface SubmitTestRequest extends TestConfigInput {
  endpoint_id?: string;
}

export interface TestJob {
  id: string;
  user_id: string;
  endpoint_id?: string;
  configuration: TestJobConfigSnapshot;
  status: JobStatus;
  error_message?: string;
  stdout?: string;
  stderr?: string;
  exit_code?: number;
  created_at: string;
  started_at?: string;
  completed_at?: string;
}

export interface TestResult {
  id: string;
  job_id: string;
  total_requests: number;
  successful_requests: number;
  failed_requests: number;
  average_latency: number;
  min_latency: number;
  max_latency: number;
  median_latency: number;
  p90_latency: number;
  p95_latency: number;
  p99_latency: number;
  requests_per_second: number;
  error_rate: number;
  total_iterations: number;
  actual_virtual_users: number;
  thresholds_passed: boolean;
  test_started_at: string;
  test_ended_at: string;
  created_at: string;
}

export interface TestResultResponse {
  job_id: string;
  job_status: JobStatus;
  execution_succeeded: boolean;
  thresholds_passed: boolean;
  results: TestResult;
}

export interface DashboardSummary {
  total_tests: number;
  completed_tests: number;
  failed_tests: number;
  running_tests: number;
  queued_tests: number;
  cancelled_tests: number;
  average_latency: number;
  average_error_rate: number;
  recent_tests: TestJob[];
}
