package movements

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/accounts"
	"github.com/JuanKsPty/chenchen/api/internal/categories"
	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/httpx"
	"github.com/JuanKsPty/chenchen/api/internal/identity"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/rules"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// Handler serves /api/entries.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes returns the /api/entries subrouter.
func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.list)
	r.Get("/export.csv", h.Export)
	r.Patch("/{id}", h.update)
	return r
}

// AccountEntries serves GET /api/accounts/{id}/entries: the same list,
// restricted to one account.
func (h *Handler) AccountEntries(w http.ResponseWriter, r *http.Request) {
	id, err := accounts.AccountID(r)
	if err != nil {
		httpx.Fail(w, r, accounts.TranslateError(err))
		return
	}
	h.serve(w, r, []uuid.UUID{id})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	var ids []uuid.UUID
	for _, raw := range r.URL.Query()["account_id"] {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(w, r, httpx.BadRequest("invalid_account", "Esa cuenta no existe."))
			return
		}
		ids = append(ids, id)
	}
	h.serve(w, r, ids)
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, accountIDs []uuid.UUID) {
	q, err := ParseQuery(r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	q.AccountIDs = accountIDs
	page, err := h.svc.List(r.Context(), identity.MustFromContext(r.Context()), q)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	out := PageView{Entries: NewViews(page.Entries)}
	if page.Next != nil {
		out.NextCursor = encodeCursor(*page.Next)
		out.HasMore = true
	}
	httpx.JSON(w, r, http.StatusOK, out)
}

// ParseQuery reads the filters every movement listing shares.
func ParseQuery(r *http.Request) (Query, error) {
	v := r.URL.Query()
	q := Query{Search: v.Get("search"), Uncategorized: v.Get("uncategorized") == "true"}
	for name, dest := range map[string]*civil.Date{"from": &q.From, "to": &q.To} {
		if raw := v.Get(name); raw != "" {
			d, err := civil.Parse(raw)
			if err != nil {
				return Query{}, httpx.BadRequest("invalid_date", "Revisa las fechas.")
			}
			*dest = d
		}
	}
	for _, k := range v["kind"] {
		if !validKind(k) {
			return Query{}, httpx.BadRequest("invalid_kind", "Revisa el tipo de movimiento.")
		}
		q.Kinds = append(q.Kinds, k)
	}
	for _, raw := range v["category_id"] {
		id, err := uuid.Parse(raw)
		if err != nil {
			return Query{}, httpx.BadRequest("invalid_category", "Esa categoría no existe.")
		}
		q.CategoryIDs = append(q.CategoryIDs, id)
	}
	if raw := v.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			return Query{}, httpx.BadRequest("invalid_limit", "No pudimos cargar los movimientos. Intenta otra vez.")
		}
		q.Limit = n
	}
	if raw := v.Get("cursor"); raw != "" {
		c, err := decodeCursor(raw)
		if err != nil {
			return Query{}, httpx.BadRequest("invalid_cursor", "No pudimos cargar más movimientos. Intenta otra vez.")
		}
		q.Before = &c
	}
	return q, nil
}

func validKind(k string) bool {
	switch k {
	case store.KindIncome, store.KindExpense, store.KindRefund, store.KindFee,
		store.KindInterest, store.KindTransfer, store.KindTrade, store.KindLoan:
		return true
	}
	return false
}

// updateRequest changes what a movement means. Every field is optional;
// category_id is raw so that null (clear) and absent (leave alone) differ.
type updateRequest struct {
	CategoryID json.RawMessage `json:"category_id"`
	Note       *string         `json:"note"`
	Transfer   *bool           `json:"transfer"`
	// LoanPerson says the line is money lent to them, or given back; ""
	// says it is not a loan.
	LoanPerson *string `json:"loan_person"`
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var body updateRequest
	if err := httpx.Decode(w, r, &body); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Fail(w, r, translate(ErrNotFound))
		return
	}
	userID := identity.MustFromContext(r.Context())
	ctx := r.Context()

	e, err := h.svc.Get(ctx, userID, id)
	if err != nil {
		httpx.Fail(w, r, translate(err))
		return
	}
	// Refused before anything is written, so a request that also sets a
	// category does not half apply.
	if body.Transfer != nil && e.Origin == store.OriginCapture {
		httpx.Fail(w, r, translate(ErrCaptureNotTransfer))
		return
	}
	lends := body.LoanPerson != nil && strings.TrimSpace(*body.LoanPerson) != ""
	if lends && (e.Origin == store.OriginCapture || e.Kind == store.KindTrade ||
		(body.Transfer != nil && *body.Transfer)) {
		httpx.Fail(w, r, translate(ErrCannotBeLoan))
		return
	}
	if len(body.CategoryID) > 0 {
		var raw *string
		if err := json.Unmarshal(body.CategoryID, &raw); err != nil {
			httpx.Fail(w, r, httpx.Invalid(map[string]string{"category_id": "La categoría no es válida."}))
			return
		}
		var cat *uuid.UUID
		if raw != nil {
			parsed, err := uuid.Parse(*raw)
			if err != nil {
				httpx.Fail(w, r, httpx.Invalid(map[string]string{"category_id": "La categoría no es válida."}))
				return
			}
			cat = &parsed
		}
		if e, err = h.svc.SetCategory(ctx, userID, id, cat, "user"); err != nil {
			httpx.Fail(w, r, translate(err))
			return
		}
	}
	if body.Note != nil {
		if e, err = h.svc.SetNote(ctx, userID, id, *body.Note); err != nil {
			httpx.Fail(w, r, translate(err))
			return
		}
	}
	if body.Transfer != nil {
		if e, err = h.svc.SetTransfer(ctx, userID, id, *body.Transfer); err != nil {
			httpx.Fail(w, r, translate(err))
			return
		}
	}
	// After the transfer, so a line can go from one to the other in one request.
	if body.LoanPerson != nil {
		if e, err = h.svc.SetLoan(ctx, userID, id, *body.LoanPerson); err != nil {
			httpx.Fail(w, r, translate(err))
			return
		}
	}
	httpx.JSON(w, r, http.StatusOK, NewView(e))
}

