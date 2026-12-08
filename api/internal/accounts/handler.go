package accounts

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/httpx"
	"github.com/JuanKsPty/chenchen/api/internal/identity"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// Handler serves the account endpoints, all scoped to the authenticated user.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes returns the /api/accounts subrouter. entries serves an account's
// movements; it lives in the movements package, which owns their filters and
// shape, while the URL belongs here.
func (h *Handler) Routes(entries http.HandlerFunc) http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.list)
	r.Post("/", h.addHandCard)
	r.Get("/history", h.history)
	r.Get("/{id}", h.get)
	r.Patch("/{id}", h.update)
	r.Delete("/{id}", h.delete)
	r.Get("/{id}/entries", entries)
	r.Get("/{id}/checkpoints", h.checkpoints)
	r.Post("/{id}/checkpoints", h.addCheckpoint)
	r.Delete("/{id}/checkpoints/{checkpoint}", h.deleteCheckpoint)
	r.Put("/{id}/anchor", h.pin)
	r.Get("/{id}/reconciliation", h.reconciliation)
	return r
}

// AccountID reads the {id} URL parameter; a malformed id is a 404 like a
// missing one.
func AccountID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %q", ErrNotFound, chi.URLParam(r, "id"))
	}
	return id, nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.List(r.Context(), identity.MustFromContext(r.Context()))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, r, http.StatusOK, NewListView(list))
}

// history serves the net worth over time: ?months= how far back (12 unless
// said, 36 at most) and ?account= to read one account alone.
func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	months := DefaultHistoryMonths
	if raw := r.URL.Query().Get("months"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxHistoryMonths {
			httpx.Fail(w, r, httpx.BadRequest("invalid_months", "No pudimos cargar la historia. Intenta otra vez."))
			return
		}
		months = n
	}
	var only *uuid.UUID
	if raw := r.URL.Query().Get("account"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(w, r, TranslateError(fmt.Errorf("%w: %q", ErrNotFound, raw)))
			return
		}
		only = &id
	}
	points, err := h.svc.History(r.Context(), identity.MustFromContext(r.Context()), months, only)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.JSON(w, r, http.StatusOK, NewHistoryView(points))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	a, err := h.svc.Get(r.Context(), identity.MustFromContext(r.Context()), id)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.JSON(w, r, http.StatusOK, NewView(a))
}

type handCardRequest struct {
	// ID, when the form chooses one, makes adding safe to send again.
	ID    *uuid.UUID `json:"id"`
	Alias string     `json:"alias"`
	// Last4 is the card's last four digits, as Wallet shows them.
	Last4 string `json:"last4"`
}

// addHandCard adds a card someone else pays. Every other account comes from a
// statement or a sync; this one only from the owner.
func (h *Handler) addHandCard(w http.ResponseWriter, r *http.Request) {
	var body handCardRequest
	if err := httpx.Decode(w, r, &body); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	id := uuid.Nil
	if body.ID != nil {
		id = *body.ID
	}
	a, err := h.svc.AddHandCard(r.Context(), identity.MustFromContext(r.Context()), id, body.Alias, strings.TrimSpace(body.Last4))
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.JSON(w, r, http.StatusCreated, NewView(a))
}

type updateRequest struct {
	// Alias is a pointer so "not changing the alias" and "clearing it" differ.
	Alias *string `json:"alias"`
	Type  *string `json:"type"`
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var body updateRequest
	if err := httpx.Decode(w, r, &body); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	userID := identity.MustFromContext(r.Context())
	var a Account
	if body.Alias != nil {
		if a, err = h.svc.Rename(r.Context(), userID, id, *body.Alias); err != nil {
			httpx.Fail(w, r, TranslateError(err))
			return
		}
	}
	if body.Type != nil {
		if a, err = h.svc.SetType(r.Context(), userID, id, *body.Type); err != nil {
			httpx.Fail(w, r, TranslateError(err))
			return
		}
	}
	if body.Alias == nil && body.Type == nil {
		if a, err = h.svc.Get(r.Context(), userID, id); err != nil {
			httpx.Fail(w, r, TranslateError(err))
			return
		}
	}
	httpx.JSON(w, r, http.StatusOK, NewView(a))
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	if err := h.svc.Delete(r.Context(), identity.MustFromContext(r.Context()), id); err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) checkpoints(w http.ResponseWriter, r *http.Request) {
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	list, err := h.svc.Checkpoints(r.Context(), identity.MustFromContext(r.Context()), id)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	out := make([]CheckpointView, 0, len(list))
	for _, c := range list {
		out = append(out, NewCheckpointView(c))
	}
	httpx.JSON(w, r, http.StatusOK, map[string]any{"checkpoints": out})
}

