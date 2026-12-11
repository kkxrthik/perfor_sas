ALTER TABLE test_configurations
    ADD COLUMN IF NOT EXISTS thresholds JSONB NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE test_results
    ADD COLUMN IF NOT EXISTS threshold_evaluation JSONB NOT NULL DEFAULT '{}'::jsonb;
