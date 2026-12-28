package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ServiceKey is the key another app of the owner's reads their summary with,
// and nothing else (ADR-0006). Only its hash is stored, for the reason only a
// capture key's is. The owner sees its last four characters, never the key
// again.
type ServiceKey struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	Hint       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

const serviceKeyColumns = `id, user_id, hint, created_at, last_used_at`

// CreateServiceKey stores a new key for the user, revoking the one they had:
// a user has at most one that works. It runs two statements and belongs in the
// caller's transaction, under the user's lock.
func (q *Queries) CreateServiceKey(ctx context.Context, userID uuid.UUID, hash, hint string) (ServiceKey, error) {
	if err := q.RevokeServiceKey(ctx, userID); err != nil {
		return ServiceKey{}, err
	}
	k, err := scanServiceKey(q.q.QueryRow(ctx, `
		INSERT INTO service_keys (id, user_id, key_hash, hint) VALUES ($1, $2, $3, $4)
		RETURNING `+serviceKeyColumns, uuid.New(), userID, hash, hint))
	return k, wrap("store.CreateServiceKey", err)
}

// UseServiceKey looks up the live key with this hash and records that it was
// used, in one statement, so a key revoked a moment before is never let
// through. A revoked key is ErrNotFound, like one that never existed. It is
// the one lookup not scoped to a user, because the key says which user it is.
func (q *Queries) UseServiceKey(ctx context.Context, hash string, now time.Time) (ServiceKey, error) {
	k, err := scanServiceKey(q.q.QueryRow(ctx, `
		UPDATE service_keys SET last_used_at = $2 WHERE key_hash = $1 AND revoked_at IS NULL
		RETURNING `+serviceKeyColumns, hash, now))
	return k, wrap("store.UseServiceKey", err)
}

// ServiceKeyByUser returns the user's live key, or ErrNotFound when they have
// none. The hash is never read.
func (q *Queries) ServiceKeyByUser(ctx context.Context, userID uuid.UUID) (ServiceKey, error) {
	k, err := scanServiceKey(q.q.QueryRow(ctx, `SELECT `+serviceKeyColumns+` FROM service_keys
		WHERE user_id = $1 AND revoked_at IS NULL`, userID))
	return k, wrap("store.ServiceKeyByUser", err)
}

// RevokeServiceKey shuts off the user's key. Idempotent and silent about
// whether there was one, like RevokeCaptureKey.
func (q *Queries) RevokeServiceKey(ctx context.Context, userID uuid.UUID) error {
	_, err := q.q.Exec(ctx, `UPDATE service_keys SET revoked_at = now()
		WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return wrap("store.RevokeServiceKey", err)
}

func scanServiceKey(s scanner) (ServiceKey, error) {
	var k ServiceKey
	err := s.Scan(&k.ID, &k.UserID, &k.Hint, &k.CreatedAt, &k.LastUsedAt)
	return k, err
}
