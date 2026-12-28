-- The key another app of the owner's reads their summary with: spending per
-- day, what they set aside per month and their net worth, and nothing else
-- (ADR-0006).
--
-- Like a shortcut's key (00014), only its hash is stored and the owner sees
-- its last four characters. It belongs to one user, whose totals are the only
-- ones it reads, and replacing it revokes the one before, so a user has at
-- most one that works.

-- +goose Up
CREATE TABLE service_keys (
    id           UUID        PRIMARY KEY,
    user_id      UUID        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    key_hash     TEXT        NOT NULL UNIQUE,
    hint         TEXT        NOT NULL CHECK (char_length(hint) = 4),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ
);
CREATE UNIQUE INDEX service_keys_one_live_idx ON service_keys (user_id) WHERE revoked_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS service_keys;
