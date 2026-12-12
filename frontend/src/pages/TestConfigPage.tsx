import { Eye, Play, Plus, Save, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import { MethodBadge } from "../components/StatusBadge";
import type {
  AuthType,
  Endpoint,
  HttpMethod,
  PerformanceThresholds,
  SubmitTestRequest,
  TestAuthInput,
  TestConfigInput,
  TestConfiguration,
  TestConfigurationPreview,
} from "../types/api";

interface HeaderRow {
  id: number;
  key: string;
  value: string;
}

const METHODS: HttpMethod[] = ["GET", "POST", "PUT", "PATCH", "DELETE"];
const BODY_METHODS = new Set<HttpMethod>(["POST", "PUT", "PATCH"]);

export function TestConfigPage() {
  const navigate = useNavigate();
  const location = useLocation();
  const routeState = location.state as { endpoint?: Endpoint; template?: TestConfigInput } | null;
  const prefillEndpoint = routeState?.endpoint;
  const prefillTemplate = routeState?.template;

  const [name, setName] = useState("");
  const [endpointId, setEndpointId] = useState(prefillEndpoint?.id ?? "");
  const [url, setUrl] = useState(prefillEndpoint?.endpoint_url ?? "");
  const [method, setMethod] = useState<HttpMethod>(prefillEndpoint?.http_method ?? "GET");
  const [virtualUsers, setVirtualUsers] = useState(10);
  const [workerCount, setWorkerCount] = useState(1);
  const [durationSeconds, setDurationSeconds] = useState(30);
  const [timeoutSeconds, setTimeoutSeconds] = useState(10);
  const [headers, setHeaders] = useState<HeaderRow[]>([]);
  const [authType, setAuthType] = useState<AuthType>(prefillEndpoint?.auth_type ?? "none");
  const [bearerToken, setBearerToken] = useState("");
  const [apiKeyHeader, setApiKeyHeader] = useState("X-API-Key");
  const [apiKeyValue, setApiKeyValue] = useState("");
  const [basicUsername, setBasicUsername] = useState("");
  const [basicPassword, setBasicPassword] = useState("");
  const [body, setBody] = useState("");
  const [p95ThresholdMs, setP95ThresholdMs] = useState("");
  const [p99ThresholdMs, setP99ThresholdMs] = useState("");
  const [maxErrorRatePct, setMaxErrorRatePct] = useState("");
  const [minRpsThreshold, setMinRpsThreshold] = useState("");

  const [preview, setPreview] = useState<TestConfigurationPreview | null>(null);
  const [savedConfigs, setSavedConfigs] = useState<TestConfiguration[]>([]);
  const [loadingSaved, setLoadingSaved] = useState(true);

  const [formError, setFormError] = useState("");
  const [statusMessage, setStatusMessage] = useState("");
  const [busyAction, setBusyAction] = useState<"preview" | "save" | "run" | null>(null);

  const loadSavedConfigs = useCallback(async () => {
    setLoadingSaved(true);
    try {
      const res = await api.listTestConfigs();
      setSavedConfigs(res.test_configurations ?? []);
    } catch {
      // Non-blocking if saved list fails initially
    } finally {
      setLoadingSaved(false);
    }
  }, []);

  useEffect(() => {
    void loadSavedConfigs();
  }, [loadSavedConfigs]);

  useEffect(() => {
    if (!prefillTemplate) return;
    setName(prefillTemplate.name ?? ""); setUrl(prefillTemplate.url ?? ""); setMethod((prefillTemplate.method || "GET") as HttpMethod);
    setVirtualUsers(prefillTemplate.virtual_users || 10); setDurationSeconds(prefillTemplate.duration_seconds || 30); setTimeoutSeconds(prefillTemplate.timeout_seconds || 10);
    setHeaders(Object.entries(prefillTemplate.headers ?? {}).map(([key,value],i)=>({id:Date.now()+i,key,value:value==="********"?"":value})));
    setAuthType((prefillTemplate.auth?.type || "none") as AuthType); setBody(prefillTemplate.body ?? "");
    setP95ThresholdMs(prefillTemplate.thresholds?.p95_latency_ms !== undefined?String(prefillTemplate.thresholds.p95_latency_ms):"");
    setP99ThresholdMs(prefillTemplate.thresholds?.p99_latency_ms !== undefined?String(prefillTemplate.thresholds.p99_latency_ms):"");
    setMaxErrorRatePct(prefillTemplate.thresholds?.max_error_rate !== undefined?String(prefillTemplate.thresholds.max_error_rate):"");
    setMinRpsThreshold(prefillTemplate.thresholds?.min_requests_per_second !== undefined?String(prefillTemplate.thresholds.min_requests_per_second):"");
    setStatusMessage("Template defaults loaded. Enter your target URL and any authentication credentials, then preview the configuration.");
  }, [prefillTemplate]);

  const addHeaderRow = () => {
    setHeaders((prev) => [...prev, { id: Date.now() + Math.random(), key: "", value: "" }]);
  };

  const updateHeaderRow = (id: number, field: "key" | "value", val: string) => {
    setHeaders((prev) => prev.map((row) => (row.id === id ? { ...row, [field]: val } : row)));
  };

  const removeHeaderRow = (id: number) => {
    setHeaders((prev) => prev.filter((row) => row.id !== id));
  };

  const buildValidatedInput = (): TestConfigInput | null => {
    setFormError("");
    setStatusMessage("");

    const trimmedUrl = url.trim();
    try {
      const parsed = new URL(trimmedUrl);
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
        setFormError("Target URL must use http:// or https://.");
        return null;
      }
    } catch {
      setFormError("Please enter a valid Target URL.");
      return null;
    }

    if (!Number.isInteger(virtualUsers) || virtualUsers < 1) {
      setFormError("Virtual users must be at least 1.");
      return null;
    }
    if (!Number.isInteger(durationSeconds) || durationSeconds < 1) {
      setFormError("Duration must be at least 1 second.");
      return null;
    }
    if (!Number.isInteger(timeoutSeconds) || timeoutSeconds < 1) {
      setFormError("Request timeout must be at least 1 second.");
      return null;
    }

    const headerMap: Record<string, string> = {};
    for (const row of headers) {
      const k = row.key.trim();
      if (!k && !row.value.trim()) continue;
      if (!k) {
        setFormError("Header name cannot be empty when a header value is provided.");
        return null;
      }
      headerMap[k] = row.value;
    }

    let auth: TestAuthInput = { type: authType };
    if (authType === "bearer") {
      if (!bearerToken.trim()) {
        setFormError("Bearer token is required when Bearer auth is selected.");
        return null;
      }
      auth = { type: "bearer", token: bearerToken.trim() };
    } else if (authType === "api_key") {
      if (!apiKeyHeader.trim() || !apiKeyValue.trim()) {
        setFormError("Header name and API key are required for API Key authentication.");
        return null;
      }
      auth = {
        type: "api_key",
        header_name: apiKeyHeader.trim(),
        api_key: apiKeyValue.trim(),
      };
    } else if (authType === "basic") {
      if (!basicUsername.trim() || !basicPassword) {
        setFormError("Username and password are required for Basic authentication.");
        return null;
      }
      auth = {
        type: "basic",
        username: basicUsername.trim(),
        password: basicPassword,
      };
    }

    if (body.trim() && !BODY_METHODS.has(method)) {
      setFormError("Request body is only supported for POST, PUT, and PATCH methods.");
      return null;
    }

    const thresholds: PerformanceThresholds = {};
    if (p95ThresholdMs.trim() !== "") {
      const val = Number(p95ThresholdMs);
      if (!Number.isFinite(val) || val <= 0) {
        setFormError("Max P95 latency threshold must be greater than 0 ms.");
        return null;
      }
      thresholds.p95_latency_ms = val;
    }
    if (p99ThresholdMs.trim() !== "") {
      const val = Number(p99ThresholdMs);
      if (!Number.isFinite(val) || val <= 0) {
        setFormError("Max P99 latency threshold must be greater than 0 ms.");
        return null;
      }
      thresholds.p99_latency_ms = val;
    }
    if (
      thresholds.p95_latency_ms !== undefined &&
      thresholds.p99_latency_ms !== undefined &&
      thresholds.p99_latency_ms < thresholds.p95_latency_ms
    ) {
      setFormError("Max P99 latency threshold must be greater than or equal to Max P95 latency.");
      return null;
    }
    if (maxErrorRatePct.trim() !== "") {
      const val = Number(maxErrorRatePct);
      if (!Number.isFinite(val) || val < 0 || val > 100) {
        setFormError("Max error rate threshold must be between 0 and 100%.");
        return null;
      }
      thresholds.max_error_rate = val;
    }
    if (minRpsThreshold.trim() !== "") {
      const val = Number(minRpsThreshold);
      if (!Number.isFinite(val) || val <= 0) {
        setFormError("Minimum throughput (requests/sec) must be greater than 0.");
        return null;
      }
      thresholds.min_requests_per_second = val;
    }

    const hasThresholds = Object.keys(thresholds).length > 0;

    return {
      ...(name.trim() ? { name: name.trim() } : {}),
      url: trimmedUrl,
      method,
      virtual_users: virtualUsers,
      duration_seconds: durationSeconds,
      timeout_seconds: timeoutSeconds,
      ...(Object.keys(headerMap).length > 0 ? { headers: headerMap } : {}),
      auth,
      ...(BODY_METHODS.has(method) && body ? { body } : {}),
      ...(hasThresholds ? { thresholds } : {}),
    };
  };

  const handlePreview = async () => {
    const payload = buildValidatedInput();
    if (!payload) return;

    setBusyAction("preview");
    try {
      const res = await api.previewTestConfig(payload);
      setPreview(res.preview);
    } catch (err) {
      setPreview(null);
      setFormError(err instanceof ApiError ? err.message : "Failed to preview configuration.");
    } finally {
      setBusyAction(null);
    }
  };

  const handleSaveConfig = async () => {
    const payload = buildValidatedInput();
    if (!payload) return;

    setBusyAction("save");
    try {
      const res = await api.createTestConfig(payload);
      setSavedConfigs((prev) => [res.test_configuration, ...prev]);
      setStatusMessage("Configuration saved securely.");
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Failed to save configuration.");
    } finally {
      setBusyAction(null);
    }
  };

  const handleRunTest = async () => {
    const payload = buildValidatedInput();
    if (!payload) return;

    const submitPayload: SubmitTestRequest = {
      ...payload,
      ...(workerCount > 1 ? { worker_count: workerCount } : {}),
      ...(endpointId ? { endpoint_id: endpointId } : {}),
    };

    setBusyAction("run");
    try {
      const res = await api.submitTest(submitPayload);
      navigate(`/tests/${res.job.id}`);
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Failed to submit test job.");
    } finally {
      setBusyAction(null);
    }
  };

  const loadIntoForm = (cfg: TestConfiguration) => {
    setEndpointId("");
    setName(cfg.name);
    setUrl(cfg.url);
    setMethod(cfg.method);
    setVirtualUsers(cfg.virtual_users);
    setDurationSeconds(cfg.duration_seconds);
    setTimeoutSeconds(cfg.timeout_seconds);
    setBody(cfg.body ?? "");
    setP95ThresholdMs(cfg.thresholds?.p95_latency_ms !== undefined ? String(cfg.thresholds.p95_latency_ms) : "");
    setP99ThresholdMs(cfg.thresholds?.p99_latency_ms !== undefined ? String(cfg.thresholds.p99_latency_ms) : "");
    setMaxErrorRatePct(cfg.thresholds?.max_error_rate !== undefined ? String(cfg.thresholds.max_error_rate) : "");
    setMinRpsThreshold(
      cfg.thresholds?.min_requests_per_second !== undefined ? String(cfg.thresholds.min_requests_per_second) : "",
    );
    setAuthType(cfg.auth.type);
    setHeaders(
      Object.entries(cfg.headers ?? {}).map(([k, v], i) => ({
        id: Date.now() + i,
        key: k,
        value: v === "********" ? "" : v,
      })),
    );
    setPreview(null);
    setStatusMessage("Loaded saved configuration. Re-enter credentials if the test uses auth secrets.");
  };

  const handleDeleteSaved = async (id: string) => {
    try {
      await api.deleteTestConfig(id);
      setSavedConfigs((prev) => prev.filter((c) => c.id !== id));
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Failed to delete saved configuration.");
    }
  };

  const bodySupported = BODY_METHODS.has(method);

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <h1>Test Configuration</h1>
          <p className="muted-text">
            Validate target URLs, load parameters, headers, and credentials before launching k6
          </p>
        </div>
      </div>

      <section className="card">
        <ErrorBanner message={formError} />
        {statusMessage ? <div className="success-banner">{statusMessage}</div> : null}

        <div className="form-stack">
          <div className="form-grid">
            <div className="field">
              <label htmlFor="tc-name">Test Name (optional)</label>
              <input
                id="tc-name"
                type="text"
                placeholder="Checkout API Stress Test"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>

            <div className="field field-wide">
              <label htmlFor="tc-url">Target URL</label>
              <input
                id="tc-url"
                type="url"
                placeholder="https://test.k6.io"
                value={url}
                onChange={(e) => {
                  setUrl(e.target.value);
                  setEndpointId("");
                }}
                required
              />
            </div>

            <div className="field">
              <label htmlFor="tc-method">HTTP Method</label>
              <select
                id="tc-method"
                value={method}
                onChange={(e) => setMethod(e.target.value as HttpMethod)}
              >
                {METHODS.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="form-grid">
            <div className="field">
              <label htmlFor="tc-vus">Virtual Users</label>
              <input
                id="tc-vus"
                type="number"
                min={1}
                value={virtualUsers}
                onChange={(e) => setVirtualUsers(Number(e.target.value))}
              />
            </div>
            <div className="field">
              <label htmlFor="tc-workers">Kubernetes Workers</label>
              <input id="tc-workers" type="number" min={1} max={8} value={workerCount} onChange={(e)=>setWorkerCount(Math.max(1,Math.min(8,Number(e.target.value)||1)))}/>
              <small>One worker is the default. Multiple workers split total VUs evenly (maximum 8), require Kubernetes mode, and still obey the total VU platform limit.</small>
            </div>
            <div className="field">
              <label htmlFor="tc-duration">Duration (seconds)</label>
              <input
                id="tc-duration"
                type="number"
                min={1}
                value={durationSeconds}
                onChange={(e) => setDurationSeconds(Number(e.target.value))}
              />
            </div>
            <div className="field">
              <label htmlFor="tc-timeout">Request Timeout (seconds)</label>
              <input
                id="tc-timeout"
                type="number"
                min={1}
                value={timeoutSeconds}
                onChange={(e) => setTimeoutSeconds(Number(e.target.value))}
              />
            </div>
          </div>

          <div className="subpanel">
            <div className="section-header">
              <h3>Headers</h3>
              <button type="button" className="btn btn-secondary btn-sm" onClick={addHeaderRow}>
                <Plus size={14} aria-hidden="true" />
                <span>Add Header</span>
              </button>
            </div>
            {headers.length === 0 ? (
              <p className="muted-text">No custom headers configured.</p>
            ) : (
              <div className="header-rows">
                {headers.map((row) => (
                  <div key={row.id} className="header-row">
                    <input
                      type="text"
                      placeholder="Header name (e.g. Content-Type)"
                      value={row.key}
                      onChange={(e) => updateHeaderRow(row.id, "key", e.target.value)}
                    />
                    <input
                      type="text"
                      placeholder="Value"
                      value={row.value}
                      onChange={(e) => updateHeaderRow(row.id, "value", e.target.value)}
                    />
                    <button
                      type="button"
                      className="btn btn-ghost btn-sm text-danger"
                      onClick={() => removeHeaderRow(row.id)}
                      aria-label="Remove header"
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="subpanel">
            <h3>Authentication</h3>
            <div className="form-grid">
              <div className="field">
                <label htmlFor="tc-auth-type">Authentication Type</label>
                <select
                  id="tc-auth-type"
                  value={authType}
                  onChange={(e) => setAuthType(e.target.value as AuthType)}
                >
                  <option value="none">None</option>
                  <option value="bearer">Bearer Token</option>
                  <option value="api_key">API Key</option>
                  <option value="basic">Basic Auth</option>
                </select>
              </div>

              {authType === "bearer" ? (
                <div className="field field-wide">
                  <label htmlFor="tc-bearer">Bearer Token</label>
                  <input
                    id="tc-bearer"
                    type="password"
                    placeholder="Enter bearer token"
                    value={bearerToken}
                    onChange={(e) => setBearerToken(e.target.value)}
                  />
                </div>
              ) : null}

              {authType === "api_key" ? (
                <>
                  <div className="field">
                    <label htmlFor="tc-apikey-hdr">Header Name</label>
                    <input
                      id="tc-apikey-hdr"
                      type="text"
                      value={apiKeyHeader}
                      onChange={(e) => setApiKeyHeader(e.target.value)}
                    />
                  </div>
                  <div className="field">
                    <label htmlFor="tc-apikey-val">API Key</label>
                    <input
                      id="tc-apikey-val"
                      type="password"
                      placeholder="Enter API key"
                      value={apiKeyValue}
                      onChange={(e) => setApiKeyValue(e.target.value)}
                    />
                  </div>
                </>
              ) : null}

              {authType === "basic" ? (
                <>
                  <div className="field">
                    <label htmlFor="tc-basic-user">Username</label>
                    <input
                      id="tc-basic-user"
                      type="text"
                      value={basicUsername}
                      onChange={(e) => setBasicUsername(e.target.value)}
                    />
                  </div>
                  <div className="field">
                    <label htmlFor="tc-basic-pass">Password</label>
                    <input
                      id="tc-basic-pass"
                      type="password"
                      value={basicPassword}
                      onChange={(e) => setBasicPassword(e.target.value)}
                    />
                  </div>
                </>
              ) : null}
            </div>
          </div>

          <div className="field">
            <label htmlFor="tc-body">
              Request Body {bodySupported ? "(JSON / payload)" : "(disabled for GET / DELETE)"}
            </label>
            <textarea
              id="tc-body"
              rows={4}
              disabled={!bodySupported}
              placeholder={bodySupported ? '{"example": "payload"}' : "Select POST, PUT, or PATCH to provide a request body"}
              value={bodySupported ? body : ""}
              onChange={(e) => setBody(e.target.value)}
            />
          </div>

          <div className="subpanel">
            <div>
              <h3>Performance Thresholds (optional)</h3>
              <p className="muted-text">
                Leave blank to omit a condition. Threshold failures do not overwrite execution status.
              </p>
            </div>
            <div className="form-grid">
              <div className="field">
                <label htmlFor="tc-th-p95">Max P95 Latency (ms)</label>
                <input
                  id="tc-th-p95"
                  type="number"
                  min={1}
                  step="any"
                  placeholder="e.g. 500"
                  value={p95ThresholdMs}
                  onChange={(e) => setP95ThresholdMs(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="tc-th-p99">Max P99 Latency (ms)</label>
                <input
                  id="tc-th-p99"
                  type="number"
                  min={1}
                  step="any"
                  placeholder="e.g. 1000"
                  value={p99ThresholdMs}
                  onChange={(e) => setP99ThresholdMs(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="tc-th-err">Max Error Rate (%)</label>
                <input
                  id="tc-th-err"
                  type="number"
                  min={0}
                  max={100}
                  step="any"
                  placeholder="e.g. 1"
                  value={maxErrorRatePct}
                  onChange={(e) => setMaxErrorRatePct(e.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="tc-th-rps">Min Throughput (req/s)</label>
                <input
                  id="tc-th-rps"
                  type="number"
                  min={0.1}
                  step="any"
                  placeholder="e.g. 50"
                  value={minRpsThreshold}
                  onChange={(e) => setMinRpsThreshold(e.target.value)}
                />
              </div>
            </div>
          </div>

          <div className="button-row">
            <button
              type="button"
              className="btn btn-secondary"
              disabled={busyAction !== null}
              onClick={() => void handlePreview()}
            >
              <Eye size={16} aria-hidden="true" />
              <span>{busyAction === "preview" ? "Validating..." : "Preview Configuration"}</span>
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              disabled={busyAction !== null}
              onClick={() => void handleSaveConfig()}
            >
              <Save size={16} aria-hidden="true" />
              <span>{busyAction === "save" ? "Saving..." : "Save Configuration"}</span>
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={busyAction !== null}
              onClick={() => void handleRunTest()}
            >
              <Play size={16} aria-hidden="true" />
              <span>{busyAction === "run" ? "Submitting..." : "Run Performance Test"}</span>
            </button>
          </div>
        </div>
      </section>

      {preview ? (
        <section className="card" aria-label="Configuration preview">
          <div className="section-header">
            <h2>Validated Configuration Preview</h2>
            <span className="badge badge-success">Validated</span>
          </div>
          <div className="preview-grid">
            <div>
              <span className="muted-text">Target</span>
              <div className="cell-mono">
                {preview.method} {preview.url}
              </div>
            </div>
            <div>
              <span className="muted-text">Load Profile</span>
              <div>
                {preview.virtual_users} VUs · {preview.duration_seconds}s · timeout {preview.timeout_seconds}s
              </div>
            </div>
            <div>
              <span className="muted-text">Auth</span>
              <div>
                {preview.auth.type} {preview.auth.has_secret ? `(${preview.auth.secret_masked})` : ""}
              </div>
            </div>
            <div>
              <span className="muted-text">Platform Limits</span>
              <div className="cell-mono">
                Max {preview.platform_limits.max_virtual_users} VUs · {preview.platform_limits.max_test_duration_seconds}s · {preview.platform_limits.max_request_size_bytes} B
              </div>
            </div>
            <div>
              <span className="muted-text">Performance Thresholds</span>
              <div className="cell-mono">
                {preview.thresholds
                  ? [
                      preview.thresholds.p95_latency_ms !== undefined ? `P95 <= ${preview.thresholds.p95_latency_ms}ms` : null,
                      preview.thresholds.p99_latency_ms !== undefined ? `P99 <= ${preview.thresholds.p99_latency_ms}ms` : null,
                      preview.thresholds.max_error_rate !== undefined ? `Err <= ${preview.thresholds.max_error_rate}%` : null,
                      preview.thresholds.min_requests_per_second !== undefined
                        ? `RPS >= ${preview.thresholds.min_requests_per_second}`
                        : null,
                    ]
                      .filter(Boolean)
                      .join(" · ") || "None"
                  : "None"}
              </div>
            </div>
          </div>
        </section>
      ) : null}

      <section className="card">
        <h2>Saved Configurations</h2>
        {loadingSaved ? (
          <LoadingState message="Loading saved configurations..." />
        ) : savedConfigs.length === 0 ? (
          <EmptyState
            title="No saved configurations"
            description="Save a configuration above to reuse its target URL and load profile later."
          />
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Name / URL</th>
                  <th>Method</th>
                  <th>Load</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {savedConfigs.map((cfg) => (
                  <tr key={cfg.id}>
                    <td>
                      <div className="cell-title">{cfg.name}</div>
                      <div className="cell-mono">{cfg.url}</div>
                    </td>
                    <td>
                      <MethodBadge method={cfg.method} />
                    </td>
                    <td className="cell-mono">
                      {cfg.virtual_users} VUs · {cfg.duration_seconds}s
                    </td>
                    <td>
                      <div className="table-actions">
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          onClick={() => loadIntoForm(cfg)}
                        >
                          Load
                        </button>
                        <button type="button" className="btn btn-secondary btn-sm" onClick={()=>navigate("/templates",{state:{sourceConfigId:cfg.id,sourceName:cfg.name}})}>Save as Template</button>
                        <button
                          type="button"
                          className="btn btn-ghost btn-sm text-danger"
                          onClick={() => void handleDeleteSaved(cfg.id)}
                          aria-label={`Delete ${cfg.name}`}
                        >
                          <Trash2 size={14} />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
