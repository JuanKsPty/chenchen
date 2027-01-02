package summary_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/accounts"
	"github.com/JuanKsPty/chenchen/api/internal/auth"
	"github.com/JuanKsPty/chenchen/api/internal/captures"
	"github.com/JuanKsPty/chenchen/api/internal/categories"
	"github.com/JuanKsPty/chenchen/api/internal/chat"
	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/config"
	"github.com/JuanKsPty/chenchen/api/internal/httpx"
	"github.com/JuanKsPty/chenchen/api/internal/imports"
	"github.com/JuanKsPty/chenchen/api/internal/investments"
	"github.com/JuanKsPty/chenchen/api/internal/mcpserver"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/movements"
	"github.com/JuanKsPty/chenchen/api/internal/plan"
	"github.com/JuanKsPty/chenchen/api/internal/proposals"
	"github.com/JuanKsPty/chenchen/api/internal/reports"
	"github.com/JuanKsPty/chenchen/api/internal/rules"
	"github.com/JuanKsPty/chenchen/api/internal/server"
	"github.com/JuanKsPty/chenchen/api/internal/store"
	"github.com/JuanKsPty/chenchen/api/internal/storetest"
	"github.com/JuanKsPty/chenchen/api/internal/summary"
	"github.com/JuanKsPty/chenchen/api/internal/transfers"
)

const empty = `{"days":[],"months":[],"plan":null,"payments":[],"categories":[],"net_worth":null}`

func TestADayNoStatementCoversIsLeftOutAndAQuietOneIsZero(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	bank, card := r.account(t, r.user, "checking"), r.account(t, r.user, "credit_card")

	r.statement(t, bank, "bac_account", nov(2), nov(6))
	r.statement(t, card, "bg_card", nov(5), nov(7))
	r.line(t, bank, nov(3), -1250, store.KindExpense)
	r.line(t, bank, nov(3), -25, store.KindFee)
	r.line(t, bank, nov(4), 90000, store.KindIncome)
	// Paying the card is not spending twice.
	r.line(t, bank, nov(6), -5000, store.KindTransfer)
	r.line(t, card, nov(6), 5000, store.KindTransfer)
	r.line(t, card, nov(6), -999, store.KindExpense)
	// A refund alone makes the day negative, as in Gastos.
	r.line(t, card, nov(7), 300, store.KindRefund)
	// A line past every statement, and a card's PDF, cover nothing.
	r.line(t, card, nov(9), -700, store.KindExpense)
	r.statement(t, card, "bg_card_statement", nov(10), nov(10))

	got := r.get(t, key, "2026-11-01", "2026-11-22")
	want := []day{{"2026-11-02", "0.00", "0.00"}, {"2026-11-03", "12.75", "0.00"}, {"2026-11-04", "0.00", "0.00"},
		{"2026-11-05", "0.00", "0.00"}, {"2026-11-06", "9.99", "0.00"}, {"2026-11-07", "-3.00", "0.00"}}
	if !slices.Equal(got.Days, want) {
		t.Errorf("days = %v, want %v", got.Days, want)
	}

	// Both ends of the range are in it.
	got = r.get(t, key, "2026-11-03", "2026-11-06")
	if !slices.Equal(got.Days, want[1:5]) {
		t.Errorf("days from the 3rd to the 6th = %v, want %v", got.Days, want[1:5])
	}
}

// Pending purchases count exactly when Gastos counts them, on the days some
// statement covers.
func TestANotedPurchaseCountsAsGastosCountsIt(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	bank, card := r.account(t, r.user, "checking"), r.account(t, r.user, "credit_card")
	r.statement(t, bank, "bac_account", nov(1), nov(10))
	r.capture(t, card, nov(8), -450)
	r.capture(t, card, nov(15), -800)

	spent := func() string {
		t.Helper()
		for _, d := range r.get(t, key, "2026-11-01", "2026-11-22").Days {
			switch d.Day {
			case "2026-11-08":
				return d.Spend.String()
			case "2026-11-15":
				t.Error("a day only a noted purchase speaks of was sent")
			}
		}
		return "missing"
	}
	if got := spent(); got != "4.50" {
		t.Errorf("pending = %s, want 4.50", got)
	}
	// Its line arrives: the line counts, and not both.
	r.line(t, card, nov(9), -450, store.KindExpense)
	if got := spent(); got != "0.00" {
		t.Errorf("on the noted day once printed = %s, want 0.00", got)
	}
	totals, err := reports.NewService(r.db).Spending(context.Background(), r.user, nov(1), nov(10), nil)
	if err != nil {
		t.Fatal(err)
	}
	var gastos, sent money.Cents
	for _, c := range totals {
		gastos += c.Total
	}
	for _, d := range r.get(t, key, "2026-11-01", "2026-11-10").Days {
		c, err := money.Parse(d.Spend.String())
		if err != nil {
			t.Fatal(err)
		}
		sent += c
	}
	if gastos != sent || sent != 450 {
		t.Errorf("sent %s, Gastos says %s, want 4.50", sent, gastos)
	}
}

