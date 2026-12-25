package main

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/updates"
)

// source answers the candle requests from the samples, and remembers them.
type source struct {
	asked  []string // "sh600519 day"
	status int
	empty  bool
}

func (f *source) RoundTrip(r *http.Request) (*http.Response, error) {
	param := strings.Split(r.URL.Query().Get("param"), ",")
	body := ""
	if len(param) > 1 {
		f.asked = append(f.asked, param[0]+" "+param[1])
		file := map[string]string{"day": "internal/quote/testdata/kline_a.json", "week": "internal/quote/testdata/kline_aw.json"}[param[1]]
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		body = strings.ReplaceAll(string(b), "sh600519", param[0])
		if f.empty {
			body = `{"data":[]}`
		}
	}
	status := f.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// charting is a test app with a chart to ask for; wait runs what it posts to
// the main thread until the requests are done.
func charting(t *testing.T) (a *app, f *source, wait func()) {
	a = newTestApp(t)
	for _, code := range a.data.Stocks {
		a.abbrTried[code] = true
	}
	f = &source{}
	a.quotes = quote.New(&http.Client{Transport: f}, false, nil)
	a.shows = func() bool { return true }
	posted := make(chan func(), 64)
	a.onMain = func(fn func()) { posted <- fn }
	prices := a.prices.Peek()
	for code, q := range prices {
		q.Time = time.Now()
		prices[code] = q
	}
	wait = func() {
		for {
			select {
			case fn := <-posted:
				fn()
			case <-time.After(klinePause + seriesGap + 300*time.Millisecond):
				if !a.kline.busy {
					return
				}
			}
		}
	}
	return a, f, wait
}

func TestCandlesAreAskedForWhenShown(t *testing.T) {
	a, f, wait := charting(t)
	asked := func(want string) {
		t.Helper()
		wait()
		if got := strings.Join(f.asked, ", "); got != want {
			t.Errorf("asked %q, want %q", got, want)
		}
		f.asked = nil
	}
	a.wantCandles("sh600519", live)
	asked("")
	// Leafed past, only the one stopped at is asked for.
	a.wantCandles("sh600519", daily)
	a.wantCandles("sh000001", daily)
	a.wantCandles("sz000001", daily)
	asked("sz000001 day")
	a.wantCandles("sh600519", daily)
	asked("sh600519 day")
	a.wantCandles("sh600519", weekly) // the weeks only now
	asked("sh600519 week")
	a.wantCandles("sh600519", daily)
	a.wantCandles("sh600519", weekly)
	asked("")
	a.fetchCandles()
	asked("")

	c := (*a.kline.sets)["sh600519"]
	if len(c.Days) < 390 || len(c.Weeks) < 90 {
		t.Fatalf("kept %d days, %d weeks", len(c.Days), len(c.Weeks))
	}
	kept, err := os.ReadFile(a.data.Dir() + "/" + klineFile)
	if err != nil || strings.Contains(string(kept), "NaN") || !strings.Contains(string(kept), "sz000001") {
		t.Errorf("kept: %v", err)
	}
	// One taken off the list goes at the next write.
	a.data.Stocks = []string{"sh600519", "sh000001"}
	a.wantCandles("sh000001", daily)
	wait()
	if _, ok := (*a.kline.sets)["sz000001"]; ok {
		t.Error("keeps what is not listed")
	}
}

func TestNoCandlesIsAnAnswer(t *testing.T) {
	a, f, wait := charting(t)
	f.empty = true
	a.wantCandles("sh600519", daily)
	wait()
	a.fetchCandles()
	wait()
	if c := (*a.kline.sets)["sh600519"]; len(f.asked) != 1 || c.Day.OK.IsZero() {
		t.Errorf("asked %q, kept %+v", f.asked, c.Day)
	}
}

func TestRefusedCandlesHoldTheSeriesToo(t *testing.T) {
	a, f, wait := charting(t)
	f.status = http.StatusForbidden
	a.wantCandles("sh600519", daily)
	wait()
	a.wantCandles("sh000001", daily)
	wait()
	if len(f.asked) != 1 || !time.Now().Before(a.minutes.Until) || a.seriesDue("sh000001", time.Now()) {
		t.Errorf("asked %q, held till %v", f.asked, a.minutes.Until)
	}
	var kept minuteCache
	if !a.data.ReadCache(seriesFile, &kept) || kept.Until.IsZero() {
		t.Error("forgotten at a restart")
	}
}

func TestWeeksMovedByADividendAreAskedForAgain(t *testing.T) {
	a, f, wait := charting(t)
	a.wantCandles("sh600519", weekly)
	wait()
	sets := *a.kline.sets
	c := sets["sh600519"]
	if weeksStale(c.Weeks, c.Days) {
		t.Fatal("the samples disagree")
	}
	for i := range c.Weeks {
		c.Weeks[i].Close -= 20
	}
	c.Week.At = time.Now().Add(-time.Hour)
	sets["sh600519"] = c
	f.asked = nil
	if !weeksStale(c.Weeks, c.Days) {
		t.Fatal("not seen")
	}
	a.fetchCandles()
	wait()
	if strings.Join(f.asked, ", ") != "sh600519 week" {
		t.Errorf("asked %q", f.asked)
	}
}

func TestTheDetailWidensForAChart(t *testing.T) {
	for window, want := range map[float32]float32{700: 268, 880: 412, 980: 512, 1300: 520} {
		if got := chartWidth(window); got != want {
			t.Errorf("window %v: %v, want %v", window, got, want)
		}
	}
}

func TestChartsInBothLooks(t *testing.T) {
	a, _, wait := charting(t)
	a.wantCandles("sh600519", weekly)
	wait()
	a.onMain = func(func()) {}
	tt := ui.NewTester(a.mainView, 980, 700)
	draw := func() string {
		tt.Frame()
		tt.Advance(time.Second)
		return strings.Join(tt.Texts(), "\n")
	}
	draw()
	for _, period := range []int{daily, weekly} {
		a.edit.period.Set(period)
		a.data.Plain = false
		a.saved.Set(a.data.Clone())
		a.edit.hover.Set(3)
		draw()
		quiet := draw()
		noneRevealing(t, "veiled chart", tt.Texts())
		for _, word := range []string{"开", "高", "低", "收", "周", "120 ", "Start", "Baseline"} {
			if strings.Contains(quiet, word) {
				t.Errorf("period %d veiled says %q: %q", period, word, quiet)
			}
		}
		if n := redOrGreen(tt.Image()); n > 0 {
			t.Errorf("period %d veiled: %d red or green pixels", period, n)
		}
		a.data.Plain = true
		a.saved.Set(a.data.Clone())
		plain := draw()
		for _, word := range []string{"开", "收", "10 ", "120 "} {
			if !strings.Contains(plain, word) {
				t.Errorf("period %d plain lacks %q: %q", period, word, plain)
			}
		}
		if strings.Contains(plain, "今开") {
			t.Error("the day's prices stay beside the chart")
		}
	}
}

// A reading belongs to one chart.
func TestAnotherChartDropsTheReading(t *testing.T) {
	a, _, _ := charting(t)
	a.onMain = func(func()) {}
	a.wantCandles("sh600519", daily)
	for _, next := range []struct {
		code   string
		period int
	}{{"sh000001", daily}, {"sh000001", weekly}, {"sh000001", live}} {
		a.edit.hover.Set(5)
		a.wantCandles(next.code, next.period)
		if at := a.edit.hover.Peek(); at != -1 {
			t.Errorf("%+v: reading %d", next, at)
		}
	}
}

func TestWhatThereIsNoChartFor(t *testing.T) {
	a, f, wait := charting(t)
	f.status = http.StatusInternalServerError
	tt := ui.NewTester(a.mainView, 980, 700)
	a.edit.period.Set(daily)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	tt.Frame()
	wait()
	tt.Frame()
	if !tt.HasText("暂时取不到日线") {
		t.Errorf("failed: %q", tt.Texts())
	}
	a.minutes.Until = time.Now().Add(time.Hour)
	a.drawn.Set(a.drawn.Peek() + 1)
	tt.Frame()
	if want := "行情源暂停，约 " + a.minutes.Until.Format("15:04") + " 后再试"; !tt.HasText(want) {
		t.Errorf("held: %q", tt.Texts())
	}
	for _, text := range tt.Texts() {
		if strings.Contains(text, "分时数据") || strings.Contains(text, "quote:") {
			t.Errorf("the error itself shows: %q", text)
		}
	}
}

// A restart held by a failed write says why where the button is.
func TestSettingsSayWhyARestartDidNotHappen(t *testing.T) {
	a := newTestApp(t)
	a.updating.relaunch = func() {}
	a.upd.Set(updateView{State: updates.Ready, Version: "9.0.0"})
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		a.write() // there is a file to keep a copy of
		a.openSettings()
		bak := a.data.Dir() + "/data.json.bak"
		os.Remove(bak)
		if err := os.MkdirAll(bak+"/in-the-way", 0o700); err != nil {
			t.Error(err)
		}
		a.unsaved = true
		a.restart()
		if a.edit.updateNote.Peek() == nil {
			t.Error("the settings say nothing")
		}
		if a.window != nil {
			a.window.Close()
		}
	})
	<-done
}

