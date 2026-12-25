package app

import (
	"image"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

const marked = "sh600519" // at 1531.44, closed before at 1526.75

// ruled gives the plain look a holding and rules, leaving the quotes as they are.
func ruled(t *testing.T, a *app, cost float64, rules ...store.Rule) {
	t.Helper()
	a.data.Plain = true
	a.data.Holdings, a.data.Alerts.Rules = map[string]store.Holding{}, map[string][]store.Rule{marked: rules}
	if cost > 0 {
		a.data.Holdings[marked] = store.Holding{Quantity: 100, Cost: cost}
	}
	a.saved.Set(a.data.Clone())
}

func price(v float64) store.Rule   { return store.Rule{Target: v} }
func percent(v float64) store.Rule { return store.Rule{Change: true, Target: v} }

func TestMarksAreTheCostAndTheNearestAlerts(t *testing.T) {
	a := newTestApp(t)
	q := a.prices.Peek()[marked]
	l := look.Look{}
	said := func(period int) (out []string, room int) {
		marks, room := a.marks(l, marked, q, period)
		for _, m := range marks {
			out = append(out, m.text)
		}
		return out, room
	}
	check := func(step string, period, wantRoom int, want ...string) {
		t.Helper()
		if got, room := said(period); !reflect.DeepEqual(got, want) || room != wantRoom {
			t.Errorf("%s: %q of %d, want %q of %d", step, got, room, want, wantRoom)
		}
	}
	ruled(t, a, 1480, price(1600), price(1540), price(1400), percent(-1), percent(0.5))
	// -1% of 1526.75 is 1511.48 and +0.5% 1534.38: of the close before.
	check("live", live, 6, "成本 1,480", "提醒 −1%", "提醒 +0.5%")
	// A percentage is left out before the nearest are picked, not after.
	check("daily", daily, 4, "成本 1,480", "提醒 1,400", "提醒 1,540")
	check("weekly", weekly, 4, "成本 1,480", "提醒 1,400", "提醒 1,540")
	a.data.Alerts.Off = true
	a.saved.Set(a.data.Clone())
	check("alerts off", live, 1, "成本 1,480")
	if got, _ := a.marks(look.Look{Veiled: true}, marked, q, live); got != nil {
		t.Errorf("veiled: %v", got)
	}
}

// plot is the pixels of the chart.
func plot(t *testing.T, tt *ui.Tester, name string) image.Image {
	t.Helper()
	tt.Advance(time.Second)
	r, ok := tt.Find(name)
	if !ok {
		t.Fatal(name, tt.Texts())
	}
	return tt.Image().SubImage(image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)))
}

// changed is the columns in which two shots of the same plot differ, as
// fractions of its width.
func changed(t *testing.T, was, is image.Image) (from, to float64) {
	t.Helper()
	b := was.Bounds()
	if b != is.Bounds() {
		t.Fatal("the plot moved", b, is.Bounds())
	}
	from, to = 1, 0
	for x := b.Min.X; x < b.Max.X; x++ {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if was.At(x, y) != is.At(x, y) {
				at := float64(x-b.Min.X) / float64(b.Dx())
				from, to = min(from, at), max(to, at)
				break
			}
		}
	}
	return from, to
}

func TestTheDaysLineHasTheMarks(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, wideW, 900)
	chart := look.Look{}.Words().Chart
	ruled(t, a, 0)
	bare := plot(t, tt, chart)
	if tt.HasText("成本") {
		t.Error("a note with no lines")
	}
	// Across the whole of it: the day ran from 1518 to 1531.
	for name, set := range map[string]func(){
		"cost":  func() { ruled(t, a, 1522) },
		"alert": func() { ruled(t, a, 0, price(1525)) },
	} {
		set()
		if from, to := changed(t, bare, plot(t, tt, chart)); from > .05 || to < .9 {
			t.Errorf("%s: drawn from %.2f to %.2f", name, from, to)
		}
	}
	// Beyond the chart nothing is drawn, nor is it squeezed to fit.
	ruled(t, a, 1480, price(1600))
	if from, to := changed(t, bare, plot(t, tt, chart)); from <= to {
		t.Errorf("out of range: changed from %.2f to %.2f", from, to)
	}
	for _, want := range []string{"成本 1,480 图外 ↓", "提醒 1,600 图外 ↑"} {
		if !tt.HasText(want) {
			t.Error("no", want, tt.Texts())
		}
	}
	var spoken []string
	for _, n := range tt.AccessAll() {
		spoken = append(spoken, n.Name)
	}
	if all := strings.Join(spoken, "|"); !strings.Contains(all, "成本 1,480，低于图中范围") {
		t.Error("not said to a screen reader", all)
	}
}

// days is n days ending the 24th of December 2026, with volume.
func days(n int, volume float64) []quote.Candle {
	out := make([]quote.Candle, n)
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	for i := n - 1; i >= 0; i-- {
		close := 1526.75 - float64((n-1-i)%7*6)
		out[i] = quote.Candle{Day: day.Format("20060102"), Open: close - 3, High: close + 9, Low: close - 9, Close: close, Volume: volume * float64(1+i%3)}
		for day = day.AddDate(0, 0, -1); day.Weekday() == time.Saturday || day.Weekday() == time.Sunday; {
			day = day.AddDate(0, 0, -1)
		}
	}
	return out
}

func dailyChart(t *testing.T, volume float64) (*app, *ui.Tester) {
	a := newTestApp(t)
	sets := map[string]candleSet{marked: {Version: candleVersion, Days: days(130, volume)}}
	a.kline.sets = &sets
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	prices := a.prices.Peek()
	q := prices[marked]
	q.Time, q.Volume = time.Date(2026, 12, 25, 7, 0, 0, 0, time.UTC), 3120000
	prices[marked] = q
	a.prices.Set(prices)
	a.edit.period.Set(daily)
	return a, ui.NewTester(a.mainView, wideW, 900)
}

