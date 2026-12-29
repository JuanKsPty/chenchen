package movements_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/categories"
	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/movements"
	"github.com/JuanKsPty/chenchen/api/internal/reports"
	"github.com/JuanKsPty/chenchen/api/internal/store"
	"github.com/JuanKsPty/chenchen/api/internal/storetest"
)

type fixture struct {
	db       *store.DB
	svc      *movements.Service
	reports  *reports.Service
	user     uuid.UUID
	account  uuid.UUID
	stranger uuid.UUID
}

var day = civil.Date{Year: 2026, Month: time.November, Day: 10}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db := storetest.New(t)
	cats := categories.NewService(db)
	f := fixture{db: db, svc: movements.NewService(db, cats), reports: reports.NewService(db)}
	ctx := context.Background()
	for i, to := range []*uuid.UUID{&f.user, &f.stranger} {
		u, err := db.Q().CreateUser(ctx, store.User{ID: uuid.New(), Email: []string{"a@example.com", "b@example.com"}[i],
			PasswordHash: "x", FullName: "Persona De Prueba"})
		if err != nil {
			t.Fatal(err)
		}
		*to = u.ID
	}
	a, _, err := db.Q().EnsureAccount(ctx, store.Account{ID: uuid.New(), UserID: f.user, Class: "asset", Type: "checking",
		Institution: "banco_general", ExternalNumber: "0001", Currency: "USD", DisplayName: "Cuenta"})
	if err != nil {
		t.Fatal(err)
	}
	f.account = a.ID
	return f
}

func (f fixture) line(t *testing.T, amount money.Cents, kind, text string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	ok, err := f.db.Q().InsertEntryIfNew(context.Background(), store.Entry{ID: id, UserID: f.user, AccountID: f.account,
		BookedOn: day, Amount: amount, Kind: kind, Description: text, DedupKey: id.String()})
	if err != nil || !ok {
		t.Fatalf("InsertEntryIfNew = %v, %v", ok, err)
	}
	return id
}

func (f fixture) lend(t *testing.T, id uuid.UUID, person string) store.Entry {
	t.Helper()
	e, err := f.svc.SetLoan(context.Background(), f.user, id, person)
	if err != nil {
		t.Fatalf("SetLoan(%q) = %v", person, err)
	}
	return e
}

