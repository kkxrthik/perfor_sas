import { Pencil, Play, Plus, Trash2, X } from "lucide-react";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import { MethodBadge } from "../components/StatusBadge";
import type { Application, AuthType, Endpoint, HttpMethod } from "../types/api";

const HTTP_METHODS: HttpMethod[] = ["GET", "POST", "PUT", "PATCH", "DELETE"];
const AUTH_TYPES: AuthType[] = ["none", "bearer", "api_key", "basic"];

export function EndpointsPage() {
  const { id: routeAppId } = useParams<{ id: string }>();
  const navigate = useNavigate();

  const [applications, setApplications] = useState<Application[]>([]);
  const [selectedAppId, setSelectedAppId] = useState<string>(routeAppId ?? "");
  const [endpoints, setEndpoints] = useState<Endpoint[]>([]);

  const [loadingApps, setLoadingApps] = useState(true);
  const [loadingEndpoints, setLoadingEndpoints] = useState(false);
  const [error, setError] = useState("");
  const [formError, setFormError] = useState("");

  const [editingId, setEditingId] = useState<string | null>(null);
  const [endpointUrl, setEndpointUrl] = useState("");
  const [httpMethod, setHttpMethod] = useState<HttpMethod>("GET");
  const [authType, setAuthType] = useState<AuthType>("none");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (routeAppId) {
      setSelectedAppId(routeAppId);
    }
  }, [routeAppId]);

  const loadApps = useCallback(async () => {
    setLoadingApps(true);
    setError("");
    try {
      const res = await api.listApplications();
      const apps = res.applications ?? [];
      setApplications(apps);
      if (!routeAppId && apps.length > 0) {
        setSelectedAppId((prev) => prev || apps[0].id);
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load applications.");
    } finally {
      setLoadingApps(false);
    }
  }, [routeAppId]);

  useEffect(() => {
    void loadApps();
  }, [loadApps]);

  const loadEndpoints = useCallback(async (appId: string) => {
    if (!appId) {
      setEndpoints([]);
      return;
    }
    setLoadingEndpoints(true);
    setError("");
    try {
      const res = await api.listEndpoints(appId);
      setEndpoints(res.endpoints ?? []);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load endpoints.");
    } finally {
      setLoadingEndpoints(false);
    }
  }, []);

  useEffect(() => {
    void loadEndpoints(selectedAppId);
  }, [selectedAppId, loadEndpoints]);

  const resetForm = () => {
    setEditingId(null);
    setEndpointUrl("");
    setHttpMethod("GET");
    setAuthType("none");
    setFormError("");
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setFormError("");

    if (!selectedAppId) {
      setFormError("Please select an application first.");
      return;
    }

    const trimmedUrl = endpointUrl.trim();
    try {
      const parsed = new URL(trimmedUrl);
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
        setFormError("Endpoint URL must use http:// or https://.");
        return;
      }
    } catch {
      setFormError("Please enter a valid endpoint URL (e.g. https://api.example.com/v1/health).");
      return;
    }

    setSubmitting(true);
    try {
      if (editingId) {
        const res = await api.updateEndpoint(editingId, {
          endpoint_url: trimmedUrl,
          http_method: httpMethod,
          auth_type: authType,
        });
        setEndpoints((prev) => prev.map((item) => (item.id === editingId ? res.endpoint : item)));
      } else {
        const res = await api.registerEndpoint(selectedAppId, {
          endpoint_url: trimmedUrl,
          http_method: httpMethod,
          auth_type: authType,
        });
        setEndpoints((prev) => [res.endpoint, ...prev]);
      }
      resetForm();
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Failed to save endpoint.");
    } finally {
      setSubmitting(false);
    }
  };

  const handleStartEdit = (ep: Endpoint) => {
    setEditingId(ep.id);
    setEndpointUrl(ep.endpoint_url);
    setHttpMethod(ep.http_method);
    setAuthType(ep.auth_type);
    setFormError("");
  };

  const handleDelete = async (endpointId: string) => {
    setError("");
    try {
      await api.deleteEndpoint(endpointId);
      setEndpoints((prev) => prev.filter((ep) => ep.id !== endpointId));
      if (editingId === endpointId) {
        resetForm();
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to delete endpoint.");
    }
  };

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <h1>API Endpoint Management</h1>
          <p className="muted-text">Register, update, and remove target API endpoints per application</p>
        </div>
        {!loadingApps && applications.length > 0 ? (
          <div className="inline-select">
            <label htmlFor="app-selector">Application</label>
            <select
              id="app-selector"
              value={selectedAppId}
              onChange={(e) => {
                setSelectedAppId(e.target.value);
                resetForm();
              }}
            >
              {applications.map((app) => (
                <option key={app.id} value={app.id}>
                  {app.application_name}
                </option>
              ))}
            </select>
          </div>
        ) : null}
      </div>

      <ErrorBanner message={error} onRetry={() => void loadApps()} />

      {loadingApps ? (
        <LoadingState message="Loading applications..." />
      ) : applications.length === 0 ? (
        <EmptyState
          title="No applications available"
          description="Create an application before registering API endpoints."
          action={
            <Link to="/applications" className="btn btn-primary">
              Go to Applications
            </Link>
          }
        />
      ) : (
        <>
          <section className="card">
            <div className="section-header">
              <h2>{editingId ? "Update Endpoint" : "Register API Endpoint"}</h2>
              {editingId ? (
                <button type="button" className="btn btn-ghost btn-sm" onClick={resetForm}>
                  <X size={15} aria-hidden="true" />
                  <span>Cancel edit</span>
                </button>
              ) : null}
            </div>
            <ErrorBanner message={formError} />
            <form onSubmit={handleSubmit} className="form-grid" noValidate>
              <div className="field field-wide">
                <label htmlFor="ep-url">Endpoint URL</label>
                <input
                  id="ep-url"
                  type="url"
                  placeholder="https://test.k6.io/public/crocodiles/"
                  value={endpointUrl}
                  onChange={(e) => setEndpointUrl(e.target.value)}
                  required
                />
              </div>

              <div className="field">
                <label htmlFor="ep-method">HTTP Method</label>
                <select
                  id="ep-method"
                  value={httpMethod}
                  onChange={(e) => setHttpMethod(e.target.value as HttpMethod)}
                >
                  {HTTP_METHODS.map((m) => (
                    <option key={m} value={m}>
                      {m}
                    </option>
                  ))}
                </select>
              </div>

              <div className="field">
                <label htmlFor="ep-auth">Auth Type</label>
                <select
                  id="ep-auth"
                  value={authType}
                  onChange={(e) => setAuthType(e.target.value as AuthType)}
                >
                  {AUTH_TYPES.map((t) => (
                    <option key={t} value={t}>
                      {t}
                    </option>
                  ))}
                </select>
              </div>

              <div className="form-actions-inline">
                <button type="submit" className="btn btn-primary" disabled={submitting}>
                  <Plus size={16} aria-hidden="true" />
                  <span>
                    {submitting ? "Saving..." : editingId ? "Update Endpoint" : "Register Endpoint"}
                  </span>
                </button>
              </div>
            </form>
          </section>

          <section className="card">
            <h2>Registered Endpoints</h2>
            {loadingEndpoints ? (
              <LoadingState message="Loading endpoints..." />
            ) : endpoints.length === 0 ? (
              <EmptyState
                title="No endpoints for this application"
                description="Register an endpoint above to include it in your load tests."
              />
            ) : (
              <div className="table-wrap">
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>Method</th>
                      <th>Endpoint URL</th>
                      <th>Auth Type</th>
                      <th>Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {endpoints.map((ep) => (
                      <tr key={ep.id}>
                        <td>
                          <MethodBadge method={ep.http_method} />
                        </td>
                        <td className="cell-mono">{ep.endpoint_url}</td>
                        <td>
                          <span className="pill">{ep.auth_type}</span>
                        </td>
                        <td>
                          <div className="table-actions">
                            <button
                              type="button"
                              className="btn btn-primary btn-sm"
                              onClick={() =>
                                navigate("/test-configs/new", { state: { endpoint: ep } })
                              }
                            >
                              <Play size={13} aria-hidden="true" />
                              <span>Test</span>
                            </button>
                            <button
                              type="button"
                              className="btn btn-secondary btn-sm"
                              onClick={() => handleStartEdit(ep)}
                              aria-label={`Edit ${ep.endpoint_url}`}
                            >
                              <Pencil size={13} />
                            </button>
                            <button
                              type="button"
                              className="btn btn-ghost btn-sm text-danger"
                              onClick={() => void handleDelete(ep.id)}
                              aria-label={`Delete ${ep.endpoint_url}`}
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
        </>
      )}
    </div>
  );
}
