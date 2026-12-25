package quote

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const candleURL = "https://web.ifzq.gtimg.cn/appstock/app/"

const (
	// One request does not give the 1100 days that 120 weeks take (A shares
	// stop at 640), so weeks are asked for on their own.
	dayCount  = 400
	weekCount = 220

	candleTries = 2 // a trading day, failures included
	candleRetry = 10 * time.Minute
	candleOpen  = 9*60 + 31 // as the series: after 9:30 in every such market
)

// Candle is one day or one week. Day is "20261225", of a week its last
// trading day.
type Candle struct {
	Day                    string
	Open, High, Low, Close float64
	Volume                 float64 // in shares
}

// HasCandles reports whether there can be candles for code: coins have the
// day's line alone.
func HasCandles(code string) bool { return HasMinutes(code) && !IsCoin(code) }

// Symbol is what the candle requests call code. A US stock takes its
// exchange's suffix, which only a quote tells: the caller keeps the answer.
func (s *Store) Symbol(code string) (string, error) {
	if !HasCandles(code) {
		return "", ErrNoSeries
	}
	name := tencentCode(code)
	if !strings.HasPrefix(code, "usr_") {
		return strings.TrimPrefix(name, "r_"), nil
	}
	body, err := s.get(tencentURL+name, tencentTimeout, "", simplifiedchinese.GBK)
	if err != nil {
		return "", err
	}
	f := strings.Split(vars(tencentVar, body)[name], "~")
	if len(f) < 3 || f[2] == "" {
		return "", ErrNoSeries
	}
	return "us" + f[2], nil
}

// Candles fetches the days of symbol, adjusted forward, oldest first.
func (s *Store) Candles(symbol string) ([]Candle, error) {
	return s.candles(symbol, "day", dayCount)
}

// WeekCandles fetches the weeks of symbol, as Candles does days.
func (s *Store) WeekCandles(symbol string) ([]Candle, error) {
	return s.candles(symbol, "week", weekCount)
}

func (s *Store) candles(symbol, period string, count int) ([]Candle, error) {
	path := "fqkline"
	switch {
	case strings.HasPrefix(symbol, "hk"):
		path = "hkfqkline"
	case strings.HasPrefix(symbol, "us"):
		path = "usfqkline"
	}
	body, err := s.ifzq(candleURL + path + "/get?param=" + symbol + "," + period + ",,," + strconv.Itoa(count) + ",qfq")
	if err != nil {
		return nil, err
	}
	return parseCandles(symbol, period, body)
}

func parseCandles(symbol, period, body string) ([]Candle, error) {
	var r struct{ Data json.RawMessage }
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return nil, err
	}
	// An unknown symbol may get an empty list where an object would be.
	var data map[string]map[string]json.RawMessage
	if json.Unmarshal(r.Data, &data) != nil {
		return nil, ErrNoSeries
	}
	raw, ok := data[symbol]["qfq"+period]
	if !ok {
		raw = data[symbol][period]
	}
	var rows [][]json.RawMessage
	_ = json.Unmarshal(raw, &rows) // anything else is no candles
	var out []Candle
	// Volumes of the mainland are in Tencent's lots, others in shares.
	lot := 1.0
	if isAShare(symbol) {
		lot = lotOf(symbol) * indexLot(symbol)
	}
	for _, row := range rows {
		if c, ok := parseCandle(row); ok {
			c.Volume *= lot
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoSeries
	}
	return out, nil
}

// parseCandle reads date, open, close, high, low and volume; what follows
// differs by market. Old adjusted prices may be negative, and are kept.
func parseCandle(row []json.RawMessage) (Candle, bool) {
	if len(row) < 5 {
		return Candle{}, false
	}
	var f [5]string
	for i := range f {
		if json.Unmarshal(row[i], &f[i]) != nil {
			return Candle{}, false
		}
	}
	day, err := time.Parse(time.DateOnly, f[0])
	if err != nil {
		return Candle{}, false
	}
	var v [4]float64
	for i := range v {
		if v[i], err = strconv.ParseFloat(f[i+1], 64); err != nil {
			return Candle{}, false
		}
	}
	c := Candle{Day: day.Format("20060102"), Open: v[0], Close: v[1], High: v[2], Low: v[3]}
	var volume string
	if len(row) > 5 && json.Unmarshal(row[5], &volume) == nil {
		c.Volume, _ = strconv.ParseFloat(volume, 64)
	}
	return c, true
}

