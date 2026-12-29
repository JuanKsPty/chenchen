package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/JuanKsPty/chenchen/api/internal/accounts"
	"github.com/JuanKsPty/chenchen/api/internal/categories"
	"github.com/JuanKsPty/chenchen/api/internal/civil"
	"github.com/JuanKsPty/chenchen/api/internal/investments"
	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/proposals"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

// The analyst's tools: reports over the owner's movements, and proposals.
//
// A propose_* tool never changes anything. It checks the change and stores it
// for the owner, who applies or discards it from a card in the chat.
const (
	ToolListCategories     = "list_categories"
	ToolSpending           = "spending_by_category"
	ToolCashFlow           = "cash_flow"
	ToolNetWorthHistory    = "net_worth_history"
	ToolExplainDrift       = "explain_drift"
	ToolTransferSuggest    = "list_transfer_suggestions"
	ToolPortfolio          = "get_portfolio"
	ToolListRules          = "list_rules"
	ToolListLoans          = "list_loans"
	ToolProposeCategory    = "propose_recategorize"
	ToolProposeNote        = "propose_note"
	ToolProposeRule        = "propose_rule"
	ToolProposeTransfer    = "propose_transfer_decision"
	ToolProposeCheckpoint  = "propose_checkpoint"
	proposalPendingMessage = "La persona verá una tarjeta para aplicarla o descartarla. " +
		"Todavía no se ha hecho nada: no digas que ya está hecho."
	remoteProposalPendingMessage = "La persona la verá en chenchén para aplicarla o descartarla. " +
		"Todavía no se ha hecho nada: no digas que ya está hecho."
)

type periodArgs struct {
	From string `json:"from,omitempty" jsonschema:"first day, YYYY-MM-DD, inclusive. Defaults to the first of this month."`
	To   string `json:"to,omitempty" jsonschema:"last day, YYYY-MM-DD, inclusive. Defaults to today."`
}

type historyArgs struct {
	Months    int    `json:"months,omitempty" jsonschema:"how many months back, 1 to 36. Defaults to 12."`
	AccountID string `json:"account_id,omitempty" jsonschema:"one account's balance alone, from list_accounts. Defaults to the whole net worth."`
}

type historyRow struct {
	Day      string `json:"day" jsonschema:"YYYY-MM-DD: the last day of a month, or today for the last row"`
	Assets   string `json:"assets" jsonschema:"what the bank accounts and a broker's cash hold, in dollars"`
	Owed     string `json:"owed" jsonschema:"what the cards owe, in dollars, positive"`
	Holdings string `json:"holdings" jsonschema:"what a broker's positions were worth, in dollars"`
	Total    string `json:"total" jsonschema:"assets minus owed plus holdings, in dollars"`
	Partial  bool   `json:"partial" jsonschema:"some account had nothing to read that day (no statement yet, no starting balance, positions never synced) and is left out of it"`
}

type historyResult struct {
	Points []historyRow `json:"points" jsonschema:"oldest first; months before any statement are left out"`
	Note   string       `json:"note"`
}

type spendingArgs struct {
	periodArgs
	Income bool `json:"income,omitempty" jsonschema:"true for income by category instead of spending"`
}

type categoryRow struct {
	CategoryID string `json:"category_id,omitempty"`
	Name       string `json:"name"`
	Total      string `json:"total" jsonschema:"in dollars, positive"`
	Count      int    `json:"count"`
}

type spendingResult struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Total string `json:"total"`
	// PaidByOther is absent for income.
	PaidByOther string        `json:"paid_by_other,omitempty" jsonschema:"the part of total on cards someone else pays, in dollars: the owner's spending, but not out of their money"`
	Categories  []categoryRow `json:"categories"`
	Note        string        `json:"note"`
}

type flowRow struct {
	Month          string `json:"month" jsonschema:"YYYY-MM"`
	In             string `json:"in" jsonschema:"income, in dollars"`
	Out            string `json:"out" jsonschema:"spending, in dollars"`
	OutPaidByOther string `json:"out_paid_by_other" jsonschema:"the part of out on cards someone else pays, in dollars: it never left the owner's money"`
}

