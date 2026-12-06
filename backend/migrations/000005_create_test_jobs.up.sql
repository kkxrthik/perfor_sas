CREATE TABLE IF NOT EXISTS test_jobs (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint_id UUID NULL REFERENCES endpoints(id) ON DELETE SET NULL,
    configuration JSONB NOT NULL,
    encrypted_secrets TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'COMPLETED', 'FAILED', 'CANCELLED', 'TIMED_OUT')),
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ NULL,
    completed_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_test_jobs_user_id_created_at ON test_jobs (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_test_jobs_queue_claim ON test_jobs (status, created_at ASC) WHERE status = 'QUEUED';