// WithQuote puts the day of q at the end of days, leaving days as it was.
func WithQuote(days []Candle, q Quote, now time.Time) []Candle {
	n := len(days)
	// Halted, or in the opening auction, Price stands in for a day not traded.
	if n == 0 || q.Time.IsZero() || q.Price <= 0 || q.Open <= 0 || q.High <= 0 || q.Low <= 0 {
		return days
	}
	day := LocalTime(q.Code, q.Time).Format("20060102")
	// Outside its session the price of a US stock is the late one.
	if marketOf(q.Code) == "us" {
		local := LocalTime(q.Code, now)
		if m := local.Hour()*60 + local.Minute(); m < 9*60+30 || m > 16*60 || local.Format("20060102") != day {
			return days
		}
	}
	today := Candle{Day: day, Open: q.Open, High: q.High, Low: q.Low, Close: q.Price, Volume: q.Volume * indexLot(q.Code)}
	last := days[n-1]
	switch {
	case day == last.Day:
		return append(slices.Clone(days[:n-1]), today)
	// Another close before today means days are missing, or an ex-dividend
	// day changed all of them: only a new fetch helps.
	case day > last.Day && math.Abs(q.DayClose-last.Close) <= math.Abs(last.Close)*5e-4:
		return append(slices.Clone(days), today)
	}
	return days
}

// Weeks makes weeks of days. Of as many days as are asked for, the first
// week may be cut short, and is left out.
func Weeks(days []Candle) []Candle {
	var out []Candle
	for _, d := range days {
		n := len(out)
		if n == 0 || weekOf(out[n-1].Day) != weekOf(d.Day) {
			out = append(out, d)
			continue
		}
		w := &out[n-1]
		w.Day, w.Close = d.Day, d.Close
		w.High, w.Low = max(w.High, d.High), min(w.Low, d.Low)
		w.Volume += d.Volume
	}
	if len(days) >= dayCount {
		return out[1:]
	}
	return out
}

// Splice is weeks with its end replaced by recent, which Weeks made of the
// days, today's among them.
func Splice(weeks, recent []Candle) []Candle {
	if len(recent) == 0 {
		return weeks
	}
	first := weekOf(recent[0].Day)
	n := 0
	for n < len(weeks) && weekOf(weeks[n].Day) < first {
		n++
	}
	return append(slices.Clone(weeks[:n]), recent...)
}

// weekOf is the ISO week of day: 202701 also has the last days of 2026.
func weekOf(day string) int {
	t, _ := time.Parse("20060102", day)
	y, w := t.ISOWeek()
	return y*100 + w
}

// Average is the mean close of the last n candles at each, NaN where there
// are not yet n.
func Average(c []Candle, n int) []float64 {
	out := make([]float64, len(c))
	sum := 0.0
	for i := range c {
		sum += c[i].Close
		if i >= n {
			sum -= c[i-n].Close
		}
		if out[i] = math.NaN(); i >= n-1 {
			out[i] = sum / float64(n)
		}
	}
	return out
}

// CandleFetch is what is kept of the requests for one code.
type CandleFetch struct {
	Day   string    // the market's date
	Tries int       // on Day
	At    time.Time // of the last request
	OK    time.Time // of the last that was answered
}

// CandlesDue reports whether to ask for candles. have is whether there are
// older ones to show meanwhile.
func CandlesDue(code string, f CandleFetch, have bool, q Quote, now time.Time) bool {
	if !HasCandles(code) {
		return false
	}
	local := LocalTime(code, now)
	today := local.Format("20060102")
	if f.Day == today && (f.Tries >= candleTries || now.Sub(f.At) < candleRetry) {
		return false
	}
	if !f.OK.IsZero() {
		ok := LocalTime(code, f.OK)
		// A US stock's close cannot be taken from its late quotes, so what was
		// had before it is asked for again, on whatever day.
		if marketOf(code) == "us" && ok.Hour() < 16 && ok.Weekday() != time.Saturday && ok.Weekday() != time.Sunday &&
			!local.Before(time.Date(ok.Year(), ok.Month(), ok.Day(), 16, 0, 0, 0, ok.Location())) {
			return true
		}
		if ok.Format("20060102") == today {
			return false
		}
	}
	// Before the open an ex-dividend day may not be adjusted for yet.
	return !have || local.Hour()*60+local.Minute() >= candleOpen &&
		!q.Time.IsZero() && LocalTime(code, q.Time).Format("20060102") == today
}
