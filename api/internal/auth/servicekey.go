package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// ErrServiceKeyInvalid covers every way a service key can fail: none sent, not
// one at all, one never issued, or one revoked. None is told apart, and none
// ever carries the key into an error or a log.
var ErrServiceKeyInvalid = errors.New("auth: service key is invalid")

// ServiceKeys makes and checks the key another app of the owner's reads their
// summary with (ADR-0006).
type ServiceKeys struct {
	db  *store.DB
	now func() time.Time
}

func NewServiceKeys(db *store.DB) *ServiceKeys { return &ServiceKeys{db: db, now: time.Now} }

// Authenticate reads an Authorization header, "Bearer chns_…", and returns the
// one user whose summary the key reads. Anything not shaped like a service key
// is refused before the database is asked.
//
// The user is handed to the one handler that takes these keys and never put in
// the request's context, for the reason CaptureScope is not: nothing that reads
// identity.FromContext can see it, so a key reaches no other endpoint.
func (k *ServiceKeys) Authenticate(ctx context.Context, header string) (uuid.UUID, error) {
	scheme, key, _ := strings.Cut(header, " ")
	key = strings.TrimSpace(key)
	if !strings.EqualFold(scheme, "Bearer") || !looksLikePrefixedToken(key, ServiceKeyPrefix) {
		return uuid.Nil, ErrServiceKeyInvalid
	}
	found, err := k.db.Q().UseServiceKey(ctx, HashServiceKey(key), k.now())
	if errors.Is(err, store.ErrNotFound) {
		return uuid.Nil, ErrServiceKeyInvalid
	}
	if err != nil {
		return uuid.Nil, err
	}
	return found.UserID, nil
}

// Create makes the user's service key, revoking the one they had in the same
// transaction. The key itself is returned this once and never stored.
func (k *ServiceKeys) Create(ctx context.Context, userID uuid.UUID) (key string, made store.ServiceKey, err error) {
	key, hash, err := NewServiceKey()
	if err != nil {
		return "", store.ServiceKey{}, err
	}
	err = k.db.InTx(ctx, func(q *store.Queries) error {
		if err := q.LockUser(ctx, userID); err != nil {
			return err
		}
		made, err = q.CreateServiceKey(ctx, userID, hash, key[len(key)-4:])
		return err
	})
	if err != nil {
		return "", store.ServiceKey{}, err
	}
	return key, made, nil
}

// Current is the user's live key, never the key itself. ok is false when they
// have none.
func (k *ServiceKeys) Current(ctx context.Context, userID uuid.UUID) (key store.ServiceKey, ok bool, err error) {
	key, err = k.db.Q().ServiceKeyByUser(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.ServiceKey{}, false, nil
	}
	return key, err == nil, err
}

// Revoke shuts off the user's key at once, if they have one.
func (k *ServiceKeys) Revoke(ctx context.Context, userID uuid.UUID) error {
	return k.db.InTx(ctx, func(q *store.Queries) error {
		if err := q.LockUser(ctx, userID); err != nil {
			return err
		}
		return q.RevokeServiceKey(ctx, userID)
	})
}