// What someone else pays is in the day's spending, and said apart.
func TestADaySaysHowMuchSomeoneElsePays(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	bank := r.account(t, r.user, "checking")
	fathers, err := r.db.Q().CreateHandCard(context.Background(), r.user, uuid.New(), "Tarjeta de papá", "4321")
	if err != nil {
		t.Fatal(err)
	}
	r.statement(t, bank, "bac_account", nov(3), nov(3))
	r.line(t, bank, nov(3), -1000, store.KindExpense)
	r.capture(t, fathers, nov(3), -450)
	got := r.get(t, key, "2026-11-03", "2026-11-03").Days
	if want := []day{{"2026-11-03", "14.50", "4.50"}}; !slices.Equal(got, want) {
		t.Errorf("days = %v, want %v", got, want)
	}
}

func TestAMonthIsWholeAndSaysWhatThePlanSetsAside(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	bank, savings, broker := r.account(t, r.user, "checking"), r.account(t, r.user, "savings"), r.account(t, r.user, "brokerage")
	r.statement(t, bank, "bac_account", date(2026, time.September, 1), nov(20))
	r.line(t, bank, nov(2), -10000, store.KindTransfer)
	r.line(t, savings, nov(2), 10000, store.KindTransfer)
	r.line(t, savings, nov(3), 41, store.KindInterest)
	// Moved from one saving to another: nothing new was set aside.
	r.line(t, savings, nov(12), -4000, store.KindTransfer)
	r.line(t, broker, nov(13), 4000, store.KindTransfer)
	r.line(t, savings, date(2026, time.October, 5), 2000, store.KindTransfer)
	r.line(t, savings, date(2026, time.October, 9), -2550, store.KindTransfer)
	r.planned(t, plan.KindSaving, date(2026, time.October, 1), date(2026, time.October, 1), 5000)
	r.planned(t, plan.KindSaving, nov(1), civil.Date{}, 15000)

	// From the 10th on, and November is still all of November so far.
	got := r.get(t, key, "2026-09-10", "2026-11-22")
	if s := string(got.Months); s != `[{"month":"2026-09","saved":0.00,"planned":null},`+
		`{"month":"2026-10","saved":-5.50,"planned":50.00},{"month":"2026-11","saved":100.00,"planned":150.00}]` {
		t.Errorf("months = %s", s)
	}
	if s := string(r.get(t, key, "2026-11-10", "2026-11-22").Months); s != `[{"month":"2026-11","saved":100.00,"planned":150.00}]` {
		t.Errorf("November from the 10th = %s", s)
	}

	// Nothing says anything about August.
	if s := string(r.get(t, key, "2026-08-01", "2026-08-31").Months); s != "[]" {
		t.Errorf("August = %s, want nothing", s)
	}
}

func TestAPlanWithNoSavingPlansToSaveZero(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	r.statement(t, r.account(t, r.user, "checking"), "bac_account", nov(1), nov(5))
	r.planned(t, plan.KindFixed, nov(1), civil.Date{}, 5000)
	if s := string(r.get(t, key, "2026-11-01", "2026-11-22").Months); s != `[{"month":"2026-11","saved":0.00,"planned":0.00}]` {
		t.Errorf("months = %s", s)
	}
}

