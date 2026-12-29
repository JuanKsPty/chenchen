// Package summary gives another app of the owner's the totals of their money,
// and only totals: spending per day, what they set aside per month beside what
// they planned to, and their net worth (ADR-0006). No movement, shop, account
// or name ever leaves through it.
//
// It computes nothing of its own. Spending is what Gastos adds up, noted
// purchases included, the plan's saving is the plan's, and the net worth is
// the one Cuentas shows. What it adds is saying what is not known: a day no
// statement covers is left out, never sent as a zero.
package summary

import (
	"context"
	"errors"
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

// Summary is the owner's totals over a range.
type Summary struct {
	Days   []Day
	Months []Month
	// NetWorth is the last known one, whatever the range; nil when it is not
	// known.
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
		p, err := s.plan.Month(ctx, userID, m)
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
