package accounts

import (
	"testing"

	"github.com/JuanKsPty/chenchen/api/internal/money"
	"github.com/JuanKsPty/chenchen/api/internal/store"
)

func TestMatches(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		difference money.Cents
		want       bool
	}{
		{"a broker's exact cash matches", store.SourceBroker, 0, true},
		{"a broker's cash a cent over matches", store.SourceBroker, 1, true},
		{"a broker's cash a cent under matches", store.SourceBroker, -1, true},
		{"a broker's cash two cents off does not", store.SourceBroker, 2, false},
		{"a broker's cash two cents under does not", store.SourceBroker, -2, false},
		{"a statement's closing must be exact", store.SourceStatementClosing, 1, false},
		{"a statement's opening must be exact", store.SourceStatementOpening, -1, false},
		{"a balance the owner typed must be exact", store.SourceManual, 1, false},
		{"an exact balance the owner typed matches", store.SourceManual, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Matches(tt.source, tt.difference); got != tt.want {
				t.Errorf("Matches(%q, %d) = %v, want %v", tt.source, tt.difference, got, tt.want)
			}
		})
	}
}
