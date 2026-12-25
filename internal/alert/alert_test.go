package alert

import (
	"slices"
	"strings"
	"testing"
	"time"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

var start = time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC) // 10:00 in China

var (
	up, down   = store.Rule{Target: 11}, store.Rule{Below: true, Target: 9}
	rise, fall = store.Rule{Change: true, Target: 5}, store.Rule{Change: true, Below: true, Target: -3}
	everyRule  = []store.Rule{up, down, rise, fall}
)

// stock is a quote against a previous close of 10.
func stock(code string, price float64, at time.Time) quote.Quote {
	return quote.Quote{Code: code, Price: price, PrevClose: 10, Percent: (price - 10) * 10, Time: at, Source: quote.Sina}
}

// run feeds rounds a minute apart and lists what each told.
func run(code string, rules []store.Rule, rounds ...quote.Quote) []([]store.Rule) {
	var j Judge
	var out [][]store.Rule
	for i, q := range rounds {
		var told []store.Rule
		for _, h := range j.Check([]quote.Quote{q}, map[string][]store.Rule{code: rules}, start.Add(time.Duration(i)*time.Minute)) {
			told = append(told, h.Rule)
		}
		out = append(out, told)
	}
	return out
}

func TestCrossing(t *testing.T) {
	at := func(price float64) quote.Quote { return stock("sh600000", price, start) }
	day2 := func(price float64) quote.Quote { return stock("sh600000", price, start.AddDate(0, 0, 1)) }
	with := func(q quote.Quote, change func(*quote.Quote)) quote.Quote { change(&q); return q }
	tencent := func(q *quote.Quote) { q.Source = quote.Tencent }
	for _, c := range []struct {
		name   string
		code   string
		rules  []store.Rule
		rounds []quote.Quote
		want   []int // how many each round tells
	}{
		{"first data", "sh600000", everyRule, []quote.Quote{at(12)}, []int{0}},
		{"exactly the target", "sh600000", []store.Rule{up, down}, []quote.Quote{at(10), at(11), at(10), at(10), at(10), at(9)}, []int{0, 1, 0, 0, 0, 1}},
		{"short of it", "sh600000", everyRule, []quote.Quote{at(10), at(10.4), at(9.8)}, []int{0, 0, 0}},
		{"both at once", "sh600000", everyRule, []quote.Quote{at(10), at(11.2)}, []int{0, 2}},
		{"back and forth within 3 minutes", "sh600000", []store.Rule{up}, []quote.Quote{at(10), at(11), at(10), at(11), at(10), at(11)}, []int{0, 1, 0, 0, 0, 1}},
		{"no price, then past it", "sh600000", []store.Rule{up}, []quote.Quote{at(10), at(0), at(0), at(12)}, []int{0, 0, 0, 1}},
		{"gap up on a new day", "sh600000", []store.Rule{rise}, []quote.Quote{at(10.6), day2(10.7)}, []int{0, 1}},
		{"an older day is passed over", "sh600000", []store.Rule{up}, []quote.Quote{day2(10), at(12), day2(10.5)}, []int{0, 0, 0}},
		{"another source, A share", "sh600000", []store.Rule{up}, []quote.Quote{at(10), with(at(12), tencent)}, []int{0, 1}},
		{"another source, US", "usr_aapl", []store.Rule{up}, []quote.Quote{stock("usr_aapl", 10, start), with(stock("usr_aapl", 12, start), tencent)}, []int{0, 0}},
		// After the close the change is against the close, not the day before.
		{"new US session", "usr_aapl", []store.Rule{up, rise}, []quote.Quote{
			stock("usr_aapl", 10, start),
			with(stock("usr_aapl", 12, start), func(q *quote.Quote) { q.PrevClose, q.Percent = 11, 9 }),
		}, []int{0, 1}},
		{"rose while asleep", "usr_aapl", []store.Rule{{Target: 250}}, []quote.Quote{
			with(stock("usr_aapl", 245, start), func(q *quote.Quote) { q.PrevClose = 240 }),
			with(stock("usr_aapl", 256, start), func(q *quote.Quote) { q.PrevClose = 249 }),
		}, []int{0, 1}},
		{"gap before the open", "usr_aapl", []store.Rule{{Target: 250}}, []quote.Quote{
			with(stock("usr_aapl", 249, start), func(q *quote.Quote) { q.PrevClose = 245 }),
			with(stock("usr_aapl", 253, start), func(q *quote.Quote) { q.PrevClose = 249 }),
		}, []int{0, 1}},
		// 20:00 in New York: the late 252 gives way to the close of 250.
		{"the late price gives way to the close", "usr_aapl", []store.Rule{{Below: true, Target: 251}}, []quote.Quote{
			with(stock("usr_aapl", 252, start), func(q *quote.Quote) { q.PrevClose = 250 }),
			with(stock("usr_aapl", 250, start), func(q *quote.Quote) { q.PrevClose = 245 }),
		}, []int{0, 0}},
		{"a future past midnight", "nf_AU0", []store.Rule{rise}, []quote.Quote{stock("nf_AU0", 10.6, start), stock("nf_AU0", 10.7, start.AddDate(0, 0, 1))}, []int{0, 0}},
		{"a future's new base", "nf_AU0", []store.Rule{rise}, []quote.Quote{stock("nf_AU0", 10.6, start), with(stock("nf_AU0", 10.6, start), func(q *quote.Quote) { q.PrevClose = 10.01 })}, []int{0, 1}},
		{"a fund's estimate", "110022", []store.Rule{rise}, []quote.Quote{
			{Code: "110022", Price: 1.02, Nav: 1, Percent: 2, Estimated: true, Time: start},
			{Code: "110022", Price: 1.06, Nav: 1, Percent: 6, Estimated: true, Time: start},
		}, []int{0, 1}},
		{"a fund's net value comes out", "110022", []store.Rule{rise}, []quote.Quote{
			{Code: "110022", Price: 1.02, Nav: 1, Percent: 2, Estimated: true, Time: start},
			{Code: "110022", Price: 1.07, Nav: 1.07, Percent: 7, Time: start},
		}, []int{0, 0}},
	} {
		got := run(c.code, c.rules, c.rounds...)
		for i, want := range c.want {
			if len(got[i]) != want {
				t.Errorf("%s: round %d told %v, want %d", c.name, i, got[i], want)
			}
		}
	}
}

