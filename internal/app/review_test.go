package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func rowPoint(t *testing.T, tt *ui.Tester, name string) ui.Point {
	t.Helper()
	tt.Advance(time.Second)
	r, ok := tt.Find(name)
	if !ok {
		t.Fatal(name, tt.Texts())
	}
	return ui.Point{X: r.X + 4, Y: r.Y + r.H/2}
}

func TestTheMarkIsTheOpenRowHoweverAPressEnds(t *testing.T) {
	a, tt, _ := window(t, wideW)
	marked := func(step, code string) {
		t.Helper()
		tt.Advance(time.Second)
		if o, m := a.edit.opened.Peek(), a.edit.selected.Peek(); o != code || m != code {
			t.Errorf("%s: opened %q, marked %q, want %q", step, o, m, code)
		}
	}
	away := func(p ui.Point) {
		tt.Press(p, 0)
		tt.MoveTo(ui.Point{X: 60, Y: 640})
		tt.Release(ui.Point{X: 60, Y: 640})
	}
	away(rowPoint(t, tt, "edge/txkg"))
	marked("released elsewhere with none open", "")
	press(t, tt, "core/gzmt")
	away(rowPoint(t, tt, "edge/txkg"))
	marked("released elsewhere", "sh600519")
	p := rowPoint(t, tt, "core/gzmt")
	tt.Drag(p, ui.Point{X: p.X, Y: p.Y + 6})
	marked("nudged on the open row", a.edit.opened.Peek())
	a.openCode("sh600519")
	at := time.Now().Add(time.Hour)
	a.now = func() time.Time { return at }
	p = rowPoint(t, tt, "core/gzmt")
	tt.ClickCount(p, 1)
	at = at.Add(150 * time.Millisecond)
	tt.ClickCount(p, 2)
	marked("double click on the open row", "")
}

func TestTheSecondOfADoubleClickDoesNotReachTheChart(t *testing.T) {
	a, tt, _ := window(t, 700)
	at := time.Now()
	a.now = func() time.Time { return at }
	press(t, tt, "core/gzmt")
	press(t, tt, "Daily")
	press(t, tt, "Chart")
	if a.edit.period.Peek() != live || a.data.NoChart {
		t.Errorf("at once: period %d, chart off %v", a.edit.period.Peek(), a.data.NoChart)
	}
	at = at.Add(doubleClick)
	press(t, tt, "Daily")
	if a.edit.period.Peek() != daily {
		t.Error("a period chosen later is not taken")
	}
	press(t, tt, "Chart")
	if !a.data.NoChart {
		t.Error("the chart is not put away later")
	}
}

func TestAnEmptyListSaysHowToAdd(t *testing.T) {
	a, tt, _ := window(t, wideW)
	const hint = "No services yet. Add one from the search at the top right."
	a.edit.filter.Set("g1")
	tt.Advance(time.Second)
	if !tt.HasText(hint) {
		t.Error(tt.Texts())
	}
	a.edit.filter.Set("crypto")
	tt.Advance(time.Second)
	if !tt.HasText(hint) {
		t.Error("a veiled empty category:", tt.Texts())
	}
	a.toggleLook()
	tt.Advance(time.Second)
	w := a.look().Words()
	top, ok := tt.Find(w.TapToAdd)
	if !ok || top.Y > 300 || tt.HasText(w.NoneYet) {
		t.Fatalf("empty: %v %v %v", ok, top, tt.Texts())
	}
	press(t, tt, "比特币 BTC")
	tt.Advance(time.Second)
	row, _ := tt.Find("BTC")
	if under, ok := tt.Find(w.TapToAdd); !ok || under.Y < row.Y {
		t.Errorf("with one added: %v, row %v", under, row)
	}
}

func TestAStepKeyNotHadIsNotSpokenOf(t *testing.T) {
	defer func(was func(string, func()) error) { registerKey = was }(registerKey)
	registerKey = func(key string, _ func()) error {
		if key == prevKey {
			return errors.New("taken")
		}
		return nil
	}
	a := newTestApp(t)
	a.registerShortcuts()
	if a.taken.Peek() != nil {
		t.Error("told of a key nobody asked for")
	}
	var keys []string
	for _, item := range a.menu().Items() {
		if strings.Contains(item.Accelerator, "Alt") {
			keys = append(keys, item.Accelerator)
		}
	}
	if slices.Contains(keys, prevKey) || !slices.Contains(keys, nextKey) {
		t.Error("the menu shows", keys)
	}
	a.data.PrevKey = prevKey
	a.registerShortcuts()
	if a.taken.Peek() == nil {
		t.Error("a key chosen by hand is taken in silence")
	}
}

func TestANoticeForACodeTakenOffOpensTheWindowAlone(t *testing.T) {
	a := newTestApp(t)
	// reveal opens a real window, which is the main thread's.
	mygo.RunOnMain(func() {
		a.closeDetail()
		a.edit.filter.Set("funds")
		a.reveal("sh999999")
		if a.window == nil {
			t.Error("no window")
		} else {
			defer a.window.Close()
		}
		if a.edit.opened.Peek() != "" || a.edit.filter.Peek() != "funds" {
			t.Error(a.edit.opened.Peek(), a.edit.filter.Peek())
		}
	})
}
