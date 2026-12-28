-- name: CreateMagicLinkToken :exec
-- The caller computes expires_at from the app clock. See DECISIONS.md.
INSERT INTO magic_link_tokens (token_hash, user_id, expires_at)
VALUES ($1, $2, $3);

-- name: UseMagicLinkToken :one
-- Marks a token as used and returns its user's ID. It returns no rows if the
-- token is unknown, already used, or expired, without saying which, so the
-- API can't reveal anything about a token.
--
-- A single UPDATE makes this safe when requests arrive together: Postgres
-- locks the row, and the second request rechecks used_at after the first
-- commits, so only one of them succeeds.
--
-- The ::timestamptz casts tell sqlc that now is a plain, non-null time.
-- Without them, sqlc infers its type from used_at, which can be null.
UPDATE magic_link_tokens
SET used_at = sqlc.arg(now)::timestamptz
WHERE token_hash = sqlc.arg(token_hash)
  AND used_at IS NULL
  AND expires_at > sqlc.arg(now)::timestamptz
RETURNING user_id;

-- name: CountActiveMagicLinkTokens :one
-- Counts a user's links that haven't expired, used or not, to limit how many
-- emails one address can be sent.
SELECT count(*)
FROM magic_link_tokens
WHERE user_id = sqlc.arg(user_id)
  AND expires_at > sqlc.arg(now)::timestamptz;
