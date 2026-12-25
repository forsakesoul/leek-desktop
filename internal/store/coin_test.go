package store

import "testing"

func TestACoinIsNeverHeld(t *testing.T) {
	d := Data{Stocks: []string{"cc_btc"}, Holdings: map[string]Holding{"cc_btc": {Quantity: 1, Cost: 1}}}
	d.SetHolding("cc_btc", Holding{Quantity: 1, Cost: 1})
	d.SetHolding("cc_eth", Holding{Quantity: 1, Cost: 1})
	if len(d.Holdings) != 0 {
		t.Error(d.Holdings)
	}
}
