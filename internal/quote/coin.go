package quote

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Coins are priced in dollars by Sina alone, around the clock, against the
// price at the start of the UTC day.

const (
	coinURL = "https://quotes.sina.cn/fx/api/openapi.php/BtcService.getMinKline?scale=5&datalen=288&symbol="
	coinBar = 5 * time.Minute
)

type coin struct {
	code, name, pinyin, abbr string
	symbol                   string // of the minute line; quotes put btc_ before it
}

// The codes end up in the data file, so none is ever renamed.
var coins = []coin{
	{"cc_btc", "比特币", "bitebi", "btb", "btcbtcusd"},
	{"cc_eth", "以太坊", "yitaifang", "ytf", "btcethusd"},
	{"cc_sol", "索拉纳", "suolana", "sln", "btcsolusd"},
	{"cc_bnb", "币安币", "bianbi", "bab", "btcbnbusd"},
	{"cc_xrp", "瑞波币", "ruibobi", "rbb", "btcxrpusd"},
	{"cc_ada", "艾达币", "aidabi", "adb", "btcadausd"},
	{"cc_trx", "波场", "bochang", "bc", "btctrxusd"},
	{"cc_avax", "雪崩币", "xuebengbi", "xbb", "btcavaxusd"},
	{"cc_doge", "狗狗币", "gougoubi", "ggb", "btcdogeusdt"}, // Sina has no dollar pair
}

func coinOf(code string) (coin, bool) {
	i := slices.IndexFunc(coins, func(c coin) bool { return c.code == code })
	if i < 0 {
		return coin{}, false
	}
	return coins[i], true
}

// IsCoin reports whether code is one of the coins there are quotes for.
func IsCoin(code string) bool {
	_, ok := coinOf(code)
	return ok
}

// Coins is every coin there is, in the order to offer them.
func Coins() []Match {
	out := make([]Match, len(coins))
	for i, c := range coins {
		out[i] = Match{Code: c.code, Name: c.name}
	}
	return out
}

// coinNamed is whether query is the whole of a coin's ticker, Chinese name or
// pinyin, or its code.
func coinNamed(code, query string) bool {
	c, ok := coinOf(code)
	q := strings.ToLower(strings.TrimSpace(query))
	return ok && (q == c.code || q == c.code[3:] || q == c.name || q == c.pinyin)
}

