ALTER TABLE test_results
    DROP COLUMN IF EXISTS threshold_evaluation;

ALTER TABLE test_configurations
    DROP COLUMN IF EXISTS thresholds;