type checkpointRequest struct {
	AsOf civil.Date `json:"as_of"`
	// Balance is signed from the holder's view: a card owing 14.30 is "-14.30".
	Balance        money.Input  `json:"balance"`
	Pin            bool         `json:"pin"`
	DueOn          *civil.Date  `json:"due_on"`
	MinimumPayment *money.Input `json:"minimum_payment"`
	Note           string       `json:"note"`
}

func (h *Handler) addCheckpoint(w http.ResponseWriter, r *http.Request) {
	var body checkpointRequest
	if err := httpx.Decode(w, r, &body); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	problems := map[string]string{}
	if body.AsOf.IsZero() {
		problems["as_of"] = "La fecha es obligatoria."
	}
	balance, err := money.Parse(string(body.Balance))
	if err != nil {
		problems["balance"] = "El saldo no tiene un formato válido. Usa por ejemplo «-14.30»."
	}
	var minimum *money.Cents
	if body.MinimumPayment != nil && *body.MinimumPayment != "" {
		m, err := money.Parse(string(*body.MinimumPayment))
		if err != nil || m < 0 {
			problems["minimum_payment"] = "El pago mínimo no tiene un formato válido."
		}
		minimum = &m
	}
	if len([]rune(body.Note)) > 200 {
		problems["note"] = "La nota admite como máximo 200 caracteres."
	}
	if len(problems) > 0 {
		httpx.Fail(w, r, httpx.Invalid(problems))
		return
	}
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	c, err := h.svc.AddCheckpoint(r.Context(), identity.MustFromContext(r.Context()), id, CheckpointInput{
		AsOf: body.AsOf, Balance: balance, Pin: body.Pin, DueOn: body.DueOn, MinimumPayment: minimum, Note: body.Note,
	})
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.JSON(w, r, http.StatusCreated, NewCheckpointView(c))
}

func (h *Handler) deleteCheckpoint(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "checkpoint"))
	if err != nil {
		httpx.Fail(w, r, TranslateError(ErrCheckpointNotFound))
		return
	}
	if err := h.svc.DeleteCheckpoint(r.Context(), identity.MustFromContext(r.Context()), id); err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.NoContent(w)
}

type pinRequest struct {
	// CheckpointID is null to unpin, so the earliest checkpoint anchors again.
	CheckpointID *uuid.UUID `json:"checkpoint_id"`
}

func (h *Handler) pin(w http.ResponseWriter, r *http.Request) {
	var body pinRequest
	if err := httpx.Decode(w, r, &body); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	userID := identity.MustFromContext(r.Context())
	if err := h.svc.Pin(r.Context(), userID, id, body.CheckpointID); err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	a, err := h.svc.Get(r.Context(), userID, id)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.JSON(w, r, http.StatusOK, NewView(a))
}

func (h *Handler) reconciliation(w http.ResponseWriter, r *http.Request) {
	id, err := AccountID(r)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	rec, err := h.svc.Reconcile(r.Context(), identity.MustFromContext(r.Context()), id)
	if err != nil {
		httpx.Fail(w, r, TranslateError(err))
		return
	}
	httpx.JSON(w, r, http.StatusOK, newReconciliationView(rec))
}

