package mcpserver_test

import (
	"testing"

	"github.com/JuanKsPty/chenchen/api/internal/mcpserver"
	"github.com/JuanKsPty/chenchen/api/internal/oauth"
)

// A period of one day, from and to the same, is that day alone, in every tool
// that takes one.
func TestAPeriodOfOneDayIsThatDayAlone(t *testing.T) {
	r := newRig(t)
	r.importAsOwner(t, r.owner, "julio.csv", bacFile(product, "500.00", "440.00", "31/07/2026",
		"02/07/2026, 1, CP, CAFE DE PRUEBA, 10.00, 0.00, 490.00",
		"03/07/2026, 2, CP, SUPERMERCADO DE PRUEBA, 20.00, 0.00, 470.00",
		"04/07/2026, 3, CP, FARMACIA DE PRUEBA, 30.00, 0.00, 440.00"))
	cs := r.client(t, first(r.connect(t, r.owner, oauth.ScopeRead)))
	day := map[string]any{"from": "2026-07-03", "to": "2026-07-03"}

	t.Run("list_movements", func(t *testing.T) {
		var got struct {
			Movements []struct {
				Date   string `json:"date"`
				Amount string `json:"amount"`
			} `json:"movements"`
		}
		mustCall(t, cs, mcpserver.ToolListMovements, day, &got)
		if len(got.Movements) != 1 || got.Movements[0].Date != "2026-07-03" || got.Movements[0].Amount != "-20.00" {
			t.Errorf("movements = %+v; want the one of the 3rd", got.Movements)
		}
	})
	t.Run("spending_by_category", func(t *testing.T) {
		var got struct {
			From  string `json:"from"`
			To    string `json:"to"`
			Total string `json:"total"`
		}
		mustCall(t, cs, mcpserver.ToolSpending, day, &got)
		if got.From != "2026-07-03" || got.To != "2026-07-03" || got.Total != "20.00" {
			t.Errorf("spending = %+v; want 20.00 on the 3rd alone", got)
		}
	})
	t.Run("cash_flow", func(t *testing.T) {
		var got struct {
			Months []struct {
				Month string `json:"month"`
				Out   string `json:"out"`
			} `json:"months"`
		}
		mustCall(t, cs, mcpserver.ToolCashFlow, day, &got)
		if len(got.Months) != 1 || got.Months[0].Month != "2026-07" || got.Months[0].Out != "20.00" {
			t.Errorf("months = %+v; want 20.00 in July", got.Months)
		}
	})
}
