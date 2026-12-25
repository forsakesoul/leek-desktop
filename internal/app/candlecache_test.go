package app

import (
	"testing"
	"time"

	"leek-desktop/internal/quote"
)

// Candles kept without volume are asked for again, at a weekend too, and the
// symbol, which only a request tells, is kept.
func TestCandlesKeptWithoutVolumeAreDropped(t *testing.T) {
	a := newTestApp(t)
	saturday := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	old := map[string]candleSet{"usr_aapl": {
		Symbol: "usAAPL.OQ", Days: days(5, 0), Weeks: days(5, 0),
		Day:  quote.CandleFetch{OK: saturday, At: saturday},
		Week: quote.CandleFetch{OK: saturday, At: saturday},
	}}
	if err := a.data.WriteCache(klineFile, old); err != nil {
		t.Fatal(err)
	}
	a.readCandles()
	c := (*a.kline.sets)["usr_aapl"]
	if c.Symbol != "usAAPL.OQ" || len(c.Days)+len(c.Weeks) > 0 || c.Day != (quote.CandleFetch{}) || c.Week != (quote.CandleFetch{}) {
		t.Errorf("%+v", c)
	}
	if !quote.CandlesDue("usr_aapl", c.Day, len(c.Days) > 0, a.prices.Peek()["usr_aapl"], saturday.Add(time.Hour)) {
		t.Error("not asked for again")
	}
	// Those with volume stay.
	old["usr_aapl"] = candleSet{Version: candleVersion, Days: days(5, 1)}
	if err := a.data.WriteCache(klineFile, old); err != nil {
		t.Fatal(err)
	}
	a.readCandles()
	if c := (*a.kline.sets)["usr_aapl"]; len(c.Days) != 5 {
		t.Errorf("dropped: %+v", c)
	}
}