// spent is what Gastos adds up on day.
func (f fixture) spent(t *testing.T) money.Cents {
	t.Helper()
	list, err := f.reports.Spending(context.Background(), f.user, day, day, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sum money.Cents
	for _, r := range list {
		sum += r.Total
	}
	return sum
}

func TestALoanIsNotSpendingAndSaysWhoOwesIt(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	lent := f.line(t, -15000, store.KindExpense, "TRANSFERENCIA A PERSONA UNO")
	again := f.line(t, -2000, store.KindExpense, "YAPPY A PERSONA UNO")
	back := f.line(t, 5000, store.KindIncome, "YAPPY DE PERSONA UNO")
	other := f.line(t, -1000, store.KindExpense, "YAPPY A PERSONA DOS")
	f.line(t, -700, store.KindExpense, "PAN")

	if e := f.lend(t, lent, "  Tía   Ana "); e.LoanPerson != "Tía Ana" || e.EffectiveKind() != store.KindLoan || e.Amount != -15000 {
		t.Errorf("the loan = %+v", e)
	}
	// The same person written another way is the same person.
	if e := f.lend(t, again, "tia ana"); e.LoanPerson != "Tía Ana" {
		t.Errorf("the second loan is with %q", e.LoanPerson)
	}
	f.lend(t, back, "TÍA ANA")
	f.lend(t, other, "Beto")
	if got := f.spent(t); got != 700 {
		t.Errorf("spending = %s, want only the bread", got)
	}
	in, err := f.reports.Income(ctx, f.user, day, day, nil)
	if err != nil || len(in) != 0 {
		t.Errorf("income = %+v, %v; want none", in, err)
	}

	loans, err := f.svc.Loans(ctx, f.user)
	if err != nil || len(loans) != 2 {
		t.Fatalf("Loans = %+v, %v", loans, err)
	}
	if l := loans[0]; l.Person != "Tía Ana" || l.Lent != 17000 || l.Returned != 5000 || l.Owed != 12000 || len(l.Movements) != 3 {
		t.Errorf("the first loan = %+v", l)
	}
	if l := loans[1]; l.Person != "Beto" || l.Owed != 1000 {
		t.Errorf("the second loan = %+v", l)
	}
	page, err := f.svc.List(ctx, f.user, movements.Query{Kinds: []string{store.KindLoan}})
	if err != nil || len(page.Entries) != 4 {
		t.Fatalf("List = %+v, %v", page, err)
	}
	for _, e := range page.Entries {
		if e.LoanPerson == "" {
			t.Errorf("%s does not say who it is with", e.Description)
		}
	}

	// Undone, it is spending again and nobody owes it.
	if e := f.lend(t, lent, " "); e.LoanPerson != "" || e.UserKind != nil {
		t.Errorf("undone = %+v", e)
	}
	if got := f.spent(t); got != 15700 {
		t.Errorf("spending after undoing = %s", got)
	}
}

func TestUndoingALoanKeepsWhatItsCategorySays(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	salary := uuid.New()
	if err := f.db.Exec(ctx, `INSERT INTO categories (id, user_id, name, kind) VALUES ($1, $2, 'Ventas', 'income')`,
		salary, f.user); err != nil {
		t.Fatal(err)
	}
	id := f.line(t, 3000, store.KindRefund, "YAPPY DE PERSONA UNO")
	if e, err := f.svc.SetCategory(ctx, f.user, id, &salary, "user"); err != nil || e.EffectiveKind() != store.KindIncome {
		t.Fatalf("SetCategory = %+v, %v", e, err)
	}
	f.lend(t, id, "Ana")
	if e := f.lend(t, id, ""); e.EffectiveKind() != store.KindIncome {
		t.Errorf("undone it is %s, want income as its category says", e.EffectiveKind())
	}
}

func TestALoanAndATransferExcludeEachOther(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.line(t, -3000, store.KindExpense, "YAPPY A PERSONA UNO")
	f.lend(t, id, "Ana")
	e, err := f.svc.SetTransfer(ctx, f.user, id, true)
	if err != nil || e.EffectiveKind() != store.KindTransfer || e.LoanPerson != "" {
		t.Errorf("as a transfer = %+v, %v", e, err)
	}
	if n := storetest.Count(t, f.db, "loans"); n != 0 {
		t.Errorf("%d loans left", n)
	}
	// Clearing a loan that is not one leaves the transfer alone.
	if e := f.lend(t, id, ""); e.EffectiveKind() != store.KindTransfer {
		t.Errorf("clearing no loan made it %s", e.EffectiveKind())
	}
}

func TestWhatCannotBeALoan(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.line(t, -3000, store.KindExpense, "YAPPY A PERSONA UNO")
	trade := f.line(t, -3000, store.KindTrade, "COMPRA")
	long := make([]rune, 61)
	for i := range long {
		long[i] = 'ñ'
	}
	for name, tt := range map[string]struct {
		user, id uuid.UUID
		person   string
		want     error
	}{
		"a trade":             {f.user, trade, "Ana", movements.ErrCannotBeLoan},
		"a name too long":     {f.user, id, string(long), movements.ErrPersonInvalid},
		"someone else's line": {f.stranger, id, "Ana", movements.ErrNotFound},
		"no such line":        {f.user, uuid.New(), "Ana", movements.ErrNotFound},
	} {
		if _, err := f.svc.SetLoan(ctx, tt.user, tt.id, tt.person); !errors.Is(err, tt.want) {
			t.Errorf("%s = %v, want %v", name, err, tt.want)
		}
	}
	if loans, err := f.svc.Loans(ctx, f.stranger); err != nil || len(loans) != 0 {
		t.Errorf("the stranger's loans = %+v, %v", loans, err)
	}
}