type flowResult struct {
	Months []flowRow `json:"months"`
	Note   string    `json:"note"`
}

type categoriesResult struct {
	Categories []categoryOption `json:"categories"`
}

type categoryOption struct {
	ID   string `json:"id"`
	Name string `json:"name" jsonschema:"a child category is shown as Padre › Hija"`
	Kind string `json:"kind" jsonschema:"income or expense"`
}

type accountArgs struct {
	AccountID string `json:"account_id" jsonschema:"the account, from list_accounts"`
}

type driftCheck struct {
	AsOf       string `json:"as_of"`
	Source     string `json:"source" jsonschema:"statement_opening, statement_closing, broker or manual"`
	Stated     string `json:"stated"`
	Computed   string `json:"computed"`
	Difference string `json:"difference" jsonschema:"stated minus computed"`
	Matches    bool   `json:"matches" jsonschema:"whether it matches the bank: a difference of 0.00, or of at most 0.01 when the broker stated it, since IBKR keeps cash in fractions of a cent"`
}

type driftResult struct {
	Account    string       `json:"account"`
	Anchored   bool         `json:"anchored"`
	Opening    string       `json:"opening" jsonschema:"the derived balance before the first imported movement"`
	Checks     []driftCheck `json:"checks"`
	Gaps       []string     `json:"gaps,omitempty" jsonschema:"statements that start more than a day after the previous one ends: movements in between were never imported"`
	FirstBreak *movementRef `json:"first_break,omitempty" jsonschema:"the movement where the running balance first stops matching the bank's printed balance"`
	Note       string       `json:"note,omitempty"`
}

type movementRef struct {
	ID          string `json:"id"`
	Date        string `json:"date"`
	Description string `json:"description"`
	Amount      string `json:"amount"`
	BankBalance string `json:"bank_balance,omitempty"`
	Difference  string `json:"difference,omitempty" jsonschema:"bank balance minus computed"`
}

type suggestionsResult struct {
	Pairs []pairRow `json:"pairs"`
	Note  string    `json:"note,omitempty"`
}

type pairRow struct {
	Out movementRef `json:"out" jsonschema:"the side money left"`
	In  movementRef `json:"in" jsonschema:"the side money arrived"`
}

type portfolioResult struct {
	Holdings   string        `json:"holdings"`
	Positions  []positionRow `json:"positions"`
	LastSync   string        `json:"last_sync,omitempty"`
	SyncStatus string        `json:"sync_status" jsonschema:"never, ok or error"`
	SyncError  string        `json:"sync_error,omitempty"`
}

type positionRow struct {
	Symbol      string  `json:"symbol"`
	Quantity    float64 `json:"quantity"`
	MarketValue string  `json:"market_value,omitempty"`
	CostBasis   string  `json:"cost_basis,omitempty"`
	AsOf        string  `json:"as_of"`
}

type rulesResult struct {
	Rules []ruleRow `json:"rules"`
}

type ruleRow struct {
	MatchText string `json:"match_text"`
	Category  string `json:"category,omitempty"`
	Transfer  bool   `json:"transfer"`
}

type proposeCategoryArgs struct {
	EntryID    string `json:"entry_id" jsonschema:"the movement's id, from list_movements"`
	CategoryID string `json:"category_id,omitempty" jsonschema:"the category's id, from list_categories"`
	Transfer   *bool  `json:"transfer,omitempty" jsonschema:"true if it is a transfer between the owner's own accounts, false if it is not"`
}

type proposeNoteArgs struct {
	EntryID string `json:"entry_id" jsonschema:"the movement's id, from list_movements"`
	Note    string `json:"note" jsonschema:"up to 500 characters; empty removes the note"`
}

type proposeRuleArgs struct {
	MatchText       string `json:"match_text" jsonschema:"text the movement's description contains, up to 60 characters"`
	CategoryID      string `json:"category_id,omitempty" jsonschema:"the category's id, from list_categories"`
	Transfer        bool   `json:"transfer,omitempty" jsonschema:"matching movements are transfers between the owner's accounts"`
	ApplyToExisting bool   `json:"apply_to_existing,omitempty" jsonschema:"also file the movements already imported"`
}

