package store

import (
	"context"

	"github.com/google/uuid"
)

// SaveLoan says who a printed line of the user's was lent to, or came back
// from, replacing what it said before. The line's user_kind is set apart
// (SetEntryUserKind), in the same transaction.
func (q *Queries) SaveLoan(ctx context.Context, userID, entryID uuid.UUID, person string) error {
	_, err := q.q.Exec(ctx, `INSERT INTO loans (entry_id, user_id, person) VALUES ($1, $2, $3)
		ON CONFLICT (entry_id) DO UPDATE SET person = EXCLUDED.person`, entryID, userID, person)
	return wrap("store.SaveLoan", err)
}

// DeleteLoan forgets who a line was lent to. A line with no loan is not an
// error.
func (q *Queries) DeleteLoan(ctx context.Context, userID, entryID uuid.UUID) error {
	_, err := q.q.Exec(ctx, `DELETE FROM loans WHERE entry_id = $1 AND user_id = $2`, entryID, userID)
	return wrap("store.DeleteLoan", err)
}

// LoanPeople says who each of the given lines was lent to, keyed by line. A
// line that is not a loan now is absent, and so is any that is not the user's.
func (q *Queries) LoanPeople(ctx context.Context, userID uuid.UUID, entryIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(entryIDs) == 0 {
		return out, nil
	}
	rows, err := q.q.Query(ctx, `SELECT l.entry_id, l.person FROM loans l
		JOIN entries e ON e.id = l.entry_id AND e.user_id = l.user_id
		WHERE l.user_id = $1 AND l.entry_id = ANY($2) AND e.user_kind = 'loan'`, userID, entryIDs)
	if err != nil {
		return nil, wrap("store.LoanPeople", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id     uuid.UUID
			person string
		)
		if err := rows.Scan(&id, &person); err != nil {
			return nil, wrap("store.LoanPeople", err)
		}
		out[id] = person
	}
	return out, wrap("store.LoanPeople", rows.Err())
}
