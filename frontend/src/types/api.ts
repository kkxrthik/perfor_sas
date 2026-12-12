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

export interface PerformanceThresholds {
  p95_latency_ms?: number;
  p99_latency_ms?: number;
  max_error_rate?: number;
  min_requests_per_second?: number;
}

export interface ThresholdConditionResult {
  metric: string;
  label: string;
  operator: string;
  threshold: number;
  actual: number;
  unit: string;
  passed: boolean;
  delta: number;
  message: string;
}

export interface ThresholdEvaluation {
  configured: boolean;
  passed: boolean;
  passed_count: number;
  failed_count: number;
  conditions: ThresholdConditionResult[];
  evaluated_at?: string;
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
  thresholds?: PerformanceThresholds;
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
  thresholds?: PerformanceThresholds;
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
  thresholds?: PerformanceThresholds;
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
  thresholds?: PerformanceThresholds;
  distributed?: {worker_count:number;strategy:string;allocations:number[];start_at?:string};
}

export interface SubmitTestRequest extends TestConfigInput {
  endpoint_id?: string;
  worker_count?: number;
}

export interface DistributedWorkerJob {
  id:string;parent_job_id:string;worker_index:number;virtual_users:number;status:JobStatus;
  namespace?:string;k8s_job_name?:string;pod_name?:string;stdout?:string;stderr?:string;
  metrics?:{total_requests:number;successful_requests:number;failed_requests:number;average_latency:number;p95_latency:number;p99_latency:number;requests_per_second:number;error_rate:number};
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
  threshold_evaluation?: ThresholdEvaluation;
  test_started_at: string;
  test_ended_at: string;
  created_at: string;
}

export interface TestResultResponse {
  job_id: string;
  job_status: JobStatus;
  execution_succeeded: boolean;
  thresholds_passed: boolean;
  threshold_evaluation?: ThresholdEvaluation;
  results: TestResult;
}

export interface MetricDelta {
  metric: string;
  label: string;
  unit: string;
  baseline: number;
  candidate: number;
  absolute_delta: number;
  percent_change?: number;
  direction: "improved" | "regressed" | "unchanged";
}

export interface RegressionFinding {
  category: string;
  metric: string;
  classification: "improved" | "regressed" | "unchanged";
  severity: string;
  unit?: string;
  baseline_value?: number;
  candidate_value?: number;
  absolute_delta?: number;
  percent_change?: number;
  summary: string;
}

export interface ComparedRunSummary {
  job_id: string;
  name: string;
  url: string;
  method: HttpMethod;
  virtual_users: number;
  duration_seconds: number;
  job_status: JobStatus;
  execution_succeeded: boolean;
  thresholds_passed: boolean;
  threshold_evaluation?: ThresholdEvaluation;
  created_at: string;
  started_at?: string;
  completed_at?: string;
  results: TestResult;
}

export interface TestComparisonResponse {
  baseline: ComparedRunSummary;
  candidate: ComparedRunSummary;
  latency: {
    average: MetricDelta;
    median: MetricDelta;
    p90: MetricDelta;
    p95: MetricDelta;
    p99: MetricDelta;
    max: MetricDelta;
  };
  throughput: {
    requests_per_second: MetricDelta;
    total_requests_delta: number;
  };
  error_rate: {
    error_rate_percent: MetricDelta;
    failed_requests_delta: number;
  };
  assessment: {
    overall_status: "possible_regression" | "mixed" | "improved" | "no_significant_change";
    possible_regressions: number;
    improvements: number;
    load_profile_matched: boolean;
    configuration_warnings: string[];
    caveat: string;
    findings: RegressionFinding[];
  };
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
