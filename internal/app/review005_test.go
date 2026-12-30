package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

func TestAHongKongIndexHasNoVolume(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 30, 0, 0, time.UTC)
	days := []quote.Candle{{Day: "20261223", Close: 2}}
	for code, want := range map[string]float64{"hkHSI": 0, "hkHSTECH": 0, "hk00700": 500} {
		q := quote.Quote{Code: code, Time: now, Price: 2, Open: 1, High: 3, Low: 1, DayClose: 2, Volume: 500}
		if got := quote.WithQuote(days, q, now); len(got) != 2 || got[1].Volume != want {
			t.Errorf("%s: today's %+v, want volume %v", code, got, want)
		}
	}
}

// A holding taken away under the dialog, as by undoing a restore, is not put
// back by saving.
func TestSavingDoesNotBringAHoldingBack(t *testing.T) {
	a, tt := buying(t)
	a.edit.holdingWay.Set(1)
	a.edit.bought.Set("50")
	a.edit.paid.Set("1530")
	a.data.SetHolding("sh600519", store.Holding{})
	a.saved.Set(a.data.Clone())
	tt.Advance(time.Second)
	a.saveHolding()
	if len(a.data.Holdings) != 0 || a.edit.holding.Peek() {
		t.Errorf("held %v, open %v", a.data.Holdings, a.edit.holding.Peek())
	}
}

func TestWhatIsWrongIsSaidOfTheWayItWasTypedIn(t *testing.T) {
	a, tt := buying(t)
	wrong := look.Look{}.Error(store.ErrHolding)
	a.edit.cost.Set("")
	a.saveHolding()
	tt.Advance(time.Second)
	if !tt.HasText(wrong) {
		t.Fatal("nothing said", tt.Texts())
	}
	press(t, tt, "加仓")
	tt.Advance(time.Second)
	if tt.HasText(wrong) {
		t.Error("still said of the other way", tt.Texts())
	}
	a.edit.bought.Set("50")
	tt.Advance(time.Second)
	if tt.HasText(wrong) || !tt.HasText(look.Look{}.AddHint()) {
		t.Error("half typed is not yet wrong", tt.Texts())
	}
	a.edit.paid.Set("x")
	tt.Advance(time.Second)
	if !tt.HasText(wrong) || tt.HasText(look.Look{}.AddHint()) {
		t.Error("both typed, and no word of why", tt.Texts())
	}
}

func TestVeiledTheButtonsOfTheHoldingFit(t *testing.T) {
	a := newTestApp(t)
	hold(a, "sh600519", 100, 1480)
	tt := ui.NewTester(a.mainView, wideW, 800)
	a.editHolding("sh600519")
	tt.Advance(time.Second)
	field, ok := tt.AccessByRole(ui.RoleTextField, "Units")
	save, found := tt.AccessByRole(ui.RoleButton, "Save")
	if !ok || !found {
		t.Fatal(tt.Texts())
	}
	if over := save.Bounds.X + save.Bounds.W - field.Bounds.X - field.Bounds.W; over > .5 {
		t.Errorf("Save stands %v past the fields", over)
	}
}

func TestLongPricesStandInOneColumn(t *testing.T) {
	a, tt, _ := facing(t, "sh600519")
	columns := func(at float64) bool {
		prices := a.prices.Peek()
		q := prices[marked]
		q.Open, q.High, q.Low, q.DayClose = at, at, at, at
		prices[marked] = q
		a.prices.Set(prices)
		return near(rect(t, tt, "今开").Y, rect(t, tt, "昨收").Y)
	}
	if !columns(999999) || columns(1000000) {
		t.Error("the columns do not give way at seven figures")
	}
}
