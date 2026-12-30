package app

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

// sina answers for whatever A shares and US codes it is asked for, and keeps
// what was asked. Tencent is unreachable.
type sina struct {
	mu    sync.Mutex
	down  bool
	asked []string // the list of each request
}

func (n *sina) RoundTrip(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, list, ok := strings.Cut(r.URL.String(), "list=")
	if !ok {
		return nil, errors.New("not Sina")
	}
	n.asked = append(n.asked, list)
	if n.down {
		return nil, errors.New("no network")
	}
	var body strings.Builder
	for _, code := range strings.Split(list, ",") {
		f := make([]string, 38)
		if strings.HasPrefix(code, "usr_") {
			f[0], f[1], f[26] = "x", "101", "100"
		} else {
			f[0], f[1], f[2], f[3] = "x", "100", "100", "101"
		}
		body.WriteString("var hq_str_" + code + "=\"" + strings.Join(f, ",") + "\";\n")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body.String()))}, nil
}

func (n *sina) requests() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.asked)
}

// ticking is a plain app that ticks, with a main window in sight as far as it
// knows. Answers wait in the channel to be taken in.
func ticking(t *testing.T, stocks ...string) (*app, *sina, chan func()) {
	a := newTestApp(t)
	net := &sina{}
	a.quotes = quote.New(&http.Client{Transport: net}, false, nil)
	a.data.Stocks, a.data.FundGroups, a.data.Plain = stocks, nil, true
	a.saved.Set(a.data.Clone())
	a.prices.Set(map[string]quote.Quote{})
	a.closeDetail()
	answers := make(chan func(), 16)
	a.onMain = func(f func()) { answers <- f }
	a.onScreen = func() bool { return true }
	// A Saturday, and it stays one: what is asked again goes by the clock.
	clock := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return clock }
	timer := time.AfterFunc(time.Hour, func() {})
	a.timer, a.release = timer, func() {}
	t.Cleanup(func() { timer.Stop() })
	return a, net, answers
}

// take takes in every answer, one for each group of codes asked for.
func take(answers chan func()) {
	for range 20 { // more than that is asking again and again
		select {
		case f := <-answers:
			f()
		case <-time.After(300 * time.Millisecond):
			return
		}
	}
}

// line is what a screen reader says of the indexes, "" without the line.
func line(tt *ui.Tester) string {
	for _, n := range tt.AccessAll() {
		if strings.HasPrefix(n.Name, "大盘指数，") {
			return n.Name
		}
	}
	return ""
}

func priced(a *app, codes ...string) {
	market := map[string]quote.Quote{}
	for i, code := range codes {
		market[code] = quote.Quote{Code: code, Price: 3557.74 + float64(i), Percent: -0.73}
	}
	a.market.Set(market)
}

func TestAnIndexListedIsAskedForOnce(t *testing.T) {
	a, net, answers := ticking(t, "sh000001", "sh600519")
	a.listOn = true
	a.tick()
	take(answers)
	got := net.requests()
	if len(got) != 1 || strings.Count(got[0], "sh000001") != 1 || !strings.Contains(got[0], "usr_ixic") {
		t.Errorf("asked %q", got)
	}
}

func TestTheIndexesCountForNothingElse(t *testing.T) {
	a, _, answers := ticking(t, "sh600519")
	hold(a, "sh600519", 100, 90)
	a.tick()
	take(answers)
	sum, listed := a.summary(), a.data.Codes()
	// New York trades, Shanghai sleeps.
	night := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	a.listOn = true
	if d := a.pace(night); d != quote.Idle {
		t.Errorf("pace %v", d)
	}
	a.tick()
	take(answers)
	if _, ok := a.market.Peek()["usr_ixic"]; !ok || a.market.Peek()["usr_ixic"].Price != 101 {
		t.Fatalf("market %v", a.market.Peek())
	}
	prices := a.prices.Peek()
	if len(prices) != 1 || prices["sh600519"].Price != 101 {
		t.Errorf("listed prices %v", prices)
	}
	if now := a.summary(); now.Today != sum.Today || now.Total != sum.Total {
		t.Errorf("sums %v, were %v", now, sum)
	}
	if !slices.Equal(a.data.Codes(), listed) || a.pace(night) != quote.Idle {
		t.Error("an index got into what is listed")
	}
}

