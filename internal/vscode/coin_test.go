package vscode

import (
	"slices"
	"testing"

	"leek-desktop/internal/store"
)

func TestImportKeepsTheCoins(t *testing.T) {
	d := store.Data{Stocks: []string{"sh600000", "cc_btc", "cc_doge"}, MenuBar: "cc_btc"}
	p := Plan{HasStocks: true, Stocks: []string{"hk00700"}}
	p.Apply(&d, true)
	if !slices.Equal(d.Stocks, []string{"hk00700", "cc_btc", "cc_doge"}) || d.MenuBar != "cc_btc" {
		t.Errorf("%+v", d)
	}
	// The preview counts what the file holds, not what stays.
	if len(p.Stocks) != 1 {
		t.Error(p.Stocks)
	}
	p.Apply(&d, true)
	if len(d.Stocks) != 3 {
		t.Error("twice:", d.Stocks)
	}
}
