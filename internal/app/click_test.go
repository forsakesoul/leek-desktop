package app

import (
	"maps"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

// tickPrices moves every price, as a refresh does.
func tickPrices(a *app) {
	prices := maps.Clone(a.prices.Peek())
	for code, q := range prices {
		q.Price++
		prices[code] = q
	}
	a.prices.Set(prices)
	series := maps.Clone(a.series.Peek())
	series["sh600519"] = quote.Series{Prev: 1526.75, Times: []string{"0930", "0931"}, Prices: []float64{1, prices["sh600519"].Price}}
	a.series.Set(series)
	a.drawn.Set(a.drawn.Peek() + 1)
}

// clickAcross presses on what is named, refreshes the quotes before the
// release, and releases.
func clickAcross(t *testing.T, a *app, tt *ui.Tester, name string) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no %s in %q", name, tt.Texts())
	}
	at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.Press(at, 0)
	tickPrices(a)
	tt.Frame()
	tt.Release(at)
	tt.Advance(time.Second)
}

// near is for places and sizes that differ by less than a row or a line can:
// platforms measure glyphs differently.
func near(a, b float32) bool { return a-b < 1 && b-a < 1 }

// Quotes are refreshed every few seconds: a click under way, and the place of
// the keyboard, outlast it.
func TestAClickOutlastsARefresh(t *testing.T) {
	for name, c := range map[string]struct {
		plain  bool
		button string
		done   func(a *app) bool
	}{
		"period":    {false, "Daily", func(a *app) bool { return a.edit.period.Peek() == daily }},
		"rename":    {false, "Rename", func(a *app) bool { return a.edit.naming.Peek() }},
		"remove":    {false, "Remove", func(a *app) bool { return a.edit.asking.Peek() }},
		"add rule":  {false, "Add alert rule", func(a *app) bool { return a.edit.ruling.Peek() }},
		"pin":       {false, (look.Look{Veiled: true}).Words().Pin, func(a *app) bool { return a.data.MenuBar == "sh600519" }},
		"holding":   {true, "编辑持仓", func(a *app) bool { return a.edit.holding.Peek() }},
		"list row":  {false, "edge/txkg", func(a *app) bool { return a.edit.selected.Peek() == "hk00700" }},
		"side line": {false, "Settings", func(a *app) bool { return a.edit.settings.Peek() }},
	} {
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			a.data.MenuBar, a.data.Plain = "hk00700", c.plain
			hold(a, "sh600519", 100, 1480)
			tt := ui.NewTester(a.mainView, 980, 900)
			tt.Advance(time.Second)
			if name != "list row" { // a row has no focus of its own
				if err := tt.Focus(c.button); err != nil {
					t.Fatal(err, tt.Texts())
				}
				tickPrices(a)
				tt.Frame()
				if !tt.Focused(c.button) {
					t.Error("the refresh takes the focus")
				}
			}
			clickAcross(t, a, tt, c.button)
			if !c.done(a) {
				t.Error("the click is lost")
			}
		})
	}
}

func TestAReadingOutlastsARefresh(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 700)
	tt.Advance(time.Second)
	r, ok := tt.Find("09:30") // under the left end of the chart
	if !ok {
		t.Fatalf("no chart in %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + 2, Y: r.Y - 40})
	tt.Frame()
	if a.edit.hover.Peek() != 0 {
		t.Fatalf("reading %d at %+v", a.edit.hover.Peek(), r)
	}
	tickPrices(a)
	tt.Frame()
	if a.edit.hover.Peek() != 0 || !tt.HasText("09:30  1.00 ms") {
		t.Errorf("reading %d: %q", a.edit.hover.Peek(), tt.Texts())
	}
}
