package quote

import (
	"testing"
	"time"
)

// The volumes are Tencent's of 2026-12-25 for one of each kind, and want what
// Sina gave for the same day, in shares.
func TestCandleVolumeIsInShares(t *testing.T) {
	now := time.Date(2026, 12, 25, 16, 30, 0, 0, shanghai)
	for _, c := range []struct {
		symbol string
		raw    string  // of the day candle, which is the quote's own count
		quote  float64 // Quote.Volume of the same day
		want   float64
	}{
		{"sh600519", "20681.000", 2068100, 2068100},
		{"sh688981", "34668432.000", 34668432, 34668432},
		{"sh000001", "386261986.000", 386261986, 38626198600}, // lots at both
		{"sz399001", "516677661.000", 51667766100, 51667766100},
		{"sh511010", "199826.000", 19982600, 19982600},
		{"bj920047", "21604", 2160400, 2160400},
		{"sh113050", "100", 1000, 1000},
		{"hk00700", "10113183.000", 10113183, 10113183},
		{"hkHSI", "9340267.765", 9340267, 0}, // money, not a count of shares
		{"usAAPL.OQ", "12929927.00", 12929927, 12929927},
	} {
		body := `{"data":{"` + c.symbol + `":{"day":[["2026-12-25","1","2","3","1","` + c.raw + `"]]}}}`
		got, err := parseCandles(c.symbol, "day", body)
		if err != nil || got[0].Volume != c.want {
			t.Errorf("%s: %v %+v, want %v", c.symbol, err, got, c.want)
			continue
		}
		code := c.symbol
		switch code[:2] {
		case "us":
			continue // its quote's day is another zone's: the candle is as Hong Kong's
		}
		q := Quote{Code: code, Time: now, Price: 2, Open: 1, High: 3, Low: 1, DayClose: 2, Volume: c.quote}
		today := WithQuote([]Candle{{Day: "20261224", Close: 2}}, q, now)
		if len(today) != 2 || today[1].Volume != c.want {
			t.Errorf("%s: today's %+v, want %v", c.symbol, today, c.want)
		}
	}
}

func TestWeeksAddUpVolume(t *testing.T) {
	got := Weeks([]Candle{{Day: "20261221", Volume: 3}, {Day: "20261225", Volume: 4}, {Day: "20261228", Volume: 5}})
	if len(got) != 2 || got[0].Volume != 7 || got[1].Volume != 5 {
		t.Errorf("%+v", got)
	}
}
