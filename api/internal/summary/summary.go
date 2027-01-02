// Package summary gives another app of the owner's the totals of their money,
// and only totals: spending per day and per category, what they set aside per
// month beside what they planned to, what the month's plan leaves free, the
// payments still to go out and their net worth (ADR-0006, ADR-0009). The only
// names that leave through it are those of a category and of a payment of the
// plan, as Plan shows them: one added from a suggestion keeps the text its
// bank prints until the owner renames it. No movement or account ever leaves.
//
// It computes nothing of its own. Spending is what Gastos adds up, noted
// purchases included, what is free and what is to be paid are the plan's, and
// the net worth is the one Cuentas shows. What it adds is saying what is not
// known: a day no statement covers is left out, never sent as a zero.
package summary

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/JuanKsPty/chenchen/api/internal/accounts"
	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/plan"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// MaxDays is the longest range one summary covers: a year and its leap day.
const MaxDays = 366

// PaymentDays is how far ahead a payment is said to be coming.
const PaymentDays = 30

// CategoryMonths is how many months are broken down by category: the last one
// any statement covers and, to read it against, the one before.
const CategoryMonths = 2

var (
	// ErrInvalidRange means the range has no start or no end, or ends before
	// it starts.
	ErrInvalidRange = errors.New("summary: a range needs a start and an end after it")
	// ErrRangeTooLong means the range is longer than MaxDays.
	ErrRangeTooLong = errors.New("summary: the range is too long")
)

// Day is what was spent on a day a statement covers. Refunds take away from
// it, as in Gastos, so a day of refunds alone is negative.
type Day struct {
	Day   civil.Date
	Spend money.Cents
	// PaidByOther is the part of Spend on cards someone else pays.
	PaidByOther money.Cents
}

// Month is a whole month up to today, however little of it the range covers:
// half a month's saving would pass for all of it.
type Month struct {
	Month plan.Month
	// Saved is what reached the owner's savings and brokerage accounts as
	// transfers, net of what left them the same way.
	Saved money.Cents
	// Planned is what the month's plan sets aside; nil when it has no plan.
	Planned *money.Cents
}

// Free is what the current month's plan leaves to spend, as Plan shows it.
type Free struct {
	Month plan.Month
	// Free is what the plan leaves, Spent what already went out of it and Left
	// the rest, which is negative once more went out than was free.
	Free, Spent, Left money.Cents
	// DaysLeft counts today. PerDay is Left over them; nil when nothing is left.
	DaysLeft int
	PerDay   *money.Cents
}

// Payment is a planned payment still to go out.
type Payment struct {
	// Name is the one it has in the plan.
	Name   string
	Due    civil.Date
	Amount money.Cents
	// Late says its day passed and no movement has paid it, as far as the
	// statements tell.
	Late bool
}

// Category is what a month spent in a top-level category and its children.
type Category struct {
	Month plan.Month
	// Name is empty for what has no category.
	Name string
	// PaidByOther is the part of Spend on cards someone else pays.
	Spend, PaidByOther money.Cents
}

// Summary is the owner's totals over a range. Only Days and Months depend on
// the range: the rest is how things stand today.
type Summary struct {
	Days   []Day
	Months []Month
	// Free is nil when the month has no plan, or one that expects no income:
	// nothing can be free of an income nobody wrote.
	Free *Free
	// Payments are the ones due from here to PaymentDays ahead and the late
	// ones, by day.
	Payments []Payment
	// Categories are the last CategoryMonths months any statement covers, the
	// latest first and the largest first within each.
	Categories []Category
	// NetWorth is the last known one; nil when it is not known.
	NetWorth *accounts.HistoryPoint
}

// Service reads summaries.
type Service struct {
	db       *store.DB
	accounts *accounts.Service
	plan     *plan.Service
	now      func() time.Time
}

func NewService(db *store.DB, accountsSvc *accounts.Service, planSvc *plan.Service) *Service {
	return &Service{db: db, accounts: accountsSvc, plan: planSvc, now: time.Now}
}

