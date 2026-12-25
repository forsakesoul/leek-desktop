package main

import (
	"testing"
	"time"

	"leek-desktop/internal/quote"
)

// Coins are due by the UTC day, and their source's refusals are their own.
func TestTheLineOfACoin(t *testing.T) {
	a := newTestApp(t)
	a.data.Stocks = append(a.data.Stocks, "cc_btc")
	at := func(hour, minute int) time.Time { return time.Date(2026, 12, 25, hour, minute, 0, 0, time.UTC) }
	traded := func(when time.Time) {
		prices := a.prices.Peek()
		prices["cc_btc"] = quote.Quote{Code: "cc_btc", Price: 2, DayClose: 1, Time: when}
		a.prices.Set(prices)
	}
	a.minutes.Codes = map[string]fetched{}
	a.minutes.Series["cc_btc"] = quote.Series{Date: "20261224", Times: []string{"0800"}, Prices: []float64{1}}
	traded(at(0, 4))
	if a.seriesDue("cc_btc", at(0, 4)) || !a.seriesDue("cc_btc", at(0, 6)) {
		t.Error("not from five past midnight UTC")
	}

	a.gotSeries("cc_btc", quote.Series{}, quote.ErrBlocked, at(1, 0))
	if a.seriesDue("cc_btc", at(1, 20)) || !a.minutes.Until.IsZero() || !a.seriesDue("sh600519", at(1, 20)) {
		t.Error("the refusal is the coins' own")
	}
	traded(at(1, 30))
	if !a.seriesDue("cc_btc", at(1, 31)) {
		t.Error("not asked again after the wait")
	}
	a.readMinutes()
	if a.minutes.Coins.IsZero() {
		t.Error("the refusal is forgotten by a restart")
	}
	// Nor by a file with nothing else in it.
	if err := a.data.WriteCache(seriesFile, minuteCache{Coins: at(3, 0)}); err != nil {
		t.Fatal(err)
	}
	a.readMinutes()
	if !a.minutes.Coins.Equal(at(3, 0)) {
		t.Error("lost with an unreadable cache")
	}
	a.minutes.Coins = time.Time{}
	a.gotSeries("sh600519", quote.Series{}, quote.ErrBlocked, at(2, 0))
	if !a.seriesDue("cc_btc", at(2, 1)) {
		t.Error("coins held for Tencent's refusal")
	}
}