// What is free is the plan's own figure, whatever the range asked for.
func TestWhatIsFreeIsThePlansAndNeedsAnIncome(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	bank := r.account(t, r.user, "checking")
	r.planned(t, plan.KindFixed, nov(1), civil.Date{}, 30000)
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").Plan); got != "null" {
		t.Errorf("plan with no income = %s, want null", got)
	}
	r.planned(t, plan.KindIncome, nov(1), civil.Date{}, 100000)
	r.planned(t, plan.KindSaving, nov(1), civil.Date{}, 20000)
	r.line(t, bank, nov(10), -5000, store.KindExpense)
	// 1000 − 300 − 200 is free; 9 days are left, today included.
	want := `{"month":"2026-11","free":500.00,"spent":50.00,"left":450.00,"days_left":9,"per_day":50.00}`
	if got := string(r.get(t, key, "2026-01-01", "2026-01-31").Plan); got != want {
		t.Errorf("plan = %s, want %s", got, want)
	}
	p, err := plan.NewService(r.db).MonthAt(context.Background(), r.user, plan.MonthOf(nov(22)), nov(22))
	if err != nil {
		t.Fatal(err)
	}
	if p.Summary.Left != 45000 {
		t.Errorf("the plan says %s is left", p.Summary.Left)
	}
	r.line(t, bank, nov(11), -60000, store.KindExpense)
	want = `{"month":"2026-11","free":500.00,"spent":650.00,"left":-150.00,"days_left":9,"per_day":null}`
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").Plan); got != want {
		t.Errorf("plan once overspent = %s, want %s", got, want)
	}
}

func TestThePaymentsComingAreTheOnesNobodyPaidYet(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	bank := r.account(t, r.user, "checking")
	december := date(2026, time.December, 1)
	r.plannedOn(t, plan.KindFixed, "Alquiler", "ALQUILER", nov(1), civil.Date{}, 50000, 1)
	r.plannedOn(t, plan.KindFixed, "Internet", "INTERNET", nov(1), nov(1), 3500, 20)
	r.plannedOn(t, plan.KindFixed, "Seguro", "SEGURO", nov(1), nov(1), 8000, 25)
	// Beyond the 30 days, and a payment that is not one.
	r.plannedOn(t, plan.KindFixed, "Colegiatura", "COLEGIO", december, civil.Date{}, 9000, 28)
	r.plannedOn(t, plan.KindIncome, "Sueldo", "PLANILLA", nov(1), civil.Date{}, 90000, 30)
	// November's rent went out.
	if ok, err := r.db.Q().InsertEntryIfNew(context.Background(), store.Entry{ID: uuid.New(), UserID: r.user, AccountID: bank.ID,
		BookedOn: nov(2), Amount: -50000, Kind: store.KindExpense, Description: "ALQUILER SECRETA", DedupKey: uuid.NewString()}); err != nil || !ok {
		t.Fatalf("InsertEntryIfNew = %v, %v", ok, err)
	}
	want := `[{"name":"Internet","due":"2026-11-20","amount":35.00,"late":true},{"name":"Seguro","due":"2026-11-25","amount":80.00,"late":false},` +
		`{"name":"Alquiler","due":"2026-12-01","amount":500.00,"late":false}]`
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").Payments); got != want {
		t.Errorf("payments = %s\nwant %s", got, want)
	}
}

