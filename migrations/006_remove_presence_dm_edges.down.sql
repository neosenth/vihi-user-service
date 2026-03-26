CREATE TABLE IF NOT EXISTS user_presence_dm_edges (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    peer_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, peer_user_id),
    CHECK (user_id <> peer_user_id)
);

CREATE INDEX IF NOT EXISTS idx_user_presence_dm_edges_peer_user_id
    ON user_presence_dm_edges (peer_user_id);
