package quote

import (
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func sample(t *testing.T, name, symbol, period string) []Candle {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseCandles(symbol, period, string(body))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestParseCandles(t *testing.T) {
	for _, c := range []struct {
		file, symbol string
		count        int
		last         Candle
	}{
		{"kline_a.json", "sh600519", 401, Candle{Day: "20261225", Open: 1518.75, Close: 1533.28, High: 1537.70, Low: 1518, Volume: 2012400}},
		{"kline_hk.json", "hk00700", 20, Candle{Day: "20261224", Open: 356.8, Close: 359, High: 361.6, Low: 355.8, Volume: 10113183}},
		{"kline_us.json", "usAAPL.OQ", 20, Candle{Day: "20261224", Open: 343.58, Close: 345.67, High: 345.83, Low: 342.6, Volume: 12929927}},
	} {
		got := sample(t, c.file, c.symbol, "day")
		if len(got) != c.count || got[len(got)-1] != c.last {
			t.Errorf("%s: %d, %+v", c.file, len(got), got[len(got)-1])
		}
	}
	plain := `{"data":{"hkHSI":{"day":[["2026-12-24","-2","-1","3","-4",{}],["bad"]]}}}`
	got, err := parseCandles("hkHSI", "day", plain)
	if err != nil || !slices.Equal(got, []Candle{{Day: "20261224", Open: -2, Close: -1, High: 3, Low: -4}}) {
		t.Errorf("day, unadjusted: %v %+v", err, got)
	}
	for _, body := range []string{`{"code":1,"data":[]}`, `{"data":{"sh600519":{"qfqday":[]}}}`, `{"data":{}}`} {
		if _, err := parseCandles("sh600519", "day", body); err != ErrNoSeries {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestWeeks(t *testing.T) {
	days := sample(t, "kline_a.json", "sh600519", "day")
	want := sample(t, "kline_aw.json", "sh600519", "week")
	got := Weeks(days)
	if len(got) != 84 {
		t.Fatalf("%d weeks", len(got))
	}
	// The two samples were taken moments apart, in the week still trading.
	for i, w := range got[:len(got)-1] {
		o := want[len(want)-len(got)+i]
		near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
		if w.Day != o.Day || !near(w.Open, o.Open) || !near(w.High, o.High) || !near(w.Low, o.Low) || !near(w.Close, o.Close) {
			t.Errorf("made %+v, served %+v", w, o)
		}
	}
	if spliced := Splice(want, got); len(spliced) != len(want) || spliced[0] != want[0] || spliced[len(spliced)-1] != got[83] {
		t.Errorf("spliced %d of %d", len(spliced), len(want))
	}

	year := []Candle{
		{Day: "20261231", Open: 1, High: 5, Low: 1, Close: 2},
		{Day: "20270101", Open: 2, High: 4, Low: 0.5, Close: 3},
		{Day: "20270104", Open: 3, High: 3, Low: 3, Close: 3},
	}
	w := Weeks(year)
	if len(w) != 2 || w[0] != (Candle{Day: "20270101", Open: 1, High: 5, Low: 0.5, Close: 3}) {
		t.Errorf("across the year, a new listing keeps its first week: %+v", w)
	}
}

func TestWithQuote(t *testing.T) {
	days := []Candle{{Day: "20261223", Open: 9, High: 11, Low: 9, Close: 10}, {Day: "20261224", Open: 10, High: 12, Low: 10, Close: 11}}
	kept := slices.Clone(days)
	quoteAt := func(code string, at time.Time) Quote {
		return Quote{Code: code, Time: at, Open: 11, High: 13, Low: 10.5, Price: 12, DayClose: 11}
	}
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, shanghai) }
	today := Candle{Day: "20261225", Open: 11, High: 13, Low: 10.5, Close: 12}

	got := WithQuote(days, quoteAt("sh600519", at(24, 14)), at(24, 14))
	today.Day = "20261224"
	if len(got) != 2 || got[1] != today {
		t.Errorf("same day: %+v", got)
	}
	got = WithQuote(days, quoteAt("sh600519", at(25, 14)), at(25, 14))
	today.Day = "20261225"
	if len(got) != 3 || got[2] != today {
		t.Errorf("new day: %+v", got)
	}
	halted := quoteAt("sh600519", at(25, 14))
	halted.Open, halted.High, halted.Low = 0, 0, 0
	gap := quoteAt("sh600519", at(25, 14))
	gap.DayClose = 10.5 // ex-dividend, or days missing
	for name, q := range map[string]Quote{"halted": halted, "gap": gap, "older": quoteAt("sh600519", at(22, 14))} {
		if got := WithQuote(days, q, at(25, 14)); !slices.Equal(got, days) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// A holiday leaves the quote on the last day, which it restates.
	holiday := quoteAt("sh600519", at(24, 15))
	holiday.Open, holiday.High, holiday.Low, holiday.Price = 10, 12, 10, 11
	if got := WithQuote(days, holiday, at(25, 14)); !slices.Equal(got, days) {
		t.Errorf("holiday: %+v", got)
	}
	us := func(hour, minute int) time.Time { return time.Date(2026, 12, 25, hour, minute, 0, 0, newYork) }
	if got := WithQuote(days, quoteAt("usr_aapl", us(10, 0)), us(10, 0)); len(got) != 3 {
		t.Errorf("US session: %+v", got)
	}
	for _, now := range []time.Time{us(8, 0), us(17, 0)} {
		if got := WithQuote(days, quoteAt("usr_aapl", now), now); !slices.Equal(got, days) {
			t.Errorf("US late price at %v: %+v", now, got)
		}
	}
	if !slices.Equal(days, kept) {
		t.Errorf("days changed: %+v", days)
	}
}

func TestAverage(t *testing.T) {
	got := Average([]Candle{{Close: 1}, {Close: 2}, {Close: 3}, {Close: 4}}, 3)
	if !math.IsNaN(got[0]) || !math.IsNaN(got[1]) || got[2] != 2 || got[3] != 3 {
		t.Errorf("%v", got)
	}
	for _, v := range Average([]Candle{{Close: 1}}, 10) {
		if !math.IsNaN(v) {
			t.Errorf("too few: %v", v)
		}
	}
}

type asked struct {
	urls   []string
	status int
	body   string
}

func (a *asked) RoundTrip(r *http.Request) (*http.Response, error) {
	a.urls = append(a.urls, r.URL.String())
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(strings.NewReader(a.body))}, nil
}

func TestCandleRequests(t *testing.T) {
	a := &asked{status: 200, body: `{"data":{}}`}
	s := New(&http.Client{Transport: a}, false, nil)
	s.Candles("sh600519")
	s.Candles("hk00700")
	s.WeekCandles("usAAPL.OQ")
	want := []string{
		candleURL + "fqkline/get?param=sh600519,day,,,400,qfq",
		candleURL + "hkfqkline/get?param=hk00700,day,,,400,qfq",
		candleURL + "usfqkline/get?param=usAAPL.OQ,week,,,220,qfq",
	}
	if !slices.Equal(a.urls, want) {
		t.Errorf("%q", a.urls)
	}
	for code, symbol := range map[string]string{"sh600519": "sh600519", "hk00700": "hk00700", "hkhsi": "hkHSI"} {
		if got, err := s.Symbol(code); got != symbol || err != nil {
			t.Errorf("Symbol(%s) = %s %v", code, got, err)
		}
	}
	tx, err := os.ReadFile("testdata/tx.gbk")
	if err != nil {
		t.Fatal(err)
	}
	a.body = string(tx)
	if got, err := s.Symbol("usr_aapl"); got != "usAAPL.OQ" || err != nil {
		t.Errorf("US suffix: %s %v", got, err)
	}
	if _, err := s.Symbol("nf_IF0"); err != ErrNoSeries || HasCandles("110022") {
		t.Errorf("futures and funds have none: %v", err)
	}
}

func TestOneRefusalHoldsBoth(t *testing.T) {
	for _, first := range []string{"minute", "candles"} {
		for _, answer := range []asked{{status: 501}, {status: 403}, {status: 429}, {status: 200, body: "<html>"}} {
			a := &answer
			s := New(&http.Client{Transport: a}, false, nil)
			ask := []func() error{
				func() error { _, err := s.Minute("sh600519"); return err },
				func() error { _, err := s.Candles("sh600519"); return err },
			}
			if first == "candles" {
				slices.Reverse(ask)
			}
			if err := ask[0](); !errors.Is(err, ErrBlocked) {
				t.Errorf("%s %d: %v", first, a.status, err)
			}
			if err := ask[1](); !errors.Is(err, ErrHeld) || len(a.urls) != 1 {
				t.Errorf("%s %d: then %v after %d requests", first, a.status, err, len(a.urls))
			}
		}
	}
}

func TestCandlesDue(t *testing.T) {
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, shanghai) }
	q := func(t time.Time) Quote { return Quote{Time: t} }
	old := CandleFetch{Day: "20261224", Tries: 1, At: at(24, 10, 0), OK: at(24, 10, 0)}
	done := CandleFetch{Day: "20261225", Tries: 1, At: at(25, 10, 0), OK: at(25, 10, 0)}
	failed := CandleFetch{Day: "20261225", Tries: 1, At: at(25, 10, 0)}
	twice := CandleFetch{Day: "20261225", Tries: 2, At: at(25, 10, 0)}
	for name, c := range map[string]struct {
		f      CandleFetch
		have   bool
		traded time.Time
		now    time.Time
		want   bool
	}{
		"nothing yet":            {CandleFetch{}, false, time.Time{}, at(25, 7, 0), true},
		"old, before the open":   {old, true, at(24, 16, 0), at(25, 9, 0), false},
		"old, no quote today":    {old, true, at(24, 16, 0), at(25, 10, 0), false},
		"old, open and quoted":   {old, true, at(25, 9, 40), at(25, 9, 40), true},
		"answered today":         {done, true, at(25, 16, 0), at(25, 17, 0), false},
		"answered with nothing":  {done, false, time.Time{}, at(25, 17, 0), false},
		"failed just now":        {failed, false, time.Time{}, at(25, 10, 9), false},
		"failed ten minutes ago": {failed, false, time.Time{}, at(25, 10, 10), true},
		"failed twice":           {twice, false, time.Time{}, at(25, 15, 0), false},
		"the next day":           {twice, false, time.Time{}, at(26, 8, 0), true},
	} {
		if got := CandlesDue("sh600519", c.f, c.have, q(c.traded), c.now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	us := func(hour int) time.Time { return time.Date(2026, 12, 24, hour, 0, 0, 0, newYork) }
	during := CandleFetch{Day: "20261224", Tries: 1, At: us(11), OK: us(11)}
	after := CandleFetch{Day: "20261224", Tries: 2, At: us(17), OK: us(17)}
	if CandlesDue("usr_aapl", during, true, q(us(12)), us(12)) || !CandlesDue("usr_aapl", during, true, q(us(16)), us(17)) {
		t.Error("US: once more after the close, not before")
	}
	if CandlesDue("usr_aapl", after, true, q(us(16)), us(18)) {
		t.Error("US: once after the close")
	}
}

// A US stock's candles had while it traded are asked for again after the
// close, also once New York is past midnight.
func TestUSCloseIsFetchedOnALaterDay(t *testing.T) {
	at := func(month time.Month, day, hour int) time.Time {
		return time.Date(2026, month, day, hour, 0, 0, 0, newYork)
	}
	had := func(t time.Time) CandleFetch {
		return CandleFetch{Day: t.Format("20060102"), Tries: 1, At: t, OK: t}
	}
	for name, c := range map[string]struct{ during, later, after time.Time }{
		"past midnight":            {at(12, 23, 11), at(12, 24, 1), at(12, 24, 2)},
		"over the weekend":         {at(12, 18, 11), at(12, 19, 10), at(12, 20, 10)},
		"as summer time ends":      {at(10, 30, 15), at(11, 2, 1), at(11, 2, 2)},
		"as summer time begins":    {at(3, 6, 15), at(3, 9, 1), at(3, 9, 2)},
		"the same day, past close": {at(12, 23, 15), at(12, 23, 16), at(12, 23, 18)},
	} {
		q := Quote{Time: c.during}
		if !CandlesDue("usr_aapl", had(c.during), true, q, c.later) {
			t.Errorf("%s: the close is not asked for", name)
		}
		if CandlesDue("usr_aapl", had(c.later), true, q, c.after) {
			t.Errorf("%s: asked for twice", name)
		}
	}
}
