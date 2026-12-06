import type { HttpMethod, JobStatus } from "../types/api";

const JOB_STATUS_CLASSES: Record<JobStatus, string> = {
  QUEUED: "badge badge-queued",
  RUNNING: "badge badge-running",
  COMPLETED: "badge badge-success",
  FAILED: "badge badge-danger",
  CANCELLED: "badge badge-neutral",
  TIMED_OUT: "badge badge-warning",
};

const METHOD_CLASSES: Record<HttpMethod, string> = {
  GET: "method-badge method-get",
  POST: "method-badge method-post",
  PUT: "method-badge method-put",
  PATCH: "method-badge method-patch",
  DELETE: "method-badge method-delete",
};

export function JobStatusBadge({ status }: { status: JobStatus }) {
  return (
    <span className={JOB_STATUS_CLASSES[status] ?? "badge badge-neutral"}>
      <span className="status-dot" aria-hidden="true" />
      {status}
    </span>
  );
}

export function MethodBadge({ method }: { method: HttpMethod }) {
  return <span className={METHOD_CLASSES[method] ?? "method-badge"}>{method}</span>;
}
