package quote

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"golang.org/x/text/encoding"
)

const minuteURL = "https://web.ifzq.gtimg.cn/appstock/app/minute/query?code="

// Series is the price minute by minute over the last day traded.
type Series struct {
	Date   string  // "20261225", in the market's zone
	Prev   float64 // the close before it
	Times  []string
	Prices []float64
}

// ErrNoSeries is of a code that has no series, or none yet today.
var ErrNoSeries = errors.New("暂无分时数据")

// ErrBlocked is the service turning requests away: it is then left alone
// for a while, whatever is asked.
var ErrBlocked = errors.New("分时接口暂时拒绝访问")

// ErrHeld is a request not sent, for that refusal.
var ErrHeld = errors.New("分时接口暂停中")

const blockedFor = 30 * time.Minute

// HasMinutes reports whether there can be a series for code: futures and
// funds have none.
func HasMinutes(code string) bool {
	return Valid(code) && (isAShare(code) || strings.HasPrefix(code, "hk") || strings.HasPrefix(code, "usr_"))
}

// LocalTime is t where code trades, which is what its series counts in.
func LocalTime(code string, t time.Time) time.Time {
	if m, ok := markets[marketOf(code)]; ok {
		return t.In(m.zone)
	}
	return t.In(shanghai)
}

// Extend puts the price of q at the end of series, one point a minute,
// starting a new one on a new day.
func (series Series) Extend(q Quote) Series {
	if !HasMinutes(q.Code) || q.Price <= 0 || q.Time.IsZero() || q.DateOnly {
		return series
	}
	t := LocalTime(q.Code, q.Time)
	date, minute := t.Format("20060102"), t.Format("1504")
	switch {
	case date > series.Date:
		return Series{Date: date, Prev: q.DayClose, Times: []string{minute}, Prices: []float64{q.Price}}
	case date < series.Date:
		return series
	}
	n := len(series.Times)
	switch {
	case n == 0 || minute > series.Times[n-1]:
		series.Times = append(series.Times[:n:n], minute)
		series.Prices = append(series.Prices[:n:n], q.Price)
	case minute == series.Times[n-1] && series.Prices[n-1] != q.Price:
		series.Prices = append(series.Prices[:n-1:n-1], q.Price)
	}
	return series
}

// Minute fetches the series of code.
func (s *Store) Minute(code string) (Series, error) {
	if !HasMinutes(code) {
		return Series{}, ErrNoSeries
	}
	name := strings.TrimPrefix(tencentCode(code), "r_")
	body, err := s.ifzq(minuteURL + name)
	if err != nil {
		return Series{}, err
	}
	return parseMinute(name, body)
}

// ifzq asks the host of both series and candles: refused for one, it is left
// alone for both.
func (s *Store) ifzq(url string) (string, error) {
	s.mu.Lock()
	blocked := s.now().Before(s.minutesBlocked)
	s.mu.Unlock()
	if blocked {
		return "", ErrHeld
	}
	body, err := s.get(url, tencentTimeout, "", encoding.Nop)
	var status statusError
	refused := errors.As(err, &status) && (status == 501 || status == 403 || status == 429)
	// A firewall's page may also say 200.
	if refused || err == nil && strings.HasPrefix(strings.TrimSpace(body), "<") {
		s.mu.Lock()
		s.minutesBlocked = s.now().Add(blockedFor)
		s.mu.Unlock()
		return "", ErrBlocked
	}
	return body, err
}

func parseMinute(name, body string) (Series, error) {
	var r struct {
		Data map[string]struct {
			Data struct {
				Date string
				Data []string
			}
			Qt map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return Series{}, err
	}
	d := r.Data[name]
	var qt []any
	out := Series{Date: d.Data.Date}
	if json.Unmarshal(d.Qt[name], &qt) == nil && len(qt) > 4 {
		v, _ := qt[4].(string)
		out.Prev = num(v)
	}
	for _, line := range d.Data.Data {
		// "0930 1518.75 403 61205625.00"
		f := strings.Fields(line)
		if len(f) < 2 || len(f[0]) != 4 || num(f[1]) <= 0 {
			continue
		}
		out.Times, out.Prices = append(out.Times, f[0]), append(out.Prices, num(f[1]))
	}
	// Outside its hours a US stock has the one last price.
	if len(out.Prices) < 2 || out.Prev <= 0 {
		return Series{}, ErrNoSeries
	}
	return out, nil
}
