ALTER TABLE test_jobs
    ADD COLUMN IF NOT EXISTS k8s_namespace TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS k8s_job_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS k8s_pod_name TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_test_jobs_k8s_active
    ON test_jobs (status)
    WHERE status = 'RUNNING' AND k8s_job_name <> '';
