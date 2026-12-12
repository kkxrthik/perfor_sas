CREATE TABLE IF NOT EXISTS test_templates (
    id UUID PRIMARY KEY,
    owner_id UUID NULL REFERENCES users(id) ON DELETE CASCADE,
    source_configuration_id UUID NULL REFERENCES test_configurations(id) ON DELETE SET NULL,
    template_name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL,
    configuration JSONB NOT NULL,
    visibility TEXT NOT NULL CHECK (visibility IN ('PLATFORM','PRIVATE')),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((visibility='PLATFORM' AND owner_id IS NULL) OR (visibility='PRIVATE' AND owner_id IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS idx_test_templates_library ON test_templates(visibility,category,template_name);
CREATE INDEX IF NOT EXISTS idx_test_templates_owner ON test_templates(owner_id,updated_at DESC) WHERE owner_id IS NOT NULL;

INSERT INTO test_templates(id,owner_id,template_name,description,category,configuration,visibility) VALUES
('18000000-0000-4000-8000-000000000001',NULL,'REST API Load','Suggested defaults for steady REST API load testing.','API','{"method":"GET","virtual_users":50,"duration_seconds":300,"timeout_seconds":10,"headers":{"Accept":"application/json"},"auth":{"type":"none"}}','PLATFORM'),
('18000000-0000-4000-8000-000000000002',NULL,'Login API','Suggested defaults for exercising an authentication endpoint. Add a request body and credentials for your own environment.','API','{"method":"POST","virtual_users":20,"duration_seconds":120,"timeout_seconds":10,"headers":{"Content-Type":"application/json","Accept":"application/json"},"auth":{"type":"none"},"body":"{}"}','PLATFORM'),
('18000000-0000-4000-8000-000000000003',NULL,'Product Search API','Suggested defaults for read-heavy product search traffic.','API','{"method":"GET","virtual_users":40,"duration_seconds":180,"timeout_seconds":10,"headers":{"Accept":"application/json"},"auth":{"type":"none"}}','PLATFORM'),
('18000000-0000-4000-8000-000000000004',NULL,'Checkout API','Suggested defaults for a checkout flow endpoint; add a safe test payload before running.','API','{"method":"POST","virtual_users":10,"duration_seconds":120,"timeout_seconds":15,"headers":{"Content-Type":"application/json","Accept":"application/json"},"auth":{"type":"none"},"body":"{}"}','PLATFORM'),
('18000000-0000-4000-8000-000000000005',NULL,'Payment API','Conservative suggested defaults for testing a payment endpoint in an approved test environment.','API','{"method":"POST","virtual_users":5,"duration_seconds":60,"timeout_seconds":15,"headers":{"Content-Type":"application/json","Accept":"application/json"},"auth":{"type":"none"},"body":"{}"}','PLATFORM'),
('18000000-0000-4000-8000-000000000006',NULL,'Stress Test','Suggested ramp ceiling settings for controlled stress testing. Verify target capacity and authorization first.','Load Profile','{"method":"GET","virtual_users":100,"duration_seconds":300,"timeout_seconds":15,"headers":{"Accept":"application/json"},"auth":{"type":"none"}}','PLATFORM'),
('18000000-0000-4000-8000-000000000007',NULL,'Smoke Performance','Quick low-volume check for a deployment or endpoint.','Load Profile','{"method":"GET","virtual_users":1,"duration_seconds":30,"timeout_seconds":10,"headers":{"Accept":"application/json"},"auth":{"type":"none"}}','PLATFORM'),
('18000000-0000-4000-8000-000000000008',NULL,'Endurance Test','Suggested sustained-load settings for observing long-running behavior, within the default platform duration ceiling.','Load Profile','{"method":"GET","virtual_users":20,"duration_seconds":300,"timeout_seconds":10,"headers":{"Accept":"application/json"},"auth":{"type":"none"}}','PLATFORM')
ON CONFLICT(id) DO NOTHING;
