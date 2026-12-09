DROP INDEX IF EXISTS idx_test_jobs_k8s_active;

ALTER TABLE test_jobs
    DROP COLUMN IF EXISTS k8s_pod_name,
    DROP COLUMN IF EXISTS k8s_job_name,
    DROP COLUMN IF EXISTS k8s_namespace;
