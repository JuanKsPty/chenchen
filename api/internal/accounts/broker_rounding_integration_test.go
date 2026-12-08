package accounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// brokerStates records the cash IBKR stated for an account on a day.
func (f fixture) brokerStates(t *testing.T, accountID uuid.UUID, asOf civil.Date, cash money.Cents) {
	t.Helper()
	if err := f.db.Q().CreateCheckpoint(context.Background(), store.Checkpoint{ID: uuid.New(), UserID: f.user,
		AccountID: accountID, AsOf: asOf, Balance: cash, Source: store.SourceBroker}); err != nil {
		t.Fatalf("CreateCheckpoint(%s): %v", asOf, err)
	}
}

// IBKR keeps cash in fractions of a cent. A dividend of 1.05629 taxed 0.31689
// and reinvested for 0.73686 arrives as +1.06, −0.32 and −0.74: the lines say
// the cash did not move, while IBKR's own cash rounded up a cent.
func TestABrokersCentOfRoundingStillMatches(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	brokerage := f.account(t, f.user, "brokerage", "U0001")
	dec := func(d int) civil.Date { return day(2026, time.December, d) }

	f.brokerStates(t, brokerage.ID, dec(2), 38)
	f.line(t, brokerage, dec(4), 106)
	f.line(t, brokerage, dec(4), -32)
	f.line(t, brokerage, dec(7), -74)
	f.brokerStates(t, brokerage.ID, dec(7), 39)

	got, err := f.svc.Get(ctx, f.user, brokerage.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Drift == nil || got.Drift.Difference() != 1 || !got.Drift.Matches() {
		t.Fatalf("Drift = %+v; want a difference of 0.01 that matches", got.Drift)
	}
	rec, err := f.svc.Reconcile(ctx, f.user, brokerage.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.Checks {
		if !c.Matches() {
			t.Errorf("check on %s: difference %s does not match", c.Checkpoint.AsOf, c.Difference())
		}
	}

	// Two cents is no longer rounding: something is missing.
	f.brokerStates(t, brokerage.ID, dec(8), 40)
	got, err = f.svc.Get(ctx, f.user, brokerage.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Drift == nil || got.Drift.Difference() != 2 || got.Drift.Matches() {
		t.Fatalf("Drift = %+v; want a difference of 0.02 that does not match", got.Drift)
	}
}

// A balance a bank printed, or the owner typed, has no fractions of a cent: a
// cent off is a cent off.
func TestABanksCentOffDoesNotMatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	checking := f.account(t, f.user, "checking", "100")
	f.stated(t, checking.ID, day(2026, time.December, 1), 1000)
	f.line(t, checking, day(2026, time.December, 3), -250)
	f.stated(t, checking.ID, day(2026, time.December, 5), 751)

	got, err := f.svc.Get(ctx, f.user, checking.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Drift == nil || got.Drift.Difference() != 1 || got.Drift.Matches() {
		t.Fatalf("Drift = %+v; want a difference of 0.01 that does not match", got.Drift)
	}
}
