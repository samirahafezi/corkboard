-- +goose Up
-- A session starts when a sign-in link is used. The browser holds a random
-- session token in a cookie, and only its SHA-256 hash is stored here, so
-- reading this table can't be used to take over a session.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    -- Deleting a user ends their sessions.
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

-- Speeds up the cascade when a user is deleted.
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- +goose Down
DROP TABLE sessions;
