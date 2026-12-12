CREATE TABLE IF NOT EXISTS test_schedules (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    test_config_id UUID NOT NULL REFERENCES test_configurations(id) ON DELETE CASCADE,
    schedule_type TEXT NOT NULL CHECK (schedule_type IN ('ONCE', 'DAILY', 'WEEKLY', 'MONTHLY')),
    start_at TIMESTAMPTZ NOT NULL,
    local_time TIME NOT NULL,
    time_zone TEXT NOT NULL,
    weekdays SMALLINT[] NOT NULL DEFAULT '{}',
    end_date DATE NULL,
    next_execution_at TIMESTAMPTZ NULL,
    claimed_until TIMESTAMPTZ NULL,
    last_execution_at TIMESTAMPTZ NULL,
    status TEXT NOT NULL CHECK (status IN ('ENABLED', 'PAUSED', 'COMPLETED', 'DELETED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_test_schedules_due
    ON test_schedules (next_execution_at, id)
    WHERE status = 'ENABLED';
CREATE INDEX IF NOT EXISTS idx_test_schedules_user_created
    ON test_schedules (user_id, created_at DESC)
    WHERE status <> 'DELETED';

CREATE TABLE IF NOT EXISTS test_schedule_executions (
    id UUID PRIMARY KEY,
    schedule_id UUID NOT NULL REFERENCES test_schedules(id) ON DELETE CASCADE,
    job_id UUID NULL REFERENCES test_jobs(id) ON DELETE SET NULL,
    scheduled_for TIMESTAMPTZ NOT NULL,
    actual_execution_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status TEXT NOT NULL,
    failure_reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_test_schedule_execution_due UNIQUE (schedule_id, scheduled_for)
);

CREATE INDEX IF NOT EXISTS idx_test_schedule_executions_schedule_time
    ON test_schedule_executions (schedule_id, scheduled_for DESC);
