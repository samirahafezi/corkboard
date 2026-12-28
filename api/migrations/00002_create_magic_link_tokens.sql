-- +goose Up
-- A sign-in link holds a random token. Only its SHA-256 hash is stored, so
-- reading this table can't be used to sign in as anyone. A token works once,
-- and only until it expires.
CREATE TABLE magic_link_tokens (
    -- Every lookup is by hash, so it is the primary key. The length check
    -- ensures a 32-byte SHA-256 hash is stored, never the token itself.
    token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    -- Deleting a user deletes their sign-in links.
    user_id    bigint NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    -- Set when the link is used. A used link can't be used again.
    used_at    timestamptz
);

-- Speeds up the cascade when a user is deleted, and counting a user's
-- recent links for rate limiting.
CREATE INDEX magic_link_tokens_user_id_idx ON magic_link_tokens (user_id);

-- +goose Down
DROP TABLE magic_link_tokens;