// What is asked for and what is shown go together.
func TestWhenThereAreNoIndexes(t *testing.T) {
	for name, hide := range map[string]func(a *app){
		"veiled":        func(a *app) { a.data.Plain = false },
		"off":           func(a *app) { a.data.NoMarket = true },
		"nothing":       func(a *app) { a.data.Stocks = nil },
		"no window":     func(a *app) { a.onScreen = func() bool { return false } },
		"list put away": func(a *app) { a.openCode("sh600519"); a.edit.noList.Set(true) },
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := ticking(t, "sh600519")
			a.timer.Stop()
			a.timer = nil
			priced(a, "sh000001", "hkHSI", "usr_ixic")
			tt := ui.NewTester(a.mainView, 980, 600)
			tt.Advance(time.Second)
			if line(tt) == "" || len(a.marketCodes()) != 3 {
				t.Fatalf("no line to begin with: %q %v", line(tt), a.marketCodes())
			}
			hide(a)
			a.saved.Set(a.data.Clone())
			tt.Advance(time.Second)
			if codes := a.marketCodes(); codes != nil {
				t.Errorf("asks for %v", codes)
			}
			// Without a window there is nothing to draw on.
			if name != "no window" && line(tt) != "" {
				t.Errorf("shows %q", line(tt))
			}
		})
	}
}

func TestHoldingOptionShowsNoIndexes(t *testing.T) {
	if !look.Mac {
		t.Skip("only macOS peeks")
	}
	a, _, _ := ticking(t, "sh600519")
	a.timer.Stop()
	a.timer = nil
	a.data.Plain = false
	a.saved.Set(a.data.Clone())
	priced(a, "sh000001")
	tt := ui.NewTester(a.mainView, 980, 600)
	tt.HoldModifiers(ui.Alt)
	tt.Advance(time.Second)
	if !tt.HasText("搜索代码或名称") {
		t.Fatal("no peek", tt.Texts())
	}
	if line(tt) != "" || tt.HasExactText("上证") || a.marketCodes() != nil {
		t.Errorf("%q %v", line(tt), a.marketCodes())
	}
}

func TestEachFilterHasItsIndexesInTheSamePlace(t *testing.T) {
	a, _, _ := ticking(t, "sh600519", "hk00700", "usr_aapl")
	a.timer.Stop()
	a.timer = nil
	a.data.FundGroups = append(a.data.FundGroups, newTestApp(t).data.FundGroups[0])
	a.saved.Set(a.data.Clone())
	priced(a, allIndexes...)
	tt := ui.NewTester(a.mainView, 980, 600)
	head := float32(0)
	for filter, names := range map[string]string{
		"all": "上证 恒生 纳指", "futures": "上证 恒生 纳指", "crypto": "上证 恒生 纳指",
		"a": "上证 深证 创业板", "g0": "上证 深证 创业板", "hk": "恒生 恒生科技", "us": "标普 纳指",
	} {
		a.pickFilter(filter, true)
		tt.Advance(time.Second)
		var got []string
		for _, name := range []string{"上证", "深证", "创业板", "恒生", "恒生科技", "标普", "纳指"} {
			if tt.HasExactText(name) {
				got = append(got, name)
			}
		}
		if strings.Join(got, " ") != names {
			t.Errorf("%s shows %v", filter, got)
		}
		r, _ := tt.Find("名称")
		if head == 0 {
			head = r.Y
		}
		if r.Y != head {
			t.Errorf("%s: the head moves from %v to %v", filter, head, r.Y)
		}
	}
}

