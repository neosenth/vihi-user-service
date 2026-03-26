CREATE TABLE support_tickets (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title VARCHAR(200) NOT NULL,
    description TEXT NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'open',
    app_version VARCHAR(50),
    platform VARCHAR(20),
    locale VARCHAR(20),
    entry_point VARCHAR(100),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE support_ticket_attachments (
    id UUID PRIMARY KEY,
    ticket_id UUID NOT NULL REFERENCES support_tickets(id) ON DELETE CASCADE,
    sort_order INT NOT NULL,
    media_url TEXT NOT NULL,
    media_kind VARCHAR(10) NOT NULL,
    content_type VARCHAR(100) NOT NULL,
    original_filename VARCHAR(255) NOT NULL,
    file_size BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_support_tickets_user_created_at
    ON support_tickets (user_id, created_at DESC);

CREATE INDEX idx_support_tickets_status_created_at
    ON support_tickets (status, created_at DESC);

CREATE INDEX idx_support_ticket_attachments_ticket_sort
    ON support_ticket_attachments (ticket_id, sort_order);
