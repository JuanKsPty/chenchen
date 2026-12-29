-- Money the owner lent, and what was given back (ADR-0008). A printed line the
-- owner marks as a loan has user_kind 'loan', which is neither spending nor
-- income, so every report leaves it out; loans says who it was with. The
-- line itself, and so the balance, does not change.
--
-- A new enum value cannot be used in the transaction that adds it, so nothing
-- here names it but as text.

-- +goose Up
ALTER TYPE entry_kind ADD VALUE IF NOT EXISTS 'loan';

CREATE TABLE loans (
    entry_id   UUID        PRIMARY KEY,
    user_id    UUID        NOT NULL,
    person     TEXT        NOT NULL CHECK (char_length(person) BETWEEN 1 AND 60),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    FOREIGN KEY (entry_id, user_id) REFERENCES entries (id, user_id) ON DELETE CASCADE
);
CREATE INDEX loans_user_idx ON loans (user_id);

-- +goose Down
-- The lines go back to what their importer said. PostgreSQL cannot drop an
-- enum value, so 'loan' stays, unused.
UPDATE entries SET user_kind = NULL WHERE user_kind::text = 'loan';
DROP TABLE IF EXISTS loans;