// fieldErrors are the errors about one request field, with what the owner is
// told about it.
var fieldErrors = []struct {
	err            error
	field, message string
}{
	{ErrAliasTooLong, "alias", fmt.Sprintf("El alias admite como máximo %d caracteres.", maxAliasRunes)},
	{ErrAliasInvalid, "alias", "El alias tiene caracteres que no se pueden mostrar."},
	{ErrAliasRequired, "alias", "Ponle un nombre a la tarjeta."},
	{ErrLast4Invalid, "last4", "Escribe los últimos 4 dígitos de la tarjeta."},
}

// fieldProblems is what err says about each request field: every field at
// once when err joins several, so a form hears of all its mistakes together.
func fieldProblems(err error) map[string]string {
	problems := map[string]string{}
	for _, f := range fieldErrors {
		if _, seen := problems[f.field]; !seen && errors.Is(err, f.err) {
			problems[f.field] = f.message
		}
	}
	return problems
}

// TranslateError maps this package's errors to HTTP responses.
func TranslateError(err error) error {
	if problems := fieldProblems(err); len(problems) > 0 {
		return httpx.Invalid(problems).WithCause(err)
	}
	var taken HandCardTakenError
	switch {
	case errors.Is(err, ErrNotFound):
		return httpx.NotFound("account_not_found", "La cuenta no existe.").WithCause(err)
	case errors.Is(err, ErrCheckpointNotFound):
		return httpx.NotFound("checkpoint_not_found", "Ese saldo no existe o no se puede borrar.").WithCause(err)
	case errors.Is(err, ErrNotRelabelable):
		return httpx.Unprocessable("not_relabelable",
			"Solo una cuenta bancaria puede marcarse como corriente o de ahorros.").WithCause(err)
	case errors.As(err, &taken) && taken.Printed:
		return httpx.Conflict("card_imported",
			fmt.Sprintf("Ya importas los estados de una tarjeta que termina en %s.", taken.Last4)).WithCause(err)
	case errors.As(err, &taken):
		return httpx.Conflict("hand_card_taken",
			fmt.Sprintf("Ya tienes una tarjeta de otra persona que termina en %s.", taken.Last4)).WithCause(err)
	case errors.Is(err, ErrIDTaken):
		return httpx.Conflict("account_id_taken", "Esa tarjeta ya existe. Abre el formulario de nuevo y agrégala otra vez.").WithCause(err)
	case errors.Is(err, ErrKeptByHand):
		return httpx.Unprocessable("kept_by_hand", "Esta tarjeta la paga otra persona: no lleva saldo.").WithCause(err)
	default:
		return err
	}
}

// --- response shapes --------------------------------------------------------

// View is an account on the wire.
type View struct {
	ID             uuid.UUID    `json:"id"`
	Class          string       `json:"class"`
	Type           string       `json:"type"`
	Institution    string       `json:"institution"`
	ExternalNumber string       `json:"external_number"`
	DisplayName    string       `json:"display_name"`
	Alias          string       `json:"alias,omitempty"`
	Currency       string       `json:"currency"`
	Balance        money.Amount `json:"balance"`
	// PaidByOther marks a card someone else pays: its purchases count as the
	// owner's spending, its debt is not theirs. Absent for every other account.
	PaidByOther bool `json:"paid_by_other,omitempty"`
	// Owed is a card's balance as the bank prints it: a positive amount owed.
	// Absent for a card someone else pays, whose debt the owner does not owe.
	Owed      *money.Amount `json:"owed,omitempty"`
	Anchored  bool          `json:"anchored"`
	Holdings  *money.Amount `json:"holdings,omitempty"`
	Drift     *DriftView    `json:"drift,omitempty"`
	Movements int           `json:"movements"`
	LastDay   civil.Date    `json:"last_day"`
	// Statement is a card's latest statement, when the owner has entered one
	// with its due date.
	Statement *CardStatementView `json:"statement,omitempty"`
	// LastSyncedAt is a brokerage account's last successful IBKR sync.
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	// Pending is what purchases noted but not yet printed come to; absent
	// when there are none. They are not in Balance.
	Pending *PendingView `json:"pending,omitempty"`
	// EstimatedBalance is Balance with the pending purchases in it: only for
	// an anchored account that has some, since an unanchored balance is not
	// the bank's to begin with.
	EstimatedBalance *money.Amount `json:"estimated_balance,omitempty"`
	// ToReview counts the noted purchases the owner should look at.
	ToReview int `json:"to_review,omitempty"`
	// Shortcut is the account's shortcut key as the owner sees it; absent
	// for a brokerage account, which takes no purchases.
	Shortcut *ShortcutView `json:"shortcut,omitempty"`
	// ThisMonth is what a card someone else pays was used for this calendar
	// month, positive: what the owner sees in place of what it owes. Present,
	// zero included, only for such a card.
	ThisMonth *money.Amount `json:"this_month,omitempty"`
}