// Of is the user's summary from from to to, both inclusive. Nothing after
// today in Panama is in it.
//
// A month is in it when a statement covers some day of it, or a transfer
// reached or left the owner's savings: otherwise what was set aside is as
// unknown as what was spent.
func (s *Service) Of(ctx context.Context, userID uuid.UUID, from, to civil.Date) (Summary, error) {
	if from.IsZero() || to.IsZero() || to.Before(from) {
		return Summary{}, ErrInvalidRange
	}
	if from.AddDays(MaxDays - 1).Before(to) {
		return Summary{}, ErrRangeTooLong
	}
	var out Summary
	if known, ok, err := s.accounts.LastKnown(ctx, userID); err != nil {
		return Summary{}, err
	} else if ok {
		out.NetWorth = &known
	}
	today := civil.Of(s.now().In(civil.Panama))
	if err := s.ahead(ctx, userID, today, &out); err != nil {
		return Summary{}, err
	}
	var err error
	if out.Categories, err = s.categories(ctx, userID, today); err != nil {
		return Summary{}, err
	}
	if to.After(today) {
		to = today
	}
	if to.Before(from) {
		return out, nil
	}

	first, last := plan.MonthOf(from), plan.MonthOf(to)
	end := last.Last()
	if end.After(today) {
		end = today
	}
	q := s.db.Q()
	covered, err := q.StatementDays(ctx, userID, first.First(), end)
	if err != nil {
		return Summary{}, err
	}
	flow, err := q.Flow(ctx, userID, nil, from, to, false)
	if err != nil {
		return Summary{}, err
	}
	spent := make(map[civil.Date]store.FlowPoint, len(flow))
	for _, p := range flow {
		spent[p.Day] = p
	}
	known := map[plan.Month]bool{}
	for _, d := range covered {
		known[plan.MonthOf(d)] = true
		if !d.Before(from) && !d.After(to) {
			out.Days = append(out.Days, Day{Day: d, Spend: spent[d].Out, PaidByOther: spent[d].OutByOther})
		}
	}

	inflows, err := q.PlanInflows(ctx, userID, first.First(), end)
	if err != nil {
		return Summary{}, err
	}
	saved := map[plan.Month]money.Cents{}
	for _, in := range inflows {
		m := plan.MonthOf(in.Month)
		known[m] = true
		saved[m] += in.Net
	}
	for m := first; !m.After(last); m = m.AddMonths(1) {
		if !known[m] {
			continue
		}
		p, err := s.plan.MonthAt(ctx, userID, m, today)
		if err != nil {
			return Summary{}, err
		}
		month := Month{Month: m, Saved: saved[m]}
		if p.Planned {
			month.Planned = &p.Summary.Savings
		}
		out.Months = append(out.Months, month)
	}
	return out, nil
}

// ahead reads what the plan says of the current month and of the payments
// coming: what is left to spend, and what is still to go out.
func (s *Service) ahead(ctx context.Context, userID uuid.UUID, today civil.Date, out *Summary) error {
	current, until := plan.MonthOf(today), today.AddDays(PaymentDays)
	for m := current; !m.After(plan.MonthOf(until)); m = m.AddMonths(1) {
		p, err := s.plan.MonthAt(ctx, userID, m, today)
		if err != nil {
			return err
		}
		if m == current && p.Planned && p.Summary.Income > 0 {
			out.Free = &Free{Month: m, Free: p.Summary.Free, Spent: p.Summary.Spent, Left: p.Summary.Left,
				DaysLeft: p.Summary.DaysLeft, PerDay: p.Summary.PerDay}
		}
		for _, line := range p.Fixed {
			waiting := line.Status == plan.StatusUpcoming || line.Status == plan.StatusLate
			if waiting && !line.Due().After(until) {
				out.Payments = append(out.Payments, Payment{Name: line.Item.Name, Due: line.Due(), Amount: line.Committed,
					Late: line.Status == plan.StatusLate})
			}
		}
	}
	return nil
}

// categories breaks down by category the last CategoryMonths months a
// statement covers some day of. Where none does, what was spent is not known.
func (s *Service) categories(ctx context.Context, userID uuid.UUID, today civil.Date) ([]Category, error) {
	q := s.db.Q()
	covered, err := q.StatementDays(ctx, userID, today.AddDays(1-MaxDays), today)
	if err != nil {
		return nil, err
	}
	var months []plan.Month
	for _, d := range slices.Backward(covered) {
		if m := plan.MonthOf(d); !slices.Contains(months, m) {
			months = append(months, m)
		}
		if len(months) == CategoryMonths {
			break
		}
	}
	if len(months) == 0 {
		return nil, nil
	}
	list, err := q.CategoriesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]store.Category, len(list))
	for _, c := range list {
		byID[c.ID] = c
	}
	// top is the name a movement's spending goes under: its category's parent's,
	// or its own when it has none.
	top := func(id *uuid.UUID) string {
		if id == nil {
			return ""
		}
		c := byID[*id]
		if c.ParentID != nil {
			c = byID[*c.ParentID]
		}
		return c.Name
	}
	var out []Category
	for _, m := range months {
		to := m.Last()
		if to.After(today) {
			to = today
		}
		byName := map[string]*Category{}
		for _, payer := range []store.Payer{store.PayerOwner, store.PayerOther} {
			totals, err := q.TotalsByCategory(ctx, store.EntryFilter{UserID: userID, From: m.First(), To: to,
				Kinds: store.SpendKinds, Payer: payer})
			if err != nil {
				return nil, err
			}
			for _, t := range totals {
				name := top(t.CategoryID)
				c, ok := byName[name]
				if !ok {
					c = &Category{Month: m, Name: name}
					byName[name] = c
				}
				// Stored spending is negative.
				c.Spend -= t.Total
				if payer == store.PayerOther {
					c.PaidByOther -= t.Total
				}
			}
		}
		first := len(out)
		for _, c := range byName {
			if c.Spend != 0 || c.PaidByOther != 0 {
				out = append(out, *c)
			}
		}
		slices.SortFunc(out[first:], func(a, b Category) int {
			return cmp.Or(cmp.Compare(b.Spend, a.Spend), cmp.Compare(a.Name, b.Name))
		})
	}
	return out, nil
}
