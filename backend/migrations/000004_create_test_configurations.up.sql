CREATE TABLE IF NOT EXISTS test_configurations (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    target_url TEXT NOT NULL,
    http_method TEXT NOT NULL CHECK (http_method IN ('GET', 'POST', 'PUT', 'PATCH', 'DELETE')),
    virtual_users INTEGER NOT NULL CHECK (virtual_users >= 1),
    duration_seconds INTEGER NOT NULL CHECK (duration_seconds >= 1),
    timeout_seconds INTEGER NOT NULL CHECK (timeout_seconds >= 1),
    headers_redacted JSONB NOT NULL DEFAULT '{}'::jsonb,
    auth_type TEXT NOT NULL DEFAULT 'none' CHECK (auth_type IN ('none', 'bearer', 'api_key', 'basic')),
    auth_metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    request_body TEXT NOT NULL DEFAULT '',
    encrypted_secrets TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_test_configurations_user_id ON test_configurations (user_id);