func TestQuietTimeIsWallClock(t *testing.T) {
	var j Judge
	rules := map[string][]store.Rule{"sh600000": {up}}
	now := time.Now()
	j.Check([]quote.Quote{stock("sh600000", 10, start)}, rules, now)
	j.Check([]quote.Quote{stock("sh600000", 12, start)}, rules, now)
	for _, at := range j.fired {
		if strings.Contains(at.String(), "m=") {
			t.Errorf("kept the monotonic reading: %v", at)
		}
	}
}

// A coin's source turns the date and the base apart, in either order.
func TestACoinsDayTurnsWithItsBase(t *testing.T) {
	eve := time.Date(2026, 12, 24, 23, 58, 0, 0, time.UTC)
	quoted := func(minute int, price, prev float64) quote.Quote {
		return quote.Quote{Code: "cc_btc", Price: price, PrevClose: prev, Percent: (price - prev) / prev * 100, Time: eve.Add(time.Duration(minute) * time.Minute), Source: quote.Sina}
	}
	rise := store.Rule{Change: true, Target: 5}
	price := store.Rule{Target: 112}
	for _, c := range []struct {
		name   string
		rounds []quote.Quote
		told   map[int]store.Rule // by round
	}{
		{"the date first", []quote.Quote{quoted(0, 106, 100), quoted(3, 107, 100), quoted(4, 107, 106), quoted(5, 113, 106)},
			map[int]store.Rule{3: rise}},
		{"the base first", []quote.Quote{quoted(0, 106, 100), quoted(1, 106, 106), quoted(3, 106, 106), quoted(4, 113, 106)},
			map[int]store.Rule{3: rise}},
		{"both at once", []quote.Quote{quoted(0, 100, 100), quoted(3, 113, 106), quoted(4, 113, 106)},
			map[int]store.Rule{1: rise}},
		{"the same base two days", []quote.Quote{quoted(0, 100, 100), quoted(3, 106, 100), quoted(4, 107, 100)},
			map[int]store.Rule{1: rise}},
		{"above it already, the base the same", []quote.Quote{quoted(0, 106, 100), quoted(3, 107, 100)},
			map[int]store.Rule{}},
	} {
		for i, told := range run("cc_btc", []store.Rule{rise}, c.rounds...) {
			var want []store.Rule
			if r, ok := c.told[i]; ok {
				want = []store.Rule{r}
			}
			if !slices.Equal(told, want) {
				t.Errorf("%s: round %d told %v, want %v", c.name, i, told, want)
			}
		}
		// A price rule knows nothing of days.
		var times int
		for _, told := range run("cc_btc", []store.Rule{price}, c.rounds...) {
			times += len(told)
		}
		want := 0
		if c.rounds[len(c.rounds)-1].Price >= price.Target {
			want = 1
		}
		if times != want {
			t.Errorf("%s: the price told %d times, want %d", c.name, times, want)
		}
	}
}
