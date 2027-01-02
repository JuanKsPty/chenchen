package summary

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/JuanKsPty/chenchen/api/internal/auth"
	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/httpx"
	"github.com/JuanKsPty/chenchen/api/internal/identity"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/plan"
)

// Handler serves the summary to the app that holds a service key, and the key
// itself to its owner.
type Handler struct {
	svc     *Service
	keys    *auth.ServiceKeys
	limiter *httpx.RateLimiter
}

func NewHandler(svc *Service, keys *auth.ServiceKeys, limiter *httpx.RateLimiter) *Handler {
	return &Handler{svc: svc, keys: keys, limiter: limiter}
}

// ServiceRoutes returns the /api/service subrouter. It takes no session, only a
// service key, which the handler checks, and it answers only to a caller on
// the same network, never through the public proxy.
func (h *Handler) ServiceRoutes() http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.DirectOnly)
	r.Use(httpx.RateLimit(h.limiter, "Demasiados pedidos. Espera un momento."))
	r.Get("/summary", h.summary)
	return r
}

// KeyRoutes returns the /api/service-key subrouter, for the owner behind their
// session.
func (h *Handler) KeyRoutes() http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.key)
	r.Post("/", h.createKey)
	r.Delete("/", h.revokeKey)
	return r
}

// number is an amount as a plain JSON number of dollars, written from its
// cents and never through a float. The rest of the API sends a money.Amount;
// this route's reader takes numbers.
type number money.Cents

func (n number) MarshalJSON() ([]byte, error) { return []byte(money.Cents(n).String()), nil }

type dayView struct {
	Day   civil.Date `json:"day"`
	Spend number     `json:"spend"`
	// PaidByOther is the part of spend on cards someone else pays.
	PaidByOther number `json:"paid_by_other"`
}

type monthView struct {
	Month   plan.Month `json:"month"`
	Saved   number     `json:"saved"`
	Planned *number    `json:"planned"`
}

type netWorthView struct {
	AsOf  civil.Date `json:"as_of"`
	Value number     `json:"value"`
}

type planView struct {
	Month    plan.Month `json:"month"`
	Free     number     `json:"free"`
	Spent    number     `json:"spent"`
	Left     number     `json:"left"`
	DaysLeft int        `json:"days_left"`
	// PerDay is null when nothing is left.
	PerDay *number `json:"per_day"`
}

type paymentView struct {
	Name   string     `json:"name"`
	Due    civil.Date `json:"due"`
	Amount number     `json:"amount"`
	Late   bool       `json:"late"`
}

type categoryView struct {
	Month plan.Month `json:"month"`
	// Name is null for what has no category.
	Name        *string `json:"name"`
	Spend       number  `json:"spend"`
	PaidByOther number  `json:"paid_by_other"`
}

// view is a Summary on the wire. Every list is always present.
type view struct {
	Days       []dayView      `json:"days"`
	Months     []monthView    `json:"months"`
	Plan       *planView      `json:"plan"`
	Payments   []paymentView  `json:"payments"`
	Categories []categoryView `json:"categories"`
	NetWorth   *netWorthView  `json:"net_worth"`
}

func newView(s Summary) view {
	v := view{Days: make([]dayView, 0, len(s.Days)), Months: make([]monthView, 0, len(s.Months)),
		Payments: make([]paymentView, 0, len(s.Payments)), Categories: make([]categoryView, 0, len(s.Categories))}
	for _, d := range s.Days {
		v.Days = append(v.Days, dayView{Day: d.Day, Spend: number(d.Spend), PaidByOther: number(d.PaidByOther)})
	}
	for _, m := range s.Months {
		v.Months = append(v.Months, monthView{Month: m.Month, Saved: number(m.Saved), Planned: (*number)(m.Planned)})
	}
	if f := s.Free; f != nil {
		v.Plan = &planView{Month: f.Month, Free: number(f.Free), Spent: number(f.Spent), Left: number(f.Left),
			DaysLeft: f.DaysLeft, PerDay: (*number)(f.PerDay)}
	}
	for _, p := range s.Payments {
		v.Payments = append(v.Payments, paymentView{Name: p.Name, Due: p.Due, Amount: number(p.Amount), Late: p.Late})
	}
	for _, c := range s.Categories {
		cv := categoryView{Month: c.Month, Spend: number(c.Spend), PaidByOther: number(c.PaidByOther)}
		if c.Name != "" {
			cv.Name = &c.Name
		}
		v.Categories = append(v.Categories, cv)
	}
	if s.NetWorth != nil {
		v.NetWorth = &netWorthView{AsOf: s.NetWorth.Day, Value: number(s.NetWorth.Total())}
	}
	return v
}

func (h *Handler) summary(w http.ResponseWriter, r *http.Request) {
	userID, err := h.keys.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		httpx.Fail(w, r, translate(err))
		return
	}
	from, fromErr := civil.Parse(r.URL.Query().Get("from"))
	to, toErr := civil.Parse(r.URL.Query().Get("to"))
	if fromErr != nil || toErr != nil {
		httpx.Fail(w, r, translate(ErrInvalidRange))
		return
	}
	s, err := h.svc.Of(r.Context(), userID, from, to)
	if err != nil {
		httpx.Fail(w, r, translate(err))
		return
	}
	httpx.JSON(w, r, http.StatusOK, newView(s))
}

func translate(err error) error {
	switch {
	case errors.Is(err, auth.ErrServiceKeyInvalid):
		return httpx.Unauthorized("La clave de servicio no es válida.").WithCause(err)
	case errors.Is(err, ErrInvalidRange):
		return httpx.BadRequest("invalid_date", "Revisa las fechas.").WithCause(err)
	case errors.Is(err, ErrRangeTooLong):
		return httpx.BadRequest("range_too_long", "Pide 366 días como máximo.").WithCause(err)
	default:
		return err
	}
}

// keyView is what the owner may know of their key: never the key.
type keyView struct {
	Hint       string     `json:"hint"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// newKeyView is a key just made: the only answer that ever carries one.
type newKeyView struct {
	Key       string    `json:"key"`
	Hint      string    `json:"hint"`
	CreatedAt time.Time `json:"created_at"`
}

func (h *Handler) key(w http.ResponseWriter, r *http.Request) {
	k, ok, err := h.keys.Current(r.Context(), identity.MustFromContext(r.Context()))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var v *keyView
	if ok {
		v = &keyView{Hint: k.Hint, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt}
	}
	httpx.JSON(w, r, http.StatusOK, map[string]*keyView{"key": v})
}

func (h *Handler) createKey(w http.ResponseWriter, r *http.Request) {
	key, made, err := h.keys.Create(r.Context(), identity.MustFromContext(r.Context()))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, r, http.StatusCreated, newKeyView{Key: key, Hint: made.Hint, CreatedAt: made.CreatedAt})
}

func (h *Handler) revokeKey(w http.ResponseWriter, r *http.Request) {
	if err := h.keys.Revoke(r.Context(), identity.MustFromContext(r.Context())); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.NoContent(w)
}
