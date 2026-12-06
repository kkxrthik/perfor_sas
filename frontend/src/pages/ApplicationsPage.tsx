import { Box, ExternalLink, Plus, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { EmptyState, ErrorBanner, LoadingState } from "../components/StateFeedback";
import type { Application } from "../types/api";
import { formatDateTime } from "../utils/format";

export function ApplicationsPage() {
  const [applications, setApplications] = useState<Application[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [formError, setFormError] = useState("");
  const [creating, setCreating] = useState(false);

  const loadApplications = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await api.listApplications();
      setApplications(res.applications ?? []);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to load applications.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadApplications();
  }, [loadApplications]);

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    setFormError("");

    const trimmedName = name.trim();
    if (trimmedName.length < 2 || trimmedName.length > 100) {
      setFormError("Application name must be between 2 and 100 characters.");
      return;
    }
    if (description.trim().length > 1000) {
      setFormError("Description must not exceed 1000 characters.");
      return;
    }

    setCreating(true);
    try {
      const res = await api.createApplication({
        application_name: trimmedName,
        description: description.trim(),
      });
      setApplications((prev) => [res.application, ...prev]);
      setName("");
      setDescription("");
    } catch (err) {
      setFormError(err instanceof ApiError ? err.message : "Failed to create application.");
    } finally {
      setCreating(false);
    }
  };

  const handleDelete = async (id: string, appName: string) => {
    setError("");
    try {
      await api.deleteApplication(id);
      setApplications((prev) => prev.filter((item) => item.id !== id));
    } catch (err) {
      setError(
        err instanceof ApiError
          ? err.message
          : `Failed to delete application "${appName}".`,
      );
    }
  };

  return (
    <div className="page-stack">
      <div className="page-header">
        <div>
          <h1>Applications</h1>
          <p className="muted-text">Register target services and manage their performance-tested APIs</p>
        </div>
      </div>

      <section className="card">
        <h2>Register New Application</h2>
        <ErrorBanner message={formError} />
        <form onSubmit={handleCreate} className="form-grid" noValidate>
          <div className="field">
            <label htmlFor="app-name">Application Name</label>
            <input
              id="app-name"
              type="text"
              placeholder="Checkout Service"
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
            />
          </div>
          <div className="field">
            <label htmlFor="app-desc">Description</label>
            <input
              id="app-desc"
              type="text"
              placeholder="Core payment and order processing APIs"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>
          <div className="form-actions-inline">
            <button type="submit" className="btn btn-primary" disabled={creating}>
              <Plus size={16} aria-hidden="true" />
              <span>{creating ? "Creating..." : "Create Application"}</span>
            </button>
          </div>
        </form>
      </section>

      <ErrorBanner message={error} onRetry={() => void loadApplications()} />

      {loading ? (
        <LoadingState message="Loading applications..." />
      ) : applications.length === 0 ? (
        <EmptyState
          title="No applications registered"
          description="Create an application above to organize and manage target API endpoints."
        />
      ) : (
        <div className="cards-grid">
          {applications.map((app) => (
            <article key={app.id} className="card app-card">
              <div className="app-card-top">
                <div className="app-card-title">
                  <Box size={18} className="text-accent" aria-hidden="true" />
                  <h3>{app.application_name}</h3>
                </div>
                <button
                  type="button"
                  className="btn btn-ghost btn-sm text-danger"
                  onClick={() => void handleDelete(app.id, app.application_name)}
                  aria-label={`Delete ${app.application_name}`}
                >
                  <Trash2 size={15} />
                </button>
              </div>
              <p className="muted-text app-card-desc">
                {app.description || "No description provided."}
              </p>
              <div className="app-card-footer">
                <span className="muted-text">Created {formatDateTime(app.created_at)}</span>
                <Link to={`/applications/${app.id}`} className="btn btn-secondary btn-sm">
                  <span>Details</span>
                  <ExternalLink size={14} aria-hidden="true" />
                </Link>
              </div>
            </article>
          ))}
        </div>
      )}
    </div>
  );
}
