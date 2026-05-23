CREATE TABLE IF NOT EXISTS account_deletion_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    status VARCHAR(32) NOT NULL DEFAULT 'scheduled',
    scheduled_at TIMESTAMP WITH TIME ZONE NOT NULL,
    requested_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL,
    purge_requested_at TIMESTAMP WITH TIME ZONE,
    finalized_at TIMESTAMP WITH TIME ZONE,
    last_error TEXT,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL,
    CONSTRAINT check_account_deletion_job_status CHECK (
        status IN ('scheduled', 'cancelled', 'purge_requested', 'running', 'completed', 'failed')
    )
);

CREATE INDEX IF NOT EXISTS idx_account_deletion_jobs_status_scheduled
    ON account_deletion_jobs(status, scheduled_at);

CREATE TABLE IF NOT EXISTS account_deletion_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    deletion_job_id UUID NOT NULL REFERENCES account_deletion_jobs(id) ON DELETE CASCADE,
    service_name VARCHAR(64) NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    attempts INTEGER DEFAULT 0 NOT NULL,
    last_attempt_at TIMESTAMP WITH TIME ZONE,
    completed_at TIMESTAMP WITH TIME ZONE,
    last_error TEXT,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP NOT NULL,
    CONSTRAINT check_account_deletion_task_status CHECK (
        status IN ('pending', 'running', 'completed', 'failed', 'cancelled')
    ),
    CONSTRAINT account_deletion_tasks_unique_service UNIQUE (deletion_job_id, service_name)
);

CREATE INDEX IF NOT EXISTS idx_account_deletion_tasks_status
    ON account_deletion_tasks(status, service_name);
