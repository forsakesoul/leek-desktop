package pnl

import (
	"math"
	"testing"
	"time"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// Each figure below is worked out by hand.
func TestCompute(t *testing.T) {
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)  // 24th: 11:00 in New York
	china := time.Date(2026, 12, 25, 2, 0, 0, 0, time.UTC) // 25th 10:00 in China
	at := func(y, h int) time.Time { return time.Date(2026, 12, y, h, 0, 0, 0, time.UTC) }
	stockQ := func(code, currency string, price, day float64, when time.Time) quote.Quote {
		return quote.Quote{Code: code, Currency: currency, Price: price, DayClose: day, Time: when}
	}
	rates := quote.Rates{Per100: map[string]float64{"USD": 700, "HKD": 90}}
	cases := []struct {
		name, code   string
		qty, cost    float64
		q            quote.Quote
		now          time.Time
		today, total float64
		want         Item
	}{
		{name: "A share", code: "sh600519", qty: 100, cost: 1500, q: stockQ("sh600519", "CNY", 1531.5, 1526.75, now), today: 475, total: 3150},
		{name: "HK yuan counter", code: "hk80700", qty: 200, cost: 400, q: stockQ("hk80700", "CNY", 390, 395, now), today: -1000, total: -2000},
		{name: "US in session", code: "usr_aapl", qty: 10, cost: 200, q: stockQ("usr_aapl", "USD", 250, 245, at(24, 15)), today: 50, total: 500},
		// After the close Price is the late one and DayClose the close before the session.
		{name: "US after hours", code: "usr_aapl", qty: 10, cost: 200, q: stockQ("usr_aapl", "USD", 252, 245, at(24, 22)), now: at(24, 23), today: 70, total: 520},
		{name: "US of yesterday", code: "usr_aapl", qty: 10, cost: 200, q: stockQ("usr_aapl", "USD", 250, 245, at(23, 21)), today: 50, total: 500, want: Item{Stale: true, Date: "12-23"}},
		{name: "A share on the weekend", code: "sh600519", qty: 100, cost: 1500, q: stockQ("sh600519", "CNY", 1531.5, 1526.75, at(25, 7)), now: at(26, 2), today: 475, total: 3150, want: Item{Stale: true, Date: "12-25"}},
		{name: "HK before the open", code: "hk00700", qty: 100, cost: 300, q: stockQ("hk00700", "HKD", 310, 305, at(23, 8)), now: at(24, 0), today: 500, total: 1000, want: Item{Stale: true, Date: "12-23"}},
		{name: "estimate", code: "110022", qty: 1000, cost: 2, q: quote.Quote{Code: "110022", Currency: "CNY", Price: 2.55, Nav: 2.5, PrevNav: 2.4, NavDate: "2026-12-24", Estimated: true, Time: china}, now: china, today: 50, total: 500, want: Item{Estimated: true}},
		{name: "bond fund", code: "217022", qty: 1000, cost: 2, q: quote.Quote{Code: "217022", Currency: "CNY", Price: 1.87, Nav: 1.87, PrevNav: 1.86, NavDate: "2026-12-24"}, now: china, today: 10, total: -130, want: Item{Date: "12-24"}},
		{name: "published", code: "110022", qty: 1000, cost: 2, q: quote.Quote{Code: "110022", Currency: "CNY", Price: 2.55, Nav: 2.52, PrevNav: 2.5, NavDate: "2026-12-25", Estimated: true, Time: china}, now: china, today: 20, total: 520, want: Item{Date: "12-25"}},
		{name: "money fund", code: "000198", qty: 1000, cost: 1, q: quote.Quote{Code: "000198", Currency: "CNY"}, want: Item{Missing: NoPrice}},
		{name: "no price", code: "sh600000", qty: 1, cost: 1, q: stockQ("sh600000", "CNY", 0, 0, now), want: Item{Missing: NoPrice}},
		{name: "no rate", code: "hk00700", qty: 100, cost: 300, q: stockQ("hk00700", "JPY", 310, 305, now), today: 500, total: 1000, want: Item{Missing: NoRate}},
	}
	for _, c := range cases {
		if c.now.IsZero() {
			c.now = now
		}
		sum := Compute(map[string]store.Holding{c.code: {Quantity: c.qty, Cost: c.cost}}, map[string]quote.Quote{c.code: c.q}, rates, c.now)
		it := sum.Items[c.code]
		if !near(it.Today, c.today) || !near(it.Total, c.total) || it.Missing != c.want.Missing || it.Stale != c.want.Stale || it.Estimated != c.want.Estimated || it.Date != c.want.Date {
			t.Errorf("%s: %+v", c.name, it)
		}
	}

	// Sums are in yuan, without what cannot be put into them.
	sum := Compute(
		map[string]store.Holding{"sh600519": {Quantity: 100, Cost: 1500}, "usr_aapl": {Quantity: 10, Cost: 200}, "usr_msft": {Quantity: 1, Cost: 1}, "000198": {Quantity: 1, Cost: 1}},
		map[string]quote.Quote{
			"sh600519": stockQ("sh600519", "CNY", 1531.5, 1526.75, now),
			"usr_aapl": stockQ("usr_aapl", "USD", 250, 245, at(24, 15)),
			"usr_msft": stockQ("usr_msft", "USD", 3, 2, at(23, 21)),
		}, rates, now)
	if !near(sum.Today, 475+50*7) || !near(sum.Total, 3150+500*7+2*7) || sum.LeftOut != 1 || sum.Stale != 1 {
		t.Errorf("sum %+v", sum)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
