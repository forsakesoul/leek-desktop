package pnl

import (
	"testing"
	"time"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

func TestACoinPutInTheFileIsNotCounted(t *testing.T) {
	sum := Compute(map[string]store.Holding{"cc_btc": {Quantity: 1, Cost: 1}},
		map[string]quote.Quote{"cc_btc": {Code: "cc_btc", Price: 5, DayClose: 4, Currency: "USD"}},
		quote.Rates{}, time.Now())
	if len(sum.Items) != 0 || sum.LeftOut != 0 || sum.Total != 0 || sum.Today != 0 {
		t.Errorf("%+v", sum)
	}
}