func translate(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return httpx.NotFound("entry_not_found", "El movimiento no existe.").WithCause(err)
	case errors.Is(err, ErrNoteTooLong):
		return httpx.Invalid(map[string]string{"note": "La nota admite como máximo 500 caracteres."}).WithCause(err)
	case errors.Is(err, ErrCaptureNotTransfer):
		return httpx.Unprocessable("capture_not_transfer",
			"Una compra anotada no puede ser una transferencia.").WithCause(err)
	case errors.Is(err, ErrCannotBeLoan):
		return httpx.Unprocessable("not_a_loan", "Este movimiento no puede ser un préstamo.").WithCause(err)
	case errors.Is(err, ErrPersonInvalid):
		return httpx.Invalid(map[string]string{"loan_person": "El nombre admite como máximo 60 caracteres."}).WithCause(err)
	default:
		return categories.TranslateError(err)
	}
}

func encodeCursor(c store.EntryCursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.BookedOn.String() + "|" + c.ID.String()))
}

func decodeCursor(s string) (store.EntryCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return store.EntryCursor{}, err
	}
	day, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return store.EntryCursor{}, errors.New("malformed cursor")
	}
	d, err := civil.Parse(day)
	if err != nil {
		return store.EntryCursor{}, err
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return store.EntryCursor{}, err
	}
	return store.EntryCursor{BookedOn: d, ID: u}, nil
}

// PageView is one page of movements.
type PageView struct {
	Entries    []View `json:"entries"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

// View is a movement on the wire.
type View struct {
	ID        uuid.UUID    `json:"id"`
	AccountID uuid.UUID    `json:"account_id"`
	BookedOn  civil.Date   `json:"booked_on"`
	PostedOn  *civil.Date  `json:"posted_on,omitempty"`
	BookedAt  *time.Time   `json:"booked_at,omitempty"`
	Amount    money.Amount `json:"amount"`
	// Kind is what the movement counts as; ImportedKind is what the
	// importer decided, shown when the owner or a rule overrode it.
	Kind           string        `json:"kind"`
	ImportedKind   string        `json:"imported_kind"`
	Description    string        `json:"description"`
	BankRef        string        `json:"bank_ref,omitempty"`
	BankCategory   string        `json:"bank_category,omitempty"`
	BankBalance    *money.Amount `json:"bank_balance,omitempty"`
	CategoryID     *uuid.UUID    `json:"category_id,omitempty"`
	CategorySource *string       `json:"category_source,omitempty"`
	Note           string        `json:"note,omitempty"`
	// LoanPerson is, on a loan, who it was lent to or came back from.
	LoanPerson string `json:"loan_person,omitempty"`
	// Origin is "statement" for a printed line and "capture" for a purchase
	// the owner noted that no statement has printed yet: it counts as
	// spending but is not in the balance. CaptureSource says how it was
	// noted first: "shortcut", "manual" or "agent".
	Origin        string `json:"origin,omitempty"`
	CaptureSource string `json:"capture_source,omitempty"`
	// Noted is, on a printed line from the movement lists, the purchase the
	// owner noted that was linked to it: what lets the line say what they
	// called it, and undo the link (DELETE /api/captures/{capture_id}/link).
	Noted *NotedView `json:"noted,omitempty"`
	// RuleHint is the text a rule made from this movement would match: the
	// shop its description names, without card, city or order number.
	// RuleHintPerson says it names a person paid or paying by phone instead,
	// whom a rule only fits for something fixed.
	RuleHint       string `json:"rule_hint,omitempty"`
	RuleHintPerson bool   `json:"rule_hint_person,omitempty"`
}

// NotedView is the noted purchase a printed line turned out to be. Source is
// "shortcut", "manual" or "agent"; LinkedBy is "auto" or "user".
type NotedView struct {
	CaptureID uuid.UUID `json:"capture_id"`
	Merchant  string    `json:"merchant"`
	Source    string    `json:"source"`
	LinkedBy  string    `json:"linked_by"`
}

// NewView builds a movement's wire shape.
func NewView(e store.Entry) View {
	v := View{
		ID: e.ID, AccountID: e.AccountID, BookedOn: e.BookedOn, PostedOn: e.PostedOn, BookedAt: e.BookedAt,
		Amount: e.Amount.Amount(), Kind: e.EffectiveKind(), ImportedKind: e.Kind, Description: e.Description,
		BankRef: e.BankRef, BankCategory: e.BankCategory, CategoryID: e.CategoryID,
		CategorySource: e.CategorySource, Note: e.Note, LoanPerson: e.LoanPerson, Origin: e.Origin, CaptureSource: e.CaptureSource,
	}
	if e.BankBalance != nil {
		b := e.BankBalance.Amount()
		v.BankBalance = &b
	}
	v.RuleHint, v.RuleHintPerson = rules.SuggestText(e.Description)
	if n := e.Noted; n != nil {
		v.Noted = &NotedView{CaptureID: n.CaptureID, Merchant: n.Merchant, Source: n.Source, LinkedBy: n.LinkedBy}
	}
	return v
}

// NewViews builds a list of wire shapes.
func NewViews(list []store.Entry) []View {
	out := make([]View, 0, len(list))
	for _, e := range list {
		out = append(out, NewView(e))
	}
	return out
}