func TestAMissingIndexAndAFailedFetch(t *testing.T) {
	a, net, answers := ticking(t, "sh600519")
	tt := ui.NewTester(a.mainView, 980, 600)
	tt.Advance(time.Second) // the window asks for what it has no price of
	take(answers)
	tt.Advance(time.Second)
	got := line(tt)
	// Hong Kong is Tencent's alone, which is unreachable here.
	for _, want := range []string{"上证指数 101.00 +1.00%", "恒生指数 暂无", "纳斯达克综合指数 101.00 +1.00%"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if !tt.HasExactText("--") {
		t.Error("no dashes for the missing one")
	}
	net.mu.Lock()
	net.down = true
	net.mu.Unlock()
	a.tick()
	tt.Advance(time.Second)
	take(answers)
	tt.Advance(time.Second)
	if line(tt) != got {
		t.Errorf("after a failure %q", line(tt))
	}
}

func TestIndexesComingIntoSightAreAskedForOnce(t *testing.T) {
	a, net, answers := ticking(t, "sh600519")
	net.down = true
	tt := ui.NewTester(a.mainView, 980, 600)
	// settle lets what was asked for come back.
	settle := func() {
		for range 3 {
			tt.Advance(time.Second)
			take(answers)
		}
	}
	settle()
	n := len(net.requests())
	if n == 0 {
		t.Fatal("opening asks for nothing")
	}
	settle()
	if got := len(net.requests()); got != n {
		t.Errorf("a failure is asked again: %d then %d", n, got)
	}
	a.pickFilter("us", true)
	settle()
	got := net.requests()
	if len(got) <= n || !strings.Contains(got[len(got)-1], "usr_inx") {
		t.Errorf("another filter asks %q", got[n:])
	}
	net.mu.Lock()
	net.down = false
	net.mu.Unlock()
	a.pickFilter("a", true)
	settle()
	a.pickFilter("us", true)
	settle()
	n = len(net.requests())
	a.pickFilter("a", true)
	a.pickFilter("us", true)
	settle()
	if got := net.requests(); len(got) != n {
		t.Errorf("asked though all have a price: %q", got[n:])
	}
}

// Out of sight an index stands still, and its old number must not pass for
// today's when the line comes back.
func TestAnIndexOutOfSightTooLongIsAskedForAgain(t *testing.T) {
	for name, c := range map[string]struct {
		from time.Time
		soon time.Duration // within the interval of its market
		late time.Duration // past it
	}{
		"open":   {time.Date(2026, 12, 25, 2, 30, 0, 0, time.UTC), 4 * time.Second, 6 * time.Second},
		"closed": {time.Date(2026, 12, 27, 2, 30, 0, 0, time.UTC), 4 * time.Minute, 6 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			a, net, answers := ticking(t, "sh600519")
			clock := c.from
			a.now = func() time.Time { return clock }
			net.down = true // a failure counts as having asked
			shown := true
			a.onScreen, a.listOn = func() bool { return shown }, true
			a.edit.filter.Set("a")
			asks := func() int {
				n := len(net.requests())
				a.wantMarket()
				take(answers)
				return len(net.requests()) - n
			}
			if asks() == 0 {
				t.Fatal("not asked to begin with")
			}
			shown = false
			asks()
			shown, clock = true, c.from.Add(c.soon)
			if asks() != 0 {
				t.Error("asked again within the interval")
			}
			clock = c.from.Add(c.late)
			if asks() == 0 {
				t.Error("an old number is left standing")
			}
			if asks() != 0 {
				t.Error("asked twice at once")
			}
		})
	}
}

