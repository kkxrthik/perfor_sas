CREATE TABLE IF NOT EXISTS distributed_test_workers (
    id UUID PRIMARY KEY,
    parent_job_id UUID NOT NULL REFERENCES test_jobs(id) ON DELETE CASCADE,
    worker_index INTEGER NOT NULL CHECK (worker_index > 0),
    virtual_users INTEGER NOT NULL CHECK (virtual_users > 0),
    status TEXT NOT NULL CHECK (status IN ('QUEUED','RUNNING','COMPLETED','FAILED','CANCELLED','TIMED_OUT')),
    k8s_namespace TEXT NOT NULL DEFAULT '',
    k8s_job_name TEXT NOT NULL DEFAULT '',
    k8s_pod_name TEXT NOT NULL DEFAULT '',
    stdout TEXT NOT NULL DEFAULT '',
    stderr TEXT NOT NULL DEFAULT '',
    metrics JSONB NULL,
    exit_code INTEGER NULL,
    started_at TIMESTAMPTZ NULL,
    completed_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(parent_job_id,worker_index)
);
CREATE INDEX IF NOT EXISTS idx_distributed_workers_parent_status
    ON distributed_test_workers(parent_job_id,status,worker_index);
CREATE UNIQUE INDEX IF NOT EXISTS idx_distributed_workers_k8s_job
    ON distributed_test_workers(k8s_namespace,k8s_job_name) WHERE k8s_job_name<>'';