// ShortcutView is an account's shortcut key on the wire: whether it has one
// that works and what the owner may know of it, never the key. Hint is its
// last four characters. LastCaptureAt is the last purchase it noted, and
// TestedAt the last run by hand; CardLabel the first card name it sent.
type ShortcutView struct {
	Configured    bool       `json:"configured"`
	Hint          string     `json:"hint,omitempty"`
	CreatedAt     *time.Time `json:"created_at,omitempty"`
	TestedAt      *time.Time `json:"tested_at,omitempty"`
	LastCaptureAt *time.Time `json:"last_capture_at,omitempty"`
	CardLabel     string     `json:"card_label,omitempty"`
}

// PendingView is an account's pending purchases on the wire. Amount is signed
// like the balance: negative.
type PendingView struct {
	Amount money.Amount `json:"amount"`
	Count  int          `json:"count"`
}

// CardStatementView is a CardStatement on the wire. DueOn and MinimumPayment
// are always present, null when unknown.
type CardStatementView struct {
	ClosingOn      civil.Date    `json:"closing_on"`
	DueOn          *civil.Date   `json:"due_on"`
	MinimumPayment *money.Amount `json:"minimum_payment"`
}

// DriftView is a Drift on the wire.
type DriftView struct {
	AsOf       civil.Date   `json:"as_of"`
	Stated     money.Amount `json:"stated"`
	Computed   money.Amount `json:"computed"`
	Difference money.Amount `json:"difference"`
	Source     string       `json:"source"`
	// Matches is whether the difference counts as matching: zero, or within
	// a cent of rounding when a broker stated the balance.
	Matches bool `json:"matches"`
}

// NewView builds an account's wire shape.
func NewView(a Account) View {
	v := View{
		ID: a.ID, Class: a.Class, Type: a.Type, Institution: a.Institution, ExternalNumber: a.ExternalNumber,
		DisplayName: a.DisplayName, Alias: a.Alias, Currency: a.Currency, Balance: a.Balance.Amount(),
		Anchored: a.Anchored, Movements: a.Movements, LastDay: a.LastDay, LastSyncedAt: a.LastSyncedAt,
		ToReview: a.ToReview, PaidByOther: a.PaidByOther,
	}
	if a.PendingCount > 0 {
		v.Pending = &PendingView{Amount: a.Pending.Amount(), Count: a.PendingCount}
		if a.Anchored {
			estimated := (a.Balance + a.Pending).Amount()
			v.EstimatedBalance = &estimated
		}
	}
	// A card someone else pays has no debt of the owner's, nor a statement
	// they must act on: only what it was used for this month.
	if a.PaidByOther {
		month := a.ThisMonth.Amount()
		v.ThisMonth = &month
	}
	if st := a.Statement; st != nil && !a.PaidByOther {
		v.Statement = &CardStatementView{ClosingOn: st.ClosingOn, DueOn: st.DueOn}
		if st.MinimumPayment != nil {
			m := st.MinimumPayment.Amount()
			v.Statement.MinimumPayment = &m
		}
	}
	if a.Class == "liability" && !a.PaidByOther {
		owed := (-a.Balance).Amount()
		v.Owed = &owed
	}
	if a.Type == "brokerage" {
		h := a.Holdings.Amount()
		v.Holdings = &h
	} else {
		v.Shortcut = &ShortcutView{}
		if k := a.CaptureKey; k != nil {
			created := k.CreatedAt
			v.Shortcut = &ShortcutView{Configured: true, Hint: k.Hint, CreatedAt: &created, TestedAt: k.TestedAt,
				LastCaptureAt: k.LastUsedAt, CardLabel: k.CardLabel}
		}
	}
	if d := a.Drift; d != nil {
		v.Drift = &DriftView{AsOf: d.AsOf, Stated: d.Stated.Amount(), Computed: d.Computed.Amount(),
			Difference: d.Difference().Amount(), Source: d.Source, Matches: d.Matches()}
	}
	return v
}