func TestTheDailyChartMarksItsEndAlone(t *testing.T) {
	a, tt := dailyChart(t, 1e6)
	ruled(t, a, 0)
	chart := look.Look{}.Words().Chart
	bare := plot(t, tt, chart)
	ruled(t, a, 1510)
	// The plot ends before the values beside it.
	if from, to := changed(t, bare, plot(t, tt, chart)); from < .65 || from > .85 || to <= from {
		t.Errorf("drawn from %.2f to %.2f", from, to)
	}
	if !tt.HasText("对比现价：") || !tt.HasText("成本 1,510") {
		t.Error(tt.Texts())
	}
}

func TestVolume(t *testing.T) {
	_, tt := dailyChart(t, 1e6)
	tt.Advance(time.Second)
	// The latest is today's, out of the quote.
	if !tt.HasText("312万") {
		t.Error("no volume of the latest day", tt.Texts())
	}
	with := plot(t, tt, look.Look{}.Words().Chart)
	// Of the same prices: only the bars can tell these apart.
	_, loud := dailyChart(t, 5e6)
	if from, to := changed(t, with, plot(t, loud, look.Look{}.Words().Chart)); from > .1 || to < .7 {
		t.Errorf("the bars differ from %.2f to %.2f", from, to)
	}

	a, bare := dailyChart(t, 0)
	prices := a.prices.Peek()
	q := prices[marked]
	q.Volume = 0
	prices[marked] = q
	a.prices.Set(prices)
	bare.Advance(time.Second)
	for _, n := range bare.AccessAll() {
		if strings.HasPrefix(n.Name, "成交量") {
			t.Error("a number with no volume to show:", n.Name)
		}
	}
	a, veiled := dailyChart(t, 1e6)
	a.toggleLook()
	a.edit.period.Set(daily)
	veiled.Advance(time.Second)
	for _, text := range veiled.Texts() {
		if strings.Contains(text, "万") {
			t.Error("veiled:", text)
		}
	}
}

func TestTheNoteKeepsItsHeightAsThePriceMoves(t *testing.T) {
	a := newTestApp(t)
	// Beside the list the detail is at its narrowest.
	tt := ui.NewTester(a.mainView, wideW, 1000)
	ruled(t, a, 1480, price(1535), price(1600))
	button := func() float32 {
		t.Helper()
		tt.Advance(time.Second)
		r, ok := tt.Find(look.Look{}.Words().EditHolding)
		if !ok {
			t.Fatal(tt.Texts())
		}
		return r.Y
	}
	was := button()
	for _, at := range []float64{1520, 1540, 1700, 1400} {
		prices := a.prices.Peek()
		q := prices[marked]
		q.Price = at
		prices[marked] = q
		a.prices.Set(prices)
		if is := button(); is != was {
			t.Errorf("at %v the button moved from %v to %v", at, was, is)
		}
	}
}

// With two lines there could be, the narrow detail holds two rows open,
// however many the price leaves to be named; with one, one.
func TestTheNarrowNoteHasRoomForTwoRows(t *testing.T) {
	below := func(cost float64, note string, rules ...store.Rule) float32 {
		a := newTestApp(t)
		tt := ui.NewTester(a.mainView, wideW, 1000)
		ruled(t, a, cost, rules...)
		tt.Advance(time.Second)
		first, ok := tt.Find(note)
		next, found := tt.Find(look.Look{}.Words().Open)
		if !ok || !found {
			t.Fatal(tt.Texts())
		}
		return next.Y - first.Y
	}
	one := below(1480, "成本 1,480 图外 ↓")
	two := below(1480, "成本 1,480 图外 ↓", price(1600))
	three := below(1480, "成本 1,480 图外 ↓", price(1600), price(1700))
	alerts := below(0, "提醒 1,400 图外 ↓", price(1400), price(1700))
	if two-one != markRowsTwo-markRow || three != two || alerts != two {
		t.Errorf("room below the note: %v of one line, %v of two, %v of three, %v of two alerts", one, two, three, alerts)
	}
}

// Both rows lie within the room held for them, long numbers too.
func TestTheSecondRowOfTheNoteFits(t *testing.T) {
	for _, c := range []struct {
		cost        float64
		rules       []store.Rule
		first, last string
	}{
		{1480, []store.Rule{price(1600), price(1400)}, "成本 1,480 图外 ↓", "提醒 1,600 图外 ↑"},
		{1496.6667, []store.Rule{price(1600.55)}, "成本 1,496.6667 图外 ↓", "提醒 1,600.55 图外 ↑"},
		{0, []store.Rule{price(1400.55), price(21500.5)}, "提醒 1,400.55 图外 ↓", "提醒 21,500.5 图外 ↑"},
	} {
		a := newTestApp(t)
		tt := ui.NewTester(a.mainView, wideW, 1000)
		ruled(t, a, c.cost, c.rules...)
		tt.Advance(time.Second)
		first, ok := tt.Find(c.first)
		last, found := tt.Find(c.last)
		next, more := tt.Find(look.Look{}.Words().Open)
		if !ok || !found || !more {
			t.Fatal(c.first, tt.Texts())
		}
		if bottom := max(first.Y+first.H, last.Y+last.H); bottom-first.Y > markRowsTwo || bottom >= next.Y {
			t.Errorf("%v: the rows take %v", c.first, bottom-first.Y)
		}
	}
}
