package movements

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/categories"
	"github.com/JuanKsPty/chenchen/api/internal/httpx"
	"github.com/JuanKsPty/chenchen/api/internal/identity"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// maxPersonRunes is the longest name a loan takes.
const maxPersonRunes = 60

var (
	// ErrCannotBeLoan means the movement is a noted purchase or a trade: only
	// a printed line of money in or out can be a loan (ADR-0008).
	ErrCannotBeLoan = errors.New("movements: this movement cannot be a loan")
	// ErrPersonInvalid means the name is empty, too long, or not one line.
	ErrPersonInvalid = errors.New("movements: the person's name is not valid")
)

// Loan is what the owner lent one person and what came back.
type Loan struct {
	Person string
	// Lent and Returned are positive. Owed is their difference: negative
	// when more came back than was lent.
	Lent, Returned, Owed money.Cents
	// Movements are the lines, newest first.
	Movements []store.Entry
}

// Loans lists the user's loans by person, who owes the most first. One that
// is settled stays, with Owed zero.
func (s *Service) Loans(ctx context.Context, userID uuid.UUID) ([]Loan, error) {
	var entries []store.Entry
	err := s.db.Q().EachEntry(ctx, store.EntryFilter{UserID: userID, Kinds: []string{store.KindLoan}},
		func(e store.Entry) error {
			entries = append(entries, e)
			return nil
		})
	if err != nil {
		return nil, err
	}
	if err := s.fillLoans(ctx, userID, entries); err != nil {
		return nil, err
	}
	slices.Reverse(entries)
	at := map[string]int{}
	var out []Loan
	for _, e := range entries {
		key := store.FoldRuleText(e.LoanPerson)
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, Loan{Person: e.LoanPerson})
		}
		l := &out[i]
		if e.Amount < 0 {
			l.Lent -= e.Amount
		} else {
			l.Returned += e.Amount
		}
		l.Owed = l.Lent - l.Returned
		l.Movements = append(l.Movements, e)
	}
	slices.SortStableFunc(out, func(a, b Loan) int { return cmp.Compare(b.Owed, a.Owed) })
	return out, nil
}

// SetLoan says a printed line is money lent to person, or, for money in, given
// back by them: neither spending nor income. An empty person undoes it, and
// the line counts again as its importer and its category say; on a line that
// is not a loan that changes nothing.
//
// A name the owner already used, whatever its case or accents, keeps the
// spelling it had, so one person is never two.
func (s *Service) SetLoan(ctx context.Context, userID, id uuid.UUID, person string) (store.Entry, error) {
	person = strings.Join(strings.Fields(person), " ")
	if utf8.RuneCountInString(person) > maxPersonRunes || strings.ContainsFunc(person, unicode.IsControl) {
		return store.Entry{}, ErrPersonInvalid
	}
	e, err := s.Get(ctx, userID, id)
	if err != nil {
		return store.Entry{}, err
	}
	if person == "" {
		return s.clearLoan(ctx, userID, e)
	}
	if e.Origin == store.OriginCapture || e.Kind == store.KindTrade {
		return store.Entry{}, ErrCannotBeLoan
	}
	known, err := s.Loans(ctx, userID)
	if err != nil {
		return store.Entry{}, err
	}
	for _, l := range known {
		// Correcting the spelling of the only line someone has must be possible.
		alone := len(l.Movements) == 1 && l.Movements[0].ID == id
		if !alone && store.FoldRuleText(l.Person) == store.FoldRuleText(person) {
			person = l.Person
		}
	}
	err = s.db.InTx(ctx, func(q *store.Queries) error {
		kind := store.KindLoan
		if err := q.SetEntryUserKind(ctx, userID, id, &kind); err != nil {
			return err
		}
		return q.SaveLoan(ctx, userID, id, person)
	})
	if err != nil {
		return store.Entry{}, notFound(err)
	}
	return s.Get(ctx, userID, id)
}

func (s *Service) clearLoan(ctx context.Context, userID uuid.UUID, e store.Entry) (store.Entry, error) {
	if e.EffectiveKind() != store.KindLoan {
		return e, nil
	}
	// Without the loan it is what its importer said, unless its category
	// says otherwise, as when the category was chosen.
	e.UserKind = nil
	var chosen categories.Category
	if e.CategoryID != nil {
		var err error
		if chosen, err = s.categories.Get(ctx, userID, *e.CategoryID); err != nil {
			return store.Entry{}, err
		}
	}
	kind, _ := moneyInKind(e, chosen, e.CategoryID != nil)
	err := s.db.InTx(ctx, func(q *store.Queries) error {
		if err := q.SetEntryUserKind(ctx, userID, e.ID, kind); err != nil {
			return err
		}
		return q.DeleteLoan(ctx, userID, e.ID)
	})
	if err != nil {
		return store.Entry{}, notFound(err)
	}
	return s.Get(ctx, userID, e.ID)
}

// fillLoans sets, on each line that is a loan, who it is with.
func (s *Service) fillLoans(ctx context.Context, userID uuid.UUID, entries []store.Entry) error {
	var lines []uuid.UUID
	for _, e := range entries {
		if e.EffectiveKind() == store.KindLoan {
			lines = append(lines, e.ID)
		}
	}
	people, err := s.db.Q().LoanPeople(ctx, userID, lines)
	if err != nil {
		return err
	}
	for i := range entries {
		entries[i].LoanPerson = people[entries[i].ID]
	}
	return nil
}

// LoanView is one person's loans on the wire. Owed is negative when more came
// back than was lent.
type LoanView struct {
	Person    string       `json:"person"`
	Lent      money.Amount `json:"lent"`
	Returned  money.Amount `json:"returned"`
	Owed      money.Amount `json:"owed"`
	Movements []View       `json:"movements"`
}

// Loans serves GET /api/loans.
func (h *Handler) Loans(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Loans(r.Context(), identity.MustFromContext(r.Context()))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	out := struct {
		Loans []LoanView `json:"loans"`
	}{Loans: make([]LoanView, 0, len(list))}
	for _, l := range list {
		out.Loans = append(out.Loans, LoanView{Person: l.Person, Lent: l.Lent.Amount(), Returned: l.Returned.Amount(),
			Owed: l.Owed.Amount(), Movements: NewViews(l.Movements)})
	}
	httpx.JSON(w, r, http.StatusOK, out)
}
