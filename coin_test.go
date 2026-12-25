package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
)

func TestCoinsAreOfferedAndShown(t *testing.T) {
	a := newTestApp(t)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	a.pickFilter("crypto", true)
	tt := ui.NewTester(a.mainView, 980, 900)
	tt.Advance(time.Second)
	for _, want := range []string{"点一下添加", "比特币 BTC", "SOL"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	press(t, tt, "比特币 BTC")
	tt.Advance(time.Second)
	if !slices.Contains(a.data.Stocks, "cc_btc") || tt.HasText("比特币 BTC") || !tt.HasText("SOL") {
		t.Fatalf("stocks %q, shown %q", a.data.Stocks, tt.Texts())
	}
	a.prices.Set(map[string]quote.Quote{"cc_btc": {Code: "cc_btc", Name: "比特币", Price: 98432.1, PrevClose: 96653.67, DayClose: 96653.67, Percent: 1.84, Open: 96000, High: 98825, Low: 96073, Decimals: 2, Source: quote.Sina, Time: time.Now()}})
	a.series.Set(map[string]quote.Series{"cc_btc": {Prev: 96653.67, Times: []string{"0800", "0805"}, Prices: []float64{96000, 98432}}})
	a.openCode("cc_btc")
	tt.Advance(time.Second)
	for _, want := range []string{"较 8 点", "8 点价", "8 点价 96,653.67", "最高", "走势图"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	for _, not := range []string{"今开", "昨收", "日线", "录入持仓", "cc_btc"} {
		if tt.HasText(not) {
			t.Errorf("%q in %q", not, tt.Texts())
		}
	}
	if !tt.HasText("BTC · 美元") {
		t.Errorf("subtitle: %q", tt.Texts())
	}

	a.data.Plain = false
	a.data.Stocks = nil
	a.saved.Set(a.data.Clone())
	tt.Advance(time.Second)
	noneRevealing(t, "no coins, veiled", tt.Texts())
	if tt.HasText("SOL") || !tt.HasText("No services") {
		t.Errorf("veiled: %q", tt.Texts())
	}
}