// The categories add up to Gastos, by the top of each branch, for the last two
// months some statement speaks of.
func TestTheCategoriesAreThoseOfTheLastMonthsKnown(t *testing.T) {
	r := newRig(t, 100)
	ctx := context.Background()
	key := r.createKey(t, r.user)
	bank := r.account(t, r.user, "checking")
	fathers, err := r.db.Q().CreateHandCard(ctx, r.user, uuid.New(), "Tarjeta de papá", "4321")
	if err != nil {
		t.Fatal(err)
	}
	category := func(name string, parent *uuid.UUID) uuid.UUID {
		t.Helper()
		c, err := r.db.Q().CreateCategory(ctx, store.Category{ID: uuid.New(), UserID: r.user, ParentID: parent, Name: name, Kind: "expense"})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	food := category("Alimentos", nil)
	market := category("Mercado", &food)
	spend := func(a store.Account, on civil.Date, amount money.Cents, category *uuid.UUID) {
		t.Helper()
		if ok, err := r.db.Q().InsertEntryIfNew(ctx, store.Entry{ID: uuid.New(), UserID: r.user, AccountID: a.ID, BookedOn: on,
			Amount: amount, Kind: store.KindExpense, CategoryID: category, Description: "TIENDA SECRETA", DedupKey: uuid.NewString()}); err != nil || !ok {
			t.Fatalf("InsertEntryIfNew = %v, %v", ok, err)
		}
	}
	day := func(m time.Month, d int) civil.Date { return date(2026, m, d) }
	for _, m := range []time.Month{time.August, time.September, time.October} {
		r.statement(t, bank, "bac_account", day(m, 1), day(m, 28))
	}
	spend(bank, day(time.August, 3), -9900, &food)
	spend(bank, day(time.September, 3), -1000, &food)
	spend(bank, day(time.October, 3), -2000, &food)
	spend(bank, day(time.October, 4), -3000, &market)
	spend(bank, day(time.October, 5), -700, nil)
	r.capture(t, fathers, day(time.October, 6), -400)
	// Nothing says what November was, noted purchases or not.
	r.capture(t, bank, nov(3), -800)

	want := `[{"month":"2026-10","name":"Alimentos","spend":50.00,"paid_by_other":0.00},{"month":"2026-10","name":null,"spend":11.00,"paid_by_other":4.00},` +
		`{"month":"2026-09","name":"Alimentos","spend":10.00,"paid_by_other":0.00}]`
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").Categories); got != want {
		t.Errorf("categories = %s\nwant %s", got, want)
	}
}

func TestTheNetWorthIsCuentassOnTheLastDayAnythingWasSaid(t *testing.T) {
	r := newRig(t, 100)
	ctx := context.Background()
	key := r.createKey(t, r.user)
	bank, card := r.account(t, r.user, "checking"), r.account(t, r.user, "credit_card")
	r.stated(t, bank, nov(1), 100000)
	r.line(t, bank, nov(10), -2550, store.KindExpense)
	// A card someone else pays owes nothing of the owner's.
	if _, err := r.accounts.AddHandCard(ctx, r.user, uuid.Nil, "Mamá", "4321"); err != nil {
		t.Fatal(err)
	}

	// Whatever the range asked for, it is the last one known.
	if got := string(r.get(t, key, "2026-01-01", "2026-01-31").NetWorth); got != `{"as_of":"2026-11-10","value":974.50}` {
		t.Errorf("net worth = %s", got)
	}

	broker := r.account(t, r.user, "brokerage")
	worth := money.Cents(80000)
	if err := r.db.Q().UpsertHoldingsDay(ctx, r.user, broker.ID, nov(20), worth); err != nil {
		t.Fatal(err)
	}
	if err := r.db.Q().ReplacePositions(ctx, r.user, broker.ID, []store.Position{{Symbol: "VT", Currency: "USD",
		Quantity: 1, MarketValue: &worth, AsOf: nov(20)}}); err != nil {
		t.Fatal(err)
	}
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").NetWorth); got != `{"as_of":"2026-11-20","value":1774.50}` {
		t.Errorf("net worth with positions = %s", got)
	}

	// A card with lines and no balance to start from: the sum is not what
	// the owner has, so it is not known.
	r.line(t, card, nov(11), -100, store.KindExpense)
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").NetWorth); got != "null" {
		t.Errorf("net worth with a card nothing anchors = %s, want null", got)
	}
	r.stated(t, card, nov(1), -5000)
	if got := string(r.get(t, key, "2026-11-01", "2026-11-22").NetWorth); got != `{"as_of":"2026-11-20","value":1723.50}` {
		t.Errorf("net worth once the card is anchored = %s", got)
	}
}