// The chart's own choices redraw its parts, not the window under the keyboard.
func TestTheKeysStayPutBesideAChart(t *testing.T) {
	a, _, _ := charting(t)
	a.onMain = func(func()) {}
	tt := ui.NewTester(a.mainView, 980, 700)
	step := func(key ui.Key) {
		tt.Key(0, key)
		tt.Advance(time.Second)
	}
	if err := tt.Click("Daily"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	if tt.HasText("Trend") {
		t.Error("the list keeps its trend beside a chart")
	}
	step(ui.KeyRight)
	step(ui.KeyLeft)
	if got := a.edit.period.Peek(); got != daily {
		t.Errorf("the arrows left the period at %d", got)
	}
	step(ui.KeyRight)
	if got := a.edit.period.Peek(); got != weekly {
		t.Errorf("the arrows stopped at %d", got)
	}
	codes := a.data.Codes()
	if err := tt.Click("core/gzmt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	step(ui.KeyDown)
	step(ui.KeyDown)
	if got := a.edit.selected.Peek(); got != codes[2] {
		t.Errorf("the list stopped at %q, want %q", got, codes[2])
	}
	a.edit.period.Set(live)
	tt.Advance(time.Second)
	if !tt.HasText("Trend") {
		t.Error("the list does not get its trend back")
	}
}

// Beside a chart the stock and the period change under an open dialog, which
// widens and narrows the detail: the slider in hand is not made anew.
func TestTheSliderOutlastsTheChartChanging(t *testing.T) {
	a, _, _ := charting(t)
	a.onMain = func(func()) {}
	tt := ui.NewTester(a.mainView, 980, 700)
	a.edit.period.Set(daily)
	a.openSettings()
	tt.Advance(time.Second)
	slider, ok := tt.AccessByRole(ui.RoleSlider, "Opacity")
	done, ok2 := tt.AccessByRole(ui.RoleButton, "Done")
	if !ok || !ok2 {
		t.Fatal(tt.Texts())
	}
	r := slider.Bounds
	at := func(f float32) ui.Point { return ui.Point{X: r.X + 10 + f*(r.W-20), Y: r.Y + r.H/2} }
	tt.Press(at(1), 0)
	faded := a.data.Faded()
	for i, change := range []func(){
		func() { a.edit.selected.Set("hk00700") },
		func() { a.edit.period.Set(weekly) },
		func() { a.edit.selected.Set("110022") }, // no chart: the detail narrows
		func() { a.edit.selected.Set("usr_aapl") },
		func() { a.edit.period.Set(live) },
		func() { a.drawn.Set(a.drawn.Peek() + 1) },
		a.update,
	} {
		change()
		tt.Advance(100 * time.Millisecond)
		tt.MoveTo(at(.9 - float32(i)/10))
		tt.Frame()
		now, _ := tt.AccessByRole(ui.RoleSlider, "Opacity")
		button, _ := tt.AccessByRole(ui.RoleButton, "Done")
		if now.ID != slider.ID || button.ID != done.ID || a.data.Faded() <= faded {
			t.Fatalf("after change %d: slider %v, done %v, faded %d after %d", i, now.ID == slider.ID, button.ID == done.ID, a.data.Faded(), faded)
		}
		faded = a.data.Faded()
	}
	tt.Release(at(.3))
}

// A reading of candles stays on its day as quotes and candles arrive.
func TestACandleReadingOutlastsARefresh(t *testing.T) {
	a, _, wait := charting(t)
	tt := ui.NewTester(a.mainView, 980, 700)
	if err := tt.Click("Daily"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	wait()
	tt.Advance(time.Second)
	a.onMain = func(func()) {}
	n, ok := tt.AccessByRole(ui.RoleButton, "Add alert rule")
	if !ok {
		t.Fatal(tt.Texts())
	}
	for y := n.Bounds.Y - 40; a.edit.hover.Peek() < 0 && y > n.Bounds.Y-200; y -= 20 {
		tt.MoveTo(ui.Point{X: n.Bounds.X + 30, Y: y})
		tt.Frame()
	}
	at := a.edit.hover.Peek()
	if at < 0 {
		t.Fatalf("no reading: %q", tt.Texts())
	}
	tickPrices(a)
	tt.Frame()
	if got := a.edit.hover.Peek(); got != at {
		t.Errorf("reading %d, was %d", got, at)
	}
}

// Removing the only stock of a view while its candles are on the way ends the
// requests for it.
func TestRemovingTheOneOnShowEndsItsRequests(t *testing.T) {
	for filter, code := range map[string]string{"all": "sh600519", "hk": "hk00700"} {
		t.Run(filter, func(t *testing.T) {
			a, f, _ := charting(t)
			posted := make(chan func(), 64)
			a.onMain = func(fn func()) { posted <- fn }
			if filter == "all" {
				a.data.Stocks, a.data.FundGroups = []string{code}, nil
				a.saved.Set(a.data.Clone())
			}
			a.edit.filter.Set(filter)
			tt := ui.NewTester(a.mainView, 980, 700)
			if err := tt.Click("Daily"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			tt.Advance(time.Second)
			(<-posted)() // the pause is over
			(<-posted)() // its turn: the request is on the way
			a.change(func(d *store.Data) error { d.RemoveStock(code); return nil })
			tt.Advance(time.Second)
			for end := time.After(3 * seriesGap); ; {
				select {
				case fn := <-posted:
					fn()
					tt.Frame()
					continue
				case <-end:
				}
				break
			}
			if len(f.asked) != 1 {
				t.Errorf("asked %q", f.asked)
			}
			if _, ok := (*a.kline.sets)[code]; ok {
				t.Error("a record of what is not listed")
			}
		})
	}
}

// Narrowed there is no chart to ask for; widened it is asked for at once.
func TestAWindowWidenedAsksAtOnce(t *testing.T) {
	a, on, _ := running(t, func() *app {
		a := newTestApp(t)
		for _, code := range a.data.Stocks {
			a.abbrTried[code] = true
		}
		a.quotes = quote.New(&http.Client{Transport: &source{}}, false, nil)
		return a
	})
	on(func() {
		a.open()
		a.timer.Stop() // the next quotes would ask as well
	})
	on(func() { a.edit.period.Set(daily) })
	time.Sleep(klinePause / 3) // drawn, and not yet asked for
	on(func() {
		if a.kline.code != "sh600519" || a.kline.period != daily {
			t.Fatalf("the detail wants %q %d", a.kline.code, a.kline.period)
		}
		a.window.SetBounds(mygo.Rectangle{Width: 700, Height: 600})
	})
	time.Sleep(klinePause + 200*time.Millisecond)
	had := func() (n int) {
		on(func() { n = len((*a.kline.sets)["sh600519"].Days) })
		return n
	}
	if had() != 0 {
		t.Fatal("asked with no room for a chart")
	}
	on(func() { a.window.SetBounds(mygo.Rectangle{Width: 980, Height: 600}) })
	for end := time.Now().Add(15 * seriesGap); had() == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not asked for on widening")
		}
	}
}
