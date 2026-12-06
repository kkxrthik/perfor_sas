import { ArrowLeft, Play, Save, Trash2, Webhook } from "lucide-react";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import { MethodBadge } from "../components/StatusBadge";
import type { Application, Endpoint } from "../types/api";
import { formatDateTime } from "../utils/format";

export function ApplicationDetailPage() {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();

  const [application, setApplication] = useState<Application | null>(null);
  const [endpoints, setEndpoints] = useState<Endpoint[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const [editName, setEditName] = useState("");
  const [editDesc, setEditDesc] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveMessage, setSaveMessage] = useState("");

  const loadDetails = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    setError("");
    try {
      const detail = await api.getApplicationDetails(id);
      setApplication(detail.application);
      setEndpoints(detail.endpoints ?? []);
      setEditName(detail.application.application_name);
      setEditDesc(detail.application.description);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load application details.");
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void loadDetails();
  }, [loadDetails]);

  const handleUpdate = async (e: FormEvent) => {
    e.preventDefault();
    if (!id) return;
    setError("");
    setSaveMessage("");

    const trimmedName = editName.trim();
    if (trimmedName.length < 2 || trimmedName.length > 100) {
      setError("Application name must be between 2 and 100 characters.");
      return;
    }

    setSaving(true);
    try {
      const res = await api.updateApplication(id, {
        application_name: trimmedName,
        description: editDesc.trim(),
      });
      setApplication(res.application);
      setSaveMessage("Application updated.");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to update application.");
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async () => {
    if (!id) return;
    setError("");
    try {
      await api.deleteApplication(id);
      navigate("/applications");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to delete application.");
    }
  };

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <Link to="/applications" className="back-link">
            <ArrowLeft size={15} aria-hidden="true" />
            <span>Back to Applications</span>
          </Link>
          <h1>{application?.application_name ?? "Application Details"}</h1>
        </div>
        {application ? (
          <div className="header-actions">
            <Link to={`/applications/${application.id}/endpoints`} className="btn btn-secondary">
              <Webhook size={15} aria-hidden="true" />
              <span>Manage Endpoints</span>
            </Link>
            <button type="button" className="btn btn-danger" onClick={() => void handleDelete()}>
              <Trash2 size={15} aria-hidden="true" />
              <span>Delete</span>
            </button>
          </div>
        ) : null}
      </div>

      <ErrorBanner message={error} onRetry={() => void loadDetails()} />

      {loading ? (
        <LoadingState message="Loading application details..." />
      ) : application ? (
        <>
          <section className="card">
            <h2>Application Settings</h2>
            {saveMessage ? <div className="success-banner">{saveMessage}</div> : null}
            <form onSubmit={handleUpdate} className="form-grid" noValidate>
              <div className="field">
                <label htmlFor="edit-app-name">Application Name</label>
                <input
                  id="edit-app-name"
                  type="text"
                  value={editName}
                  onChange={(e) => setEditName(e.target.value)}
                  required
                />
              </div>
              <div className="field">
                <label htmlFor="edit-app-desc">Description</label>
                <input
                  id="edit-app-desc"
                  type="text"
                  value={editDesc}
                  onChange={(e) => setEditDesc(e.target.value)}
                />
              </div>
              <div className="form-actions-inline">
                <button type="submit" className="btn btn-primary" disabled={saving}>
                  <Save size={15} aria-hidden="true" />
                  <span>{saving ? "Saving..." : "Save Changes"}</span>
                </button>
              </div>
            </form>
            <p className="muted-text meta-line">
              ID: <code>{application.id}</code> · Updated {formatDateTime(application.updated_at)}
            </p>
          </section>

          <section className="card">
            <div className="section-header">
              <h2>Registered Endpoints ({endpoints.length})</h2>
              <Link to={`/applications/${application.id}/endpoints`} className="btn btn-secondary btn-sm">
                Add / Edit Endpoints
              </Link>
            </div>

            {endpoints.length === 0 ? (
              <EmptyState
                title="No endpoints registered"
                description="Register HTTP endpoints for this application to benchmark them with k6."
                action={
                  <Link to={`/applications/${application.id}/endpoints`} className="btn btn-primary">
                    Register Endpoint
                  </Link>
                }
              />
            ) : (
              <div className="table-wrap">
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>Method</th>
                      <th>Endpoint URL</th>
                      <th>Auth Type</th>
                      <th>Action</th>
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
                          <button
                            type="button"
                            className="btn btn-primary btn-sm"
                            onClick={() =>
                              navigate("/test-configs/new", {
                                state: { endpoint: ep },
                              })
                            }
                          >
                            <Play size={13} aria-hidden="true" />
                            <span>Configure Test</span>
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </>
      ) : null}
    </div>
  );
}