// ListView is the account list with the owner's net worth.
type ListView struct {
	Accounts []View       `json:"accounts"`
	NetWorth NetWorthView `json:"net_worth"`
}

// NetWorthView is assets minus debts plus investments. Liabilities are
// negative; Owed is their positive total.
type NetWorthView struct {
	Assets     money.Amount `json:"assets"`
	Owed       money.Amount `json:"owed"`
	Holdings   money.Amount `json:"holdings"`
	Total      money.Amount `json:"total"`
	Incomplete bool         `json:"incomplete"`
	Unanchored int          `json:"unanchored"`
}

// NewListView builds the account list. A card someone else pays never makes
// the net worth incomplete: it is not part of it.
func NewListView(list []Account) ListView {
	views := make([]View, 0, len(list))
	unanchored := 0
	for _, a := range list {
		views = append(views, NewView(a))
		if !a.Anchored && a.Movements > 0 && !a.PaidByOther {
			unanchored++
		}
	}
	assets, liabilities, holdings := NetWorth(list)
	return ListView{Accounts: views, NetWorth: NetWorthView{
		Assets: assets.Amount(), Owed: (-liabilities).Amount(), Holdings: holdings.Amount(),
		Total: (assets + liabilities + holdings).Amount(), Incomplete: unanchored > 0, Unanchored: unanchored,
	}}
}

// HistoryView is the net worth over time on the wire, oldest first and today
// last.
type HistoryView struct {
	Points []HistoryPointView `json:"points"`
}

// HistoryPointView is one day of it, split like NetWorthView.
type HistoryPointView struct {
	Day      civil.Date   `json:"day"`
	Assets   money.Amount `json:"assets"`
	Owed     money.Amount `json:"owed"`
	Holdings money.Amount `json:"holdings"`
	Total    money.Amount `json:"total"`
	Partial  bool         `json:"partial"`
}

// NewHistoryView builds the history's wire shape.
func NewHistoryView(points []HistoryPoint) HistoryView {
	out := HistoryView{Points: make([]HistoryPointView, 0, len(points))}
	for _, p := range points {
		out.Points = append(out.Points, HistoryPointView{Day: p.Day, Assets: p.Assets.Amount(),
			Owed: (-p.Liabilities).Amount(), Holdings: p.Holdings.Amount(), Total: p.Total().Amount(),
			Partial: p.Partial})
	}
	return out
}

// CheckpointView is a checkpoint on the wire.
type CheckpointView struct {
	ID             uuid.UUID     `json:"id"`
	AsOf           civil.Date    `json:"as_of"`
	Balance        money.Amount  `json:"balance"`
	Source         string        `json:"source"`
	Pinned         bool          `json:"pinned"`
	DueOn          *civil.Date   `json:"due_on,omitempty"`
	MinimumPayment *money.Amount `json:"minimum_payment,omitempty"`
	Note           string        `json:"note,omitempty"`
}