func TestAKeyReadsOnlyItsOwnersTotals(t *testing.T) {
	r := newRig(t, 100)
	other := r.newUser(t, "other@example.com")
	mine, theirs := r.createKey(t, r.user), r.createKey(t, other)
	bank := r.account(t, r.user, "savings")
	r.statement(t, bank, "bac_account", nov(1), nov(2))
	r.stated(t, bank, nov(1), 100000)
	r.line(t, bank, nov(2), -1234, store.KindExpense)

	const target = "/api/service/summary?from=2026-11-01&to=2026-11-22"
	if rec := r.serve(t, "Bearer "+theirs, http.MethodGet, target); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != empty {
		t.Errorf("another user's key = %d %s, want %s", rec.Code, rec.Body, empty)
	}
	rec := r.serve(t, "Bearer "+mine, http.MethodGet, target)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"days":[{"day":"2026-11-01","spend":0.00,"paid_by_other":0.00},{"day":"2026-11-02","spend":12.34,"paid_by_other":0.00}],`+
		`"months":[{"month":"2026-11","saved":0.00,"planned":null}],"plan":null,"payments":[],`+
		`"categories":[{"month":"2026-11","name":null,"spend":12.34,"paid_by_other":0.00}],"net_worth":{"as_of":"2026-11-02","value":987.66}}` {
		t.Errorf("the owner's key = %s", got)
	}
	// Making and revoking theirs leaves mine alone.
	r.createKey(t, other)
	if rec := r.serve(t, r.bearer(t, other), http.MethodDelete, "/api/service-key"); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if rec := r.serve(t, "Bearer "+mine, http.MethodGet, target); rec.Code != http.StatusOK {
		t.Errorf("after another user revoked theirs = %d", rec.Code)
	}
}

func TestOnlyALiveServiceKeyOpensTheSummaryAndNothingElse(t *testing.T) {
	r := newRig(t, 100)
	const target = "/api/service/summary?from=2026-11-01&to=2026-11-22"
	key := r.createKey(t, r.user)
	capture, _, err := auth.NewCaptureKey()
	if err != nil {
		t.Fatal(err)
	}
	never, _, err := auth.NewServiceKey()
	if err != nil {
		t.Fatal(err)
	}
	refused := func(name, authorization string) {
		t.Helper()
		if rec := r.serve(t, authorization, http.MethodGet, target); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s, want 401", name, rec.Code, rec.Body)
		}
	}
	for name, authorization := range map[string]string{
		"nothing":            "",
		"a session":          r.bearer(t, r.user),
		"a capture key":      "Bearer " + capture,
		"a key never issued": "Bearer " + never,
		"the key alone":      key,
		"another scheme":     "Basic " + key,
		"a key cut short":    "Bearer " + key[:len(key)-1],
	} {
		refused(name, authorization)
	}

	// The key is no session, nor can it make another.
	for _, other := range []struct{ method, target string }{
		{http.MethodGet, "/api/me"}, {http.MethodGet, "/api/accounts"}, {http.MethodGet, "/api/entries"},
		{http.MethodGet, "/api/service-key"}, {http.MethodPost, "/api/service-key"},
	} {
		if rec := r.serve(t, "Bearer "+key, other.method, other.target); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with a service key = %d, want 401", other.method, other.target, rec.Code)
		}
	}
	// It only reads.
	if rec := r.serve(t, "Bearer "+key, http.MethodPost, target); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rec.Code)
	}

	// Another key turns this one off, and revoking turns that one off.
	second := r.createKey(t, r.user)
	refused("a replaced key", "Bearer "+key)
	if rec := r.serve(t, "Bearer "+second, http.MethodGet, target); rec.Code != http.StatusOK {
		t.Errorf("the new key = %d %s", rec.Code, rec.Body)
	}
	for range 2 {
		if rec := r.serve(t, r.bearer(t, r.user), http.MethodDelete, "/api/service-key"); rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
		}
	}
	refused("a revoked key", "Bearer "+second)

	// Neither the database nor the log ever held a key.
	for _, k := range []string{key, second} {
		if n := storetest.Count(t, r.db, "service_keys WHERE key_hash = $1 OR position($1 in service_keys::text) > 0", k); n != 0 {
			t.Error("a key is stored as it is")
		}
		if strings.Contains(r.logs.String(), k) {
			t.Error("a key reached the log")
		}
	}
}

func TestTheOwnerSeesTheirKeyByItsHintOnly(t *testing.T) {
	r := newRig(t, 100)
	current := func() string {
		t.Helper()
		rec := r.serve(t, r.bearer(t, r.user), http.MethodGet, "/api/service-key")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET key = %d %s", rec.Code, rec.Body)
		}
		return strings.TrimSpace(rec.Body.String())
	}
	if got := current(); got != `{"key":null}` {
		t.Errorf("before any = %s", got)
	}
	key := r.createKey(t, r.user)
	if got := current(); strings.Contains(got, key) || !strings.Contains(got, `"hint":"`+key[len(key)-4:]+`"`) ||
		!strings.Contains(got, `"last_used_at":null`) {
		t.Errorf("made = %s", got)
	}
	r.get(t, key, "2026-11-01", "2026-11-22")
	if got := current(); strings.Contains(got, `"last_used_at":null`) {
		t.Errorf("used = %s, want when", got)
	}
}

func TestTheSummaryIsNotThereForWhoComesThroughTheProxy(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	for _, header := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Forwarded"} {
		req := httptest.NewRequest(http.MethodGet, "/api/service/summary?from=2026-11-01&to=2026-11-22", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set(header, "203.0.113.7")
		rec := httptest.NewRecorder()
		r.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("with %s = %d, want 404", header, rec.Code)
		}
	}
	// The owner makes the key from the app, which is behind that proxy.
	req := httptest.NewRequest(http.MethodGet, "/api/service-key", nil)
	req.Header.Set("Authorization", r.bearer(t, r.user))
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("the owner's key through the proxy = %d, want 200", rec.Code)
	}
}

func TestTheRangeIsChecked(t *testing.T) {
	r := newRig(t, 100)
	key := r.createKey(t, r.user)
	for _, tt := range []struct {
		query  string
		status int
		code   string
	}{
		{"", 400, "invalid_date"},
		{"?from=2026-11-01", 400, "invalid_date"},
		{"?from=2026-11-01&to=ayer", 400, "invalid_date"},
		{"?from=2026-11-02&to=2026-11-01", 400, "invalid_date"},
		{"?from=2025-11-21&to=2026-11-22", 400, "range_too_long"},
		// What its reader asks the first time: today and the 365 before it.
		{"?from=2025-11-22&to=2026-11-22", 200, ""},
		{"?from=2026-11-22&to=2026-11-22", 200, ""},
		// Nothing has happened yet.
		{"?from=2026-11-23&to=2026-12-31", 200, ""},
	} {
		rec := r.serve(t, "Bearer "+key, http.MethodGet, "/api/service/summary"+tt.query)
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.code) {
			t.Errorf("%q = %d %s, want %d %s", tt.query, rec.Code, rec.Body, tt.status, tt.code)
		}
		if tt.status == 200 && strings.TrimSpace(rec.Body.String()) != empty {
			t.Errorf("%q = %s, want %s", tt.query, rec.Body, empty)
		}
	}
}

// Late at night in Panama it is already tomorrow in UTC.
func TestNothingAfterTodayInPanamaIsSent(t *testing.T) {
	r := newRig(t, 100)
	bank := r.account(t, r.user, "checking")
	r.statement(t, bank, "bac_account", nov(21), nov(30))
	s, err := r.svc.Of(context.Background(), r.user, nov(20), nov(30))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Days) != 2 || s.Days[1].Day != nov(22) {
		t.Errorf("days = %+v, want the 21st and the 22nd", s.Days)
	}
	if _, err := r.svc.Of(context.Background(), r.user, civil.Date{}, nov(30)); !errors.Is(err, summary.ErrInvalidRange) {
		t.Errorf("no start = %v, want ErrInvalidRange", err)
	}
}

func TestTheSummaryIsRateLimited(t *testing.T) {
	r := newRig(t, 2)
	key := r.createKey(t, r.user)
	for i, want := range []int{200, 200, 429} {
		rec := r.serve(t, "Bearer "+key, http.MethodGet, "/api/service/summary?from=2026-11-01&to=2026-11-22")
		if rec.Code != want {
			t.Errorf("request %d = %d, want %d", i+1, rec.Code, want)
		}
	}
}

// --- fixtures ----------------------------------------------------------------

type day struct {
	Day   string      `json:"day"`
	Spend json.Number `json:"spend"`
	// ByOther is the part of Spend on a card someone else pays.
	ByOther json.Number `json:"paid_by_other"`
}

// reply is the summary as its reader gets it, with what is compared as text
// left as it was sent.
type reply struct {
	Days       []day           `json:"days"`
	Months     json.RawMessage `json:"months"`
	Plan       json.RawMessage `json:"plan"`
	Payments   json.RawMessage `json:"payments"`
	Categories json.RawMessage `json:"categories"`
	NetWorth   json.RawMessage `json:"net_worth"`
}

type rig struct {
	db       *store.DB
	svc      *summary.Service
	accounts *accounts.Service
	cats     *categories.Service
	user     uuid.UUID
	router   http.Handler
	tokens   *auth.TokenIssuer
	logs     *bytes.Buffer
}

// newRig is the whole API, standing on 22 November 2026 at 23:30 in Panama.
func newRig(t *testing.T, perMinute int) *rig {
	t.Helper()
	db := storetest.New(t)
	cats := categories.NewService(db)
	accountsSvc, planSvc := accounts.NewService(db), plan.NewService(db)
	r := &rig{db: db, accounts: accountsSvc, cats: cats, logs: &bytes.Buffer{},
		svc: summary.NewService(db, accountsSvc, planSvc)}
	r.svc.SetNow(func() time.Time { return time.Date(2026, time.November, 22, 23, 30, 0, 0, civil.Panama) })
	r.user = r.newUser(t, "o@example.com")

	cfg := config.Config{Env: "development", Auth: config.AuthConfig{
		JWTSecret: []byte(strings.Repeat("s", 32)), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour,
		BcryptCost: 10, LoginRateLimit: 10, PinLoginRateLimit: 10, DeviceTTL: time.Hour,
		CaptureIPRateLimit: 10, CaptureKeyRateLimit: 10,
	}}
	logger := slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	authSvc, err := auth.NewService(db, accountsSvc, cats, cfg.Auth)
	if err != nil {
		t.Fatal(err)
	}
	r.tokens = authSvc.Tokens()
	movementsSvc, reportsSvc := movements.NewService(db, cats), reports.NewService(db)
	transfersSvc, rulesSvc := transfers.NewService(db), rules.NewService(db, cats)
	investmentsSvc, capturesSvc := investments.NewService(db, nil), captures.NewService(db, cats)
	proposalsSvc := proposals.NewService(db, accountsSvc, cats, movementsSvc, rulesSvc, transfersSvc)
	chatSvc := chat.NewService(db, mcpserver.Deps{Accounts: accountsSvc, Movements: movementsSvc, Categories: cats,
		Reports: reportsSvc, Transfers: transfersSvc, Investments: investmentsSvc, Rules: rulesSvc,
		Proposals: proposalsSvc}, chat.NewUnavailable(), 1)
	limiter := func(n int) *httpx.RateLimiter { return httpx.NewRateLimiter(n) }

	r.router = server.NewRouter(server.Deps{
		Config: cfg, Logger: logger, Health: map[string]httpx.Checker{"postgres": db},
		Auth:        auth.NewHandler(authSvc, false, limiter(10), limiter(10)),
		Tokens:      authSvc.Tokens(),
		Accounts:    accounts.NewHandler(accountsSvc),
		Movements:   movements.NewHandler(movementsSvc),
		Categories:  categories.NewHandler(cats),
		Investments: investments.NewHandler(investmentsSvc),
		Imports:     imports.NewHandler(imports.NewService(db, cats), db),
		Reports:     reports.NewHandler(reportsSvc),
		Transfers:   transfers.NewHandler(transfersSvc),
		Rules:       rules.NewHandler(rulesSvc),
		Proposals:   proposals.NewHandler(proposalsSvc),
		Chat:        chat.NewHandler(chatSvc, authSvc, limiter(6)),
		Captures:    captures.NewHandler(capturesSvc),
		Shortcut:    captures.NewShortcutHandler(capturesSvc, auth.NewCaptureKeys(db), limiter(10), limiter(10)),
		Plan:        plan.NewHandler(planSvc),
		Summary:     summary.NewHandler(r.svc, auth.NewServiceKeys(db), limiter(perMinute)),
	})
	return r
}

func date(y int, m time.Month, d int) civil.Date { return civil.Date{Year: y, Month: m, Day: d} }

func nov(d int) civil.Date { return date(2026, time.November, d) }

func (r *rig) newUser(t *testing.T, email string) uuid.UUID {
	t.Helper()
	u, err := r.db.Q().CreateUser(context.Background(), store.User{ID: uuid.New(), Email: email, PasswordHash: "x", FullName: email})
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func (r *rig) account(t *testing.T, user uuid.UUID, typ string) store.Account {
	t.Helper()
	a := store.Account{ID: uuid.New(), UserID: user, Class: "asset", Type: typ, Institution: "bac",
		ExternalNumber: uuid.NewString(), Currency: "USD"}
	switch typ {
	case "credit_card":
		a.Class, a.Institution = "liability", "banco_general"
	case "brokerage":
		a.Institution = "ibkr"
	}
	got, _, err := r.db.Q().EnsureAccount(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (r *rig) line(t *testing.T, a store.Account, on civil.Date, amount money.Cents, kind string) {
	t.Helper()
	if ok, err := r.db.Q().InsertEntryIfNew(context.Background(), store.Entry{ID: uuid.New(), UserID: a.UserID,
		AccountID: a.ID, BookedOn: on, Amount: amount, Kind: kind, Description: "TIENDA SECRETA",
		DedupKey: uuid.NewString()}); err != nil || !ok {
		t.Fatalf("InsertEntryIfNew = %v, %v", ok, err)
	}
}

func (r *rig) capture(t *testing.T, a store.Account, on civil.Date, amount money.Cents) {
	t.Helper()
	if err := r.db.Q().InsertCapture(context.Background(), store.Capture{ID: uuid.New(), UserID: a.UserID, AccountID: a.ID,
		Source: store.CaptureSourceManual, ReceivedAt: on.Time(civil.Panama), BookedOn: on, Amount: amount}); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) statement(t *testing.T, a store.Account, source string, from, to civil.Date) {
	t.Helper()
	ctx := context.Background()
	run := store.ImportRun{ID: uuid.New(), UserID: a.UserID, AccountID: &a.ID, Source: source, Status: "ok"}
	if err := r.db.Q().CreateImportRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := r.db.Q().CreateStatement(ctx, store.Statement{ID: uuid.New(), UserID: a.UserID, AccountID: a.ID,
		RunID: run.ID, PeriodStart: from, PeriodEnd: to}); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) stated(t *testing.T, a store.Account, asOf civil.Date, balance money.Cents) {
	t.Helper()
	if _, err := r.accounts.AddCheckpoint(context.Background(), a.UserID, a.ID,
		accounts.CheckpointInput{AsOf: asOf, Balance: balance}); err != nil {
		t.Fatal(err)
	}
}

// planned puts something in the plan from month from to month to, straight in
// the database: the service refuses months that are past.
func (r *rig) planned(t *testing.T, kind string, from, to civil.Date, amount money.Cents) {
	t.Helper()
	r.plannedOn(t, kind, "Algo", "", from, to, amount, 5)
}

// plannedOn is planned with a name, the text its movements carry and a day.
func (r *rig) plannedOn(t *testing.T, kind, name, match string, from, to civil.Date, amount money.Cents, on int) {
	t.Helper()
	ctx := context.Background()
	it, err := r.db.Q().InsertPlanItem(ctx, store.PlanItem{ID: uuid.New(), UserID: r.user, Kind: kind, Name: name, MatchText: match})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.db.Q().InsertPlanVersion(ctx, store.PlanVersion{ID: uuid.New(), UserID: r.user, ItemID: it.ID, Kind: kind,
		From: from, To: to, Amount: amount, Day: on}); err != nil {
		t.Fatal(err)
	}
}

// serve sends a request the way another container would: straight to the API.
func (r *rig) serve(t *testing.T, authorization, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	return rec
}

func (r *rig) bearer(t *testing.T, user uuid.UUID) string {
	t.Helper()
	token, err := r.tokens.IssueAccessToken(user, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + token
}

// createKey makes a service key as its owner would, from the app.
func (r *rig) createKey(t *testing.T, user uuid.UUID) string {
	t.Helper()
	rec := r.serve(t, r.bearer(t, user), http.MethodPost, "/api/service-key")
	var k struct {
		Key       string    `json:"key"`
		Hint      string    `json:"hint"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &k); err != nil || rec.Code != http.StatusCreated ||
		!strings.HasPrefix(k.Key, auth.ServiceKeyPrefix) || k.Hint != k.Key[len(k.Key)-4:] || k.CreatedAt.IsZero() {
		t.Fatalf("POST key = %d", rec.Code)
	}
	return k.Key
}

// get reads a summary, and checks that nothing but totals is in it.
func (r *rig) get(t *testing.T, key, from, to string) reply {
	t.Helper()
	rec := r.serve(t, "Bearer "+key, http.MethodGet, "/api/service/summary?from="+from+"&to="+to)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET summary = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "SECRETA") {
		t.Errorf("a movement left with the summary: %s", rec.Body)
	}
	var out reply
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}