type proposeTransferArgs struct {
	OutEntryID string `json:"out_entry_id" jsonschema:"the movement money left, negative"`
	InEntryID  string `json:"in_entry_id" jsonschema:"the movement money arrived, the same amount positive"`
	Confirm    bool   `json:"confirm" jsonschema:"true to confirm it is one transfer, false to dismiss the suggestion"`
}

type proposeCheckpointArgs struct {
	AccountID string `json:"account_id" jsonschema:"the account, from list_accounts"`
	AsOf      string `json:"as_of" jsonschema:"the day the balance is at the close of, YYYY-MM-DD"`
	Balance   string `json:"balance" jsonschema:"in dollars, signed from the owner's view: for a card that owes 14.30 pass -14.30"`
	Note      string `json:"note,omitempty"`
}

type proposalResult struct {
	ProposalID string `json:"proposal_id"`
	Kind       string `json:"kind"`
	Summary    string `json:"summary"`
	Status     string `json:"status"`
	Note       string `json:"note"`
}

// addAnalystReads adds the reports both servers share, the month's plan
// among them.
func addAnalystReads(server *mcp.Server, deps Deps, userID uuid.UUID) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolListCategories,
		Description: "Lista las categorías de la persona con su id. Úsala antes de poner o proponer una categoría o una regla.",
		Annotations: reading("Ver categorías"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, categoriesResult, error) {
		names, list, err := categoryNames(ctx, deps.Categories, userID)
		if err != nil {
			return nil, categoriesResult{}, err
		}
		out := categoriesResult{Categories: make([]categoryOption, 0, len(list))}
		for _, c := range list {
			out.Categories = append(out.Categories, categoryOption{ID: c.ID.String(), Name: names[c.ID], Kind: string(c.Kind)})
		}
		sort.Slice(out.Categories, func(i, j int) bool { return out.Categories[i].Name < out.Categories[j].Name })
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolSpending,
		Description: "Suma el gasto (o el ingreso) de la persona por categoría en un período, en todas sus cuentas. " +
			"Las transferencias entre sus cuentas, los pagos de tarjeta y la compraventa de valores no cuentan. " +
			"Incluye las compras que la persona anotó y que su estado de cuenta todavía no trae.",
		Annotations: reading("Gasto por categoría"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args spendingArgs) (*mcp.CallToolResult, spendingResult, error) {
		from, to, err := period(args.periodArgs)
		if err != nil {
			return nil, spendingResult{}, err
		}
		totals := deps.Reports.Spending
		if args.Income {
			totals = deps.Reports.Income
		}
		rows, err := totals(ctx, userID, from, to, nil)
		if err != nil {
			return nil, spendingResult{}, err
		}
		names, _, err := categoryNames(ctx, deps.Categories, userID)
		if err != nil {
			return nil, spendingResult{}, err
		}
		out := spendingResult{From: from.String(), To: to.String(), Categories: []categoryRow{},
			Note: "Un reembolso resta del gasto de su categoría."}
		var sum money.Cents
		for _, r := range rows {
			row := categoryRow{Name: "Sin categoría", Total: r.Total.String(), Count: r.Count}
			if r.CategoryID != nil {
				row.CategoryID = r.CategoryID.String()
				row.Name = names[*r.CategoryID]
			}
			sum += r.Total
			out.Categories = append(out.Categories, row)
		}
		out.Total = sum.String()
		if !args.Income {
			byOther, err := deps.Reports.SpentByOther(ctx, userID, from, to)
			if err != nil {
				return nil, spendingResult{}, err
			}
			out.PaidByOther = byOther.String()
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolCashFlow,
		Description: "Ingresos y gastos de la persona por mes en un período. Sin transferencias entre sus cuentas. " +
			"El gasto incluye las compras que la persona anotó y que su estado de cuenta todavía no trae.",
		Annotations: reading("Ingresos y gastos por mes"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args periodArgs) (*mcp.CallToolResult, flowResult, error) {
		if args.From == "" {
			today := civil.Of(time.Now().In(civil.Panama))
			args.From = civil.Date{Year: today.Year, Month: today.Month, Day: 1}.AddDays(-150).String()
		}
		from, to, err := period(args)
		if err != nil {
			return nil, flowResult{}, err
		}
		points, err := deps.Reports.Flow(ctx, userID, from, to, true)
		if err != nil {
			return nil, flowResult{}, err
		}
		out := flowResult{Months: make([]flowRow, 0, len(points)), Note: "in y out en dólares positivos."}
		for _, p := range points {
			out.Months = append(out.Months, flowRow{Month: p.Day.String()[:7], In: p.In.String(), Out: p.Out.String(),
				OutPaidByOther: p.OutByOther.String()})
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolNetWorthHistory,
		Description: "El patrimonio neto de la persona al cierre de cada mes y hoy: lo que tiene, lo que debe y sus inversiones. " +
			"Con account_id, el saldo de esa cuenta sola. Úsala cuando pregunte cómo le ha ido, si está ahorrando o cuánto " +
			"ha crecido su patrimonio.",
		Annotations: reading("Patrimonio mes a mes"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args historyArgs) (*mcp.CallToolResult, historyResult, error) {
		if args.Months < 0 || args.Months > accounts.MaxHistoryMonths {
			return nil, historyResult{}, fmt.Errorf("months va de 1 a %d", accounts.MaxHistoryMonths)
		}
		var only *uuid.UUID
		if args.AccountID != "" {
			id, err := parseID(args.AccountID, "account_id", "list_accounts")
			if err != nil {
				return nil, historyResult{}, err
			}
			only = &id
		}
		points, err := deps.Accounts.History(ctx, userID, args.Months, only)
		if err != nil {
			return nil, historyResult{}, toolError(err)
		}
		out := historyResult{Points: make([]historyRow, 0, len(points)),
			Note: "Montos en dólares. Un día partial no es todo el patrimonio: dilo si comparas con él."}
		for _, p := range points {
			out.Points = append(out.Points, historyRow{Day: p.Day.String(), Assets: p.Assets.String(),
				Owed: (-p.Liabilities).String(), Holdings: p.Holdings.String(), Total: p.Total().String(),
				Partial: p.Partial})
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolExplainDrift,
		Description: "Explica por qué el saldo de una cuenta no cuadra con el del banco: cada saldo declarado contra el calculado, " +
			"los huecos entre estados de cuenta y el primer movimiento donde deja de cuadrar.",
		Annotations: reading("Por qué no cuadra"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args accountArgs) (*mcp.CallToolResult, driftResult, error) {
		id, err := parseID(args.AccountID, "account_id", "list_accounts")
		if err != nil {
			return nil, driftResult{}, err
		}
		rec, err := deps.Accounts.Reconcile(ctx, userID, id)
		if err != nil {
			return nil, driftResult{}, toolError(err)
		}
		out := driftResult{Account: rec.Account.DisplayName, Anchored: rec.Account.Anchored, Opening: rec.Opening.String(),
			Checks: []driftCheck{}}
		switch {
		case rec.Account.PaidByOther:
			// Kept by hand: nothing printed reaches it, so there is nothing
			// to match and no starting balance to ask for. It has no bank's
			// name either, only the one the owner gave it.
			out.Account = rec.Account.Alias
			out.Note = "Esta tarjeta la paga otra persona: no lleva saldo ni estados, así que no tiene nada que cuadrar. " +
				untrustedDataNote
		case !rec.Account.Anchored:
			out.Note = "La cuenta no tiene saldo inicial: ingresa el saldo de un estado de cuenta con propose_checkpoint."
		}
		for _, c := range rec.Checks {
			out.Checks = append(out.Checks, driftCheck{AsOf: c.Checkpoint.AsOf.String(), Source: c.Checkpoint.Source,
				Stated: c.Checkpoint.Balance.String(), Computed: c.Computed.String(), Difference: c.Difference().String(),
				Matches: c.Matches()})
		}
		for _, st := range rec.Statements {
			if st.Gap {
				out.Gaps = append(out.Gaps, fmt.Sprintf("%s a %s", st.Statement.PeriodStart, st.Statement.PeriodEnd))
			}
		}
		if rec.FirstBreak != nil {
			for _, l := range rec.Lines {
				if l.Entry.ID == *rec.FirstBreak {
					ref := ref(l.Entry)
					if l.Difference != nil {
						ref.Difference = l.Difference.String()
					}
					out.FirstBreak = &ref
					out.Note = untrustedDataNote
				}
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolTransferSuggest,
		Description: "Lista pares de movimientos que parecen una sola transferencia entre cuentas de la persona " +
			"(por ejemplo, el pago de la tarjeta desde su cuenta) y que nadie ha decidido todavía.",
		Annotations: reading("Transferencias por confirmar"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, suggestionsResult, error) {
		list, err := deps.Transfers.Suggestions(ctx, userID)
		if err != nil {
			return nil, suggestionsResult{}, err
		}
		out := suggestionsResult{Pairs: make([]pairRow, 0, len(list))}
		for _, c := range list {
			out.Pairs = append(out.Pairs, pairRow{Out: ref(c.Out), In: ref(c.In)})
		}
		if len(list) > 0 {
			out.Note = untrustedDataNote
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolPortfolio,
		Description: "Las posiciones de una cuenta de IBKR a valor de mercado y cómo fue su última sincronización.",
		Annotations: reading("Ver inversiones"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args accountArgs) (*mcp.CallToolResult, portfolioResult, error) {
		id, err := parseID(args.AccountID, "account_id", "list_accounts")
		if err != nil {
			return nil, portfolioResult{}, err
		}
		p, err := deps.Investments.Portfolio(ctx, userID, id)
		if err != nil {
			return nil, portfolioResult{}, investmentsError(err)
		}
		out := portfolioResult{Holdings: p.Holdings.String(), Positions: make([]positionRow, 0, len(p.Positions)), SyncStatus: "never"}
		for _, pos := range p.Positions {
			row := positionRow{Symbol: pos.Symbol, Quantity: pos.Quantity, AsOf: pos.AsOf.String()}
			if pos.MarketValue != nil {
				row.MarketValue = pos.MarketValue.String()
			}
			if pos.CostBasis != nil {
				row.CostBasis = pos.CostBasis.String()
			}
			out.Positions = append(out.Positions, row)
		}
		if link, err := deps.Investments.LinkStatus(ctx, userID, id); err == nil {
			out.SyncStatus = link.LastSyncStatus
			out.SyncError = link.LastSyncError
			if link.LastSyncedAt != nil {
				out.LastSync = link.LastSyncedAt.In(civil.Panama).Format("2006-01-02 15:04")
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolListRules,
		Description: "Lista las reglas con que se clasifican los movimientos de la persona al importarlos.",
		Annotations: reading("Ver reglas"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, rulesResult, error) {
		list, err := deps.Rules.List(ctx, userID)
		if err != nil {
			return nil, rulesResult{}, err
		}
		names, _, err := categoryNames(ctx, deps.Categories, userID)
		if err != nil {
			return nil, rulesResult{}, err
		}
		out := rulesResult{Rules: make([]ruleRow, 0, len(list))}
		for _, r := range list {
			row := ruleRow{MatchText: r.MatchText, Transfer: r.SetKind != nil && *r.SetKind == store.KindTransfer}
			if r.CategoryID != nil {
				row.Category = names[*r.CategoryID]
			}
			out.Rules = append(out.Rules, row)
		}
		return nil, out, nil
	})

	addLoanRead(server, deps, userID)
	addPlanRead(server, deps, userID)
}

// addProposals adds the propose_* tools. The app's assistant gets them all,
// and the owner answers each from a card in the chat. Claude, over HTTP
// (remote), files and annotates a movement itself, so it gets only the rule,
// the transfer and the stated balance, which the owner answers in the app:
// the balance anchors an account, and a rule rewrites movements in bulk.
func addProposals(server *mcp.Server, deps Deps, userID uuid.UUID, remote bool) {
	// Where the owner answers, as each description ends.
	answered := func(chat, elsewhere string) string {
		if remote {
			return elsewhere
		}
		return chat
	}
	pending := proposalPendingMessage
	if remote {
		pending = remoteProposalPendingMessage
	}
	propose := func(ctx context.Context, payload any) (*mcp.CallToolResult, proposalResult, error) {
		p, err := deps.Proposals.Propose(ctx, userID, payload)
		if err != nil {
			return nil, proposalResult{}, proposalError(err)
		}
		return nil, proposalResult{ProposalID: p.ID.String(), Kind: p.Kind, Summary: p.Summary,
			Status: p.Status, Note: pending}, nil
	}

	if !remote {
		addChatProposals(server, propose)
	}

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolProposeRule,
		Description: "Propone una regla: los movimientos cuyo concepto contenga un texto van a una categoría, o son transferencias. " +
			answered("No cambia nada: la persona la aplica desde una tarjeta.",
				"No cambia nada: la persona la aplica o la descarta en chenchén."),
		Annotations: writing("Proponer regla", false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args proposeRuleArgs) (*mcp.CallToolResult, proposalResult, error) {
		payload := proposals.Rule{MatchText: args.MatchText, Transfer: args.Transfer, ApplyToExisting: args.ApplyToExisting}
		if args.CategoryID != "" {
			id, err := parseID(args.CategoryID, "category_id", "list_categories")
			if err != nil {
				return nil, proposalResult{}, err
			}
			payload.CategoryID = &id
		}
		return propose(ctx, payload)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolProposeTransfer,
		Description: "Propone confirmar (o descartar) que dos movimientos son una sola transferencia entre cuentas de la persona, " +
			"normalmente un par de list_transfer_suggestions. " +
			answered("No cambia nada: la persona lo aplica desde una tarjeta.",
				"No cambia nada: la persona lo aplica o lo descarta en chenchén."),
		Annotations: writing("Proponer transferencia", false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args proposeTransferArgs) (*mcp.CallToolResult, proposalResult, error) {
		outID, err := parseID(args.OutEntryID, "out_entry_id", "list_transfer_suggestions")
		if err != nil {
			return nil, proposalResult{}, err
		}
		inID, err := parseID(args.InEntryID, "in_entry_id", "list_transfer_suggestions")
		if err != nil {
			return nil, proposalResult{}, err
		}
		return propose(ctx, proposals.TransferDecision{OutEntryID: outID, InEntryID: inID, Confirm: args.Confirm})
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: ToolProposeCheckpoint,
		Description: "Propone registrar el saldo que el banco dice que tenía una cuenta al cierre de un día, por ejemplo el adeudado " +
			"al corte de una tarjeta. Solo sirve para comprobar los movimientos: no crea ninguno. " +
			answered("La persona lo aplica desde una tarjeta.", "La persona lo aplica o lo descarta en chenchén."),
		Annotations: writing("Proponer saldo del banco", false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args proposeCheckpointArgs) (*mcp.CallToolResult, proposalResult, error) {
		accountID, err := parseID(args.AccountID, "account_id", "list_accounts")
		if err != nil {
			return nil, proposalResult{}, err
		}
		day, err := civil.Parse(args.AsOf)
		if err != nil {
			return nil, proposalResult{}, fmt.Errorf("la fecha %q no es válida: usa AAAA-MM-DD", args.AsOf)
		}
		balance, err := money.Parse(args.Balance)
		if err != nil {
			return nil, proposalResult{}, fmt.Errorf("el saldo %q no es válido: usa un número como -14.30", args.Balance)
		}
		return propose(ctx, proposals.Checkpoint{AccountID: accountID, AsOf: day, BalanceCents: int64(balance), Note: args.Note})
	})
}

// addChatProposals adds the proposals only the app's assistant makes: a
// movement's category and note, which Claude over HTTP sets itself.
func addChatProposals(server *mcp.Server,
	propose func(context.Context, any) (*mcp.CallToolResult, proposalResult, error)) {
	mcp.AddTool(server, &mcp.Tool{
		Name: ToolProposeCategory,
		Description: "Propone cambiar la categoría de un movimiento, o marcarlo como transferencia entre cuentas de la persona. " +
			"No cambia nada: la persona lo aplica desde una tarjeta.",
		Annotations: writing("Proponer categoría", false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args proposeCategoryArgs) (*mcp.CallToolResult, proposalResult, error) {
		entryID, err := parseID(args.EntryID, "entry_id", "list_movements")
		if err != nil {
			return nil, proposalResult{}, err
		}
		payload := proposals.Recategorize{EntryID: entryID, Transfer: args.Transfer}
		if args.CategoryID != "" {
			id, err := parseID(args.CategoryID, "category_id", "list_categories")
			if err != nil {
				return nil, proposalResult{}, err
			}
			payload.CategoryID = &id
		}
		return propose(ctx, payload)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        ToolProposeNote,
		Description: "Propone ponerle una nota a un movimiento. No cambia nada: la persona lo aplica desde una tarjeta.",
		Annotations: writing("Proponer nota", false),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args proposeNoteArgs) (*mcp.CallToolResult, proposalResult, error) {
		entryID, err := parseID(args.EntryID, "entry_id", "list_movements")
		if err != nil {
			return nil, proposalResult{}, err
		}
		return propose(ctx, proposals.Note{EntryID: entryID, Note: args.Note})
	})
}

func ref(e store.Entry) movementRef {
	r := movementRef{ID: e.ID.String(), Date: e.BookedOn.String(), Description: e.Description, Amount: e.Amount.String()}
	if e.BankBalance != nil {
		r.BankBalance = e.BankBalance.String()
	}
	return r
}

func parseID(raw, field, source string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%s no es válido: usa el id que devuelve %s", field, source)
	}
	return id, nil
}

// period reads a from/to pair, defaulting to this month so far.
func period(args periodArgs) (civil.Date, civil.Date, error) {
	today := civil.Of(time.Now().In(civil.Panama))
	from := civil.Date{Year: today.Year, Month: today.Month, Day: 1}
	to := today
	if err := readDays(args.From, args.To, &from, &to); err != nil {
		return civil.Date{}, civil.Date{}, err
	}
	if to.Before(from) {
		return civil.Date{}, civil.Date{}, errors.New("el período termina antes de empezar")
	}
	return from, to, nil
}

// readDays reads the first and last day of a period into from and to, leaving
// alone the one not given. The two may be the same day.
func readDays(rawFrom, rawTo string, from, to *civil.Date) error {
	for _, day := range []struct {
		raw  string
		dest *civil.Date
	}{{rawFrom, from}, {rawTo, to}} {
		if day.raw == "" {
			continue
		}
		d, err := civil.Parse(day.raw)
		if err != nil {
			return fmt.Errorf("la fecha %q no es válida: usa AAAA-MM-DD", day.raw)
		}
		*day.dest = d
	}
	return nil
}

func categoryNames(ctx context.Context, svc *categories.Service, userID uuid.UUID) (map[uuid.UUID]string, []categories.Category, error) {
	list, err := svc.List(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[uuid.UUID]categories.Category, len(list))
	for _, c := range list {
		byID[c.ID] = c
	}
	names := make(map[uuid.UUID]string, len(list))
	for _, c := range list {
		names[c.ID] = c.Name
		if c.ParentID != nil {
			if parent, ok := byID[*c.ParentID]; ok {
				names[c.ID] = parent.Name + " › " + c.Name
			}
		}
	}
	return names, list, nil
}

func proposalError(err error) error {
	switch {
	case errors.Is(err, proposals.ErrInvalid):
		// The message after the sentinel already says why, in Spanish.
		return errors.New("No se pudo proponer ese cambio." + HintSeparator + err.Error())
	default:
		return toolError(err)
	}
}

func investmentsError(err error) error {
	if errors.Is(err, investments.ErrNotBrokerage) {
		return errors.New("Esa cuenta no es de inversiones." + HintSeparator + "Usa una cuenta de tipo brokerage de list_accounts.")
	}
	return toolError(err)
}