// NewCheckpointView builds a checkpoint's wire shape.
func NewCheckpointView(c store.Checkpoint) CheckpointView {
	v := CheckpointView{ID: c.ID, AsOf: c.AsOf, Balance: c.Balance.Amount(), Source: c.Source,
		Pinned: c.Pinned, DueOn: c.DueOn, Note: c.Note}
	if c.MinimumPayment != nil {
		m := c.MinimumPayment.Amount()
		v.MinimumPayment = &m
	}
	return v
}

// ReconciliationView is a reconciliation on the wire.
type ReconciliationView struct {
	Account    View                 `json:"account"`
	Anchor     *CheckpointView      `json:"anchor,omitempty"`
	Opening    money.Amount         `json:"opening"`
	Checks     []CheckView          `json:"checks"`
	Statements []StatementCheckView `json:"statements"`
	Lines      []LineView           `json:"lines"`
	FirstBreak *uuid.UUID           `json:"first_break,omitempty"`
}

// CheckView is a stated balance against the computed one.
type CheckView struct {
	Checkpoint CheckpointView `json:"checkpoint"`
	Computed   money.Amount   `json:"computed"`
	Difference money.Amount   `json:"difference"`
	// Matches is whether the difference counts as matching, as DriftView's.
	Matches bool `json:"matches"`
}

// StatementCheckView is one statement's balances against the computed ones.
type StatementCheckView struct {
	ID          uuid.UUID  `json:"id"`
	PeriodStart civil.Date `json:"period_start"`
	PeriodEnd   civil.Date `json:"period_end"`
	LineCount   int        `json:"line_count"`
	Opening     *CheckView `json:"opening,omitempty"`
	Closing     *CheckView `json:"closing,omitempty"`
	Gap         bool       `json:"gap"`
	Warnings    []string   `json:"warnings"`
}

// LineView is one movement with its running balances.
type LineView struct {
	ID          uuid.UUID     `json:"id"`
	BookedOn    civil.Date    `json:"booked_on"`
	Description string        `json:"description"`
	Amount      money.Amount  `json:"amount"`
	Computed    money.Amount  `json:"computed"`
	Bank        *money.Amount `json:"bank,omitempty"`
	Difference  *money.Amount `json:"difference,omitempty"`
}

func newCheckView(c *Check) *CheckView {
	if c == nil {
		return nil
	}
	return &CheckView{Checkpoint: NewCheckpointView(c.Checkpoint), Computed: c.Computed.Amount(),
		Difference: c.Difference().Amount(), Matches: c.Matches()}
}

func newReconciliationView(r Reconciliation) ReconciliationView {
	v := ReconciliationView{Account: NewView(r.Account), Opening: r.Opening.Amount(), FirstBreak: r.FirstBreak,
		Checks: []CheckView{}, Statements: []StatementCheckView{}, Lines: []LineView{}}
	if r.Anchor != nil {
		a := NewCheckpointView(*r.Anchor)
		v.Anchor = &a
	}
	for i := range r.Checks {
		v.Checks = append(v.Checks, *newCheckView(&r.Checks[i]))
	}
	for _, s := range r.Statements {
		warnings := s.Statement.Warnings
		if warnings == nil {
			warnings = []string{}
		}
		v.Statements = append(v.Statements, StatementCheckView{ID: s.Statement.ID, PeriodStart: s.Statement.PeriodStart,
			PeriodEnd: s.Statement.PeriodEnd, LineCount: s.Statement.LineCount, Opening: newCheckView(s.Opening),
			Closing: newCheckView(s.Closing), Gap: s.Gap, Warnings: warnings})
	}
	for _, l := range r.Lines {
		lv := LineView{ID: l.Entry.ID, BookedOn: l.Entry.BookedOn, Description: l.Entry.Description,
			Amount: l.Entry.Amount.Amount(), Computed: l.Computed.Amount()}
		if l.Entry.BankBalance != nil {
			b := l.Entry.BankBalance.Amount()
			lv.Bank = &b
		}
		if l.Difference != nil {
			d := l.Difference.Amount()
			lv.Difference = &d
		}
		v.Lines = append(v.Lines, lv)
	}
	return v
}