// A window that hiding everything kept is asked for anew as it comes back.
func TestHidingAllAndBackAsksForTheIndexesAgain(t *testing.T) {
	clock := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	a, on, _ := running(t, func() *app {
		a := newTestApp(t)
		a.data.Plain = true
		a.saved.Set(a.data.Clone())
		a.now = func() time.Time { return clock }
		return a
	})
	on(func() {
		a.open()
		a.listOn = true // as the view says once it is drawn
		a.wantMarket()
		a.toggleHidden()
		clock = clock.Add(time.Hour)
		a.toggleHidden()
		if got := a.indexAsked["sh000001"]; !got.Equal(clock) {
			t.Errorf("last asked %v, back at %v", got, clock)
		}
		a.window.Close()
	})
	on(func() {
		if a.listOn {
			t.Error("a closed window still has its list")
		}
	})
}

func TestANewIndexNumberKeepsTheClick(t *testing.T) {
	for _, name := range []string{"sh000001", "按涨跌幅排序，手动顺序"} {
		a, _, _ := ticking(t, "sh600519", "sh000001")
		a.timer.Stop()
		a.timer = nil
		a.data.Sort = "hand" // the head says so
		a.saved.Set(a.data.Clone())
		priced(a, "sh000001", "hkHSI", "usr_ixic")
		tt := ui.NewTester(a.mainView, 980, 600)
		tt.Advance(time.Second)
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("no %s in %q", name, tt.Texts())
		}
		at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.Press(at, 0)
		priced(a, "usr_ixic", "sh000001", "hkHSI")
		tt.Frame()
		tt.Release(at)
		tt.Advance(time.Second)
		if name == "sh000001" && a.edit.opened.Peek() != name || name != "sh000001" && a.data.Sort == "hand" {
			t.Errorf("the click on %s is lost", name)
		}
	}
}

func TestANarrowListDropsThePoints(t *testing.T) {
	for name, c := range map[string]struct {
		width  float32
		filter string
		chart  bool
		points bool
	}{
		"wide":          {980, "all", false, true},
		"least window":  {600, "a", false, false},
		"beside a day":  {sideWidth + 300 + 532, "a", true, false},
		"beside a day2": {sideWidth + 300 + 532, "all", true, false},
		"short of room": {sideWidth + 529, "a", false, false},
		"just enough":   {sideWidth + 530, "a", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := ticking(t, "sh600519")
			a.timer.Stop()
			a.timer = nil
			priced(a, allIndexes...)
			market := a.market.Peek()
			for code, q := range market {
				q.Percent = 10
				market[code] = q
			}
			if c.chart {
				a.openCode("sh600519")
				a.edit.period.Set(daily)
			}
			a.edit.filter.Set(c.filter)
			tt := ui.NewTester(a.mainView, c.width, 600)
			tt.Advance(time.Second)
			if got := tt.HasExactText("3,557.74"); got != c.points {
				t.Errorf("points shown %v: %q", got, tt.Texts())
			}
			// All three are whole, short of the right edge of the list.
			list, _ := tt.Find("search")
			head, _ := tt.Find("↓ 涨跌幅") // sorted unless said otherwise
			last := map[string]string{"a": "创业板", "all": "纳指"}[c.filter]
			r, ok := tt.Find(last)
			change, _ := tt.Find("+10.00%")
			if !ok || r.X+r.W+5+change.W > head.X+head.W+1 {
				t.Errorf("%s ends at %v, the list at %v (%v)", last, r.X+r.W+5+change.W, head.X+head.W, list)
			}
		})
	}
}

func TestTheIndexSetting(t *testing.T) {
	a, _, _ := ticking(t, "sh600519")
	a.timer.Stop()
	a.timer = nil
	a.openSettings()
	tt := ui.NewTester(a.mainView, 980, 800)
	tt.Advance(time.Second)
	if err := tt.Click("大盘指数"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	if !a.data.NoMarket || line(tt) != "" {
		t.Errorf("off %v, line %q", a.data.NoMarket, line(tt))
	}
	a.data.Plain = false
	a.saved.Set(a.data.Clone())
	a.openSettings()
	tt.Advance(time.Second)
	if _, ok := tt.AccessNamed("大盘指数"); ok || tt.HasText("大盘") {
		t.Errorf("the veiled settings tell of it: %q", tt.Texts())
	}
}