// FindCoins is those query names, by symbol, Chinese name or pinyin, with no
// request made. Matches carry no abbreviation: it would give a coin away.
func FindCoins(query string) []Match {
	q := strings.ToLower(strings.TrimSpace(query))
	han := strings.IndexFunc(q, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	// One letter would name too much.
	if q == "" || !han && len(q) < 2 {
		return nil
	}
	var out []Match
	for _, c := range coins {
		if han && strings.Contains(c.name, q) || !han && (strings.HasPrefix(c.code[3:], q) ||
			c.code == q || strings.HasPrefix(c.pinyin, q) || c.abbr == q) {
			out = append(out, Match{Code: c.code, Name: c.name})
		}
	}
	return out
}

// coinDecimals follows the size of the price: the sources give DOGE five
// places and BTC four of which two say nothing.
func coinDecimals(price float64) int {
	switch {
	case price >= 10:
		return 2
	case price >= 0.1:
		return 4
	}
	return 5
}

func parseCoin(code, value string) (Quote, bool) {
	c, _ := coinOf(code)
	// time, two zeros, previous, -, open, high, low, price, name, volume, date
	f := strings.Split(value, ",")
	if len(f) < 12 || num(f[8]) <= 0 {
		return Quote{}, false
	}
	q := build(code, c.name, f[5], f[3], f[8], f[6], f[7])
	q.Decimals, q.Source = coinDecimals(q.Price), Sina
	q.at(time.DateTime, f[11]+" "+f[0], shanghai)
	return q, true
}

// refusal is whether an answer is the service turning requests away. A
// firewall's page may also say 200.
func refusal(body string, err error) bool {
	var status statusError
	return errors.As(err, &status) && (status == 501 || status == 403 || status == 429 || status == 456) ||
		err == nil && strings.HasPrefix(strings.TrimSpace(body), "<")
}

// fetchCoins asks Sina whatever it is thought of for the rest, and never
// anyone else. Turned away, it is left alone for a while.
func (s *Store) fetchCoins(codes []string) map[string]Quote {
	s.mu.Lock()
	held := s.now().Before(s.coinsBlocked)
	s.mu.Unlock()
	if held {
		return nil
	}
	var names []string
	for _, code := range codes {
		c, _ := coinOf(code)
		names = append(names, "btc_"+c.symbol)
	}
	body, err := s.get(sinaURL+strings.Join(names, ","), sinaTimeout, "http://finance.sina.com.cn/", simplifiedchinese.GB18030)
	if refusal(body, err) {
		s.mu.Lock()
		s.coinsBlocked = s.now().Add(blockedFor)
		s.mu.Unlock()
	}
	if err != nil {
		return nil
	}
	values, got := vars(sinaVar, body), map[string]Quote{}
	for i, code := range codes {
		if q, ok := parseCoin(code, values[names[i]]); ok {
			got[code] = q
		}
	}
	return got
}

// coinDay is the UTC day of the bar that ends at end, and its place in it.
func coinDay(end time.Time) (date string, place int) {
	t := end.UTC().Add(-time.Second)
	return t.Format("20060102"), (t.Hour()*60 + t.Minute()) / 5
}

// extendCoin is Extend in bars of five minutes, each named by the time it
// ends, in China: the first of a day is "0805", the last "0800".
func (series Series) extendCoin(q Quote) Series {
	end := q.Time.Add(coinBar - time.Nanosecond).Truncate(coinBar)
	date, place := coinDay(end)
	label := end.In(shanghai).Format("1504")
	n := len(series.Times)
	last := -1
	if n > 0 {
		t, err := time.Parse("1504", series.Times[n-1])
		if err == nil {
			// China is eight hours on.
			_, last = coinDay(time.Date(2000, 1, 1, t.Hour()-8, t.Minute(), 0, 0, time.UTC))
		}
	}
	switch {
	case date < series.Date || date == series.Date && place < last:
		return series
	case date > series.Date:
		return Series{Date: date, Prev: q.DayClose, Times: []string{label}, Prices: []float64{q.Price}}
	case place == last:
		series.Prices = append(series.Prices[:n-1:n-1], q.Price)
	default:
		series.Times = append(series.Times[:n:n], label)
		series.Prices = append(series.Prices[:n:n], q.Price)
	}
	// The source's own figure for the start of the day, over that of the bars.
	if q.DayClose > 0 {
		series.Prev = q.DayClose
	}
	return series
}

// coinMinute is the day so far of code, on a host that refuses by itself.
func (s *Store) coinMinute(code string) (Series, error) {
	s.mu.Lock()
	held := s.now().Before(s.barsBlocked)
	s.mu.Unlock()
	if held {
		return Series{}, ErrHeld
	}
	c, _ := coinOf(code)
	body, err := s.get(coinURL+c.symbol, tencentTimeout, "", encoding.Nop)
	if refusal(body, err) {
		s.mu.Lock()
		s.barsBlocked = s.now().Add(blockedFor)
		s.mu.Unlock()
		return Series{}, ErrBlocked
	}
	if err != nil {
		return Series{}, err
	}
	return parseCoinMinute(body)
}

func parseCoinMinute(body string) (Series, error) {
	var r struct {
		Result struct {
			Data []struct{ D, C string }
		}
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return Series{}, err
	}
	var out Series
	before := 0.0 // the close of the bar before the day's first
	for _, bar := range r.Result.Data {
		end, err := time.ParseInLocation(time.DateTime, bar.D, shanghai)
		price := num(bar.C)
		if err != nil || price <= 0 {
			continue
		}
		if date, _ := coinDay(end); date != out.Date {
			out = Series{Date: date, Prev: before}
		}
		out.Times = append(out.Times, end.In(shanghai).Format("1504"))
		out.Prices = append(out.Prices, price)
		before = price
	}
	if len(out.Prices) == 0 {
		return Series{}, ErrNoSeries
	}
	if out.Prev <= 0 {
		out.Prev = out.Prices[0]
	}
	return out, nil
}
