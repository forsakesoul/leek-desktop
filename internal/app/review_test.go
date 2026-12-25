package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/store"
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

// stocked has ten funds in a group, each held and with a rule, so that the
// detail of any of them has every button.
func stocked(t *testing.T, width float32, plain bool) (*app, *ui.Tester, *time.Time) {
	a, tt, _ := window(t, width)
	at := time.Now()
	a.now = func() time.Time { return at }
	a.data.Plain = plain
	a.data.Hint = false
	var codes []string
	for i := range 10 {
		code := "11001" + strconv.Itoa(i)
		codes = append(codes, code)
		a.data.SetHolding(code, store.Holding{Quantity: 100, Cost: 1})
		a.data.Alerts.Rules = map[string][]store.Rule{}
	}
	a.data.FundGroups = []store.Group{{Name: "g", Codes: codes}}
	for _, code := range append(codes, "sh600519", "hk00700") {
		if err := a.data.AddRule(code, store.Rule{Target: 9}); err != nil {
			t.Fatal(err)
		}
		a.data.SetHolding(code, store.Holding{Quantity: 100, Cost: 1})
	}
	a.saved.Set(a.data.Clone())
	tt.Advance(time.Second)
	return a, tt, &at
}

func untouched(t *testing.T, a *app, was string, at string) bool {
	t.Helper()
	now, err := json.Marshal(a.data.Data)
	if err != nil {
		t.Fatal(err)
	}
	e := &a.edit
	asked := e.asking.Peek() || e.naming.Peek() || e.holding.Peek() || e.ruling.Peek()
	if string(now) != was || asked {
		t.Errorf("%s: changed %v, asked %v", at, string(now) != was, asked)
		return false
	}
	return true
}

func TestDoubleClickingAnyRowTouchesNothing(t *testing.T) {
	for _, width := range []float32{700, wideW} {
		for _, plain := range []bool{false, true} {
			for _, filter := range []string{"g0", "all"} {
				a, tt, at := stocked(t, width, plain)
				a.edit.filter.Set(filter)
				tt.Advance(time.Second)
				names := shown(a.data.Data, filter)
				was, _ := json.Marshal(a.data.Data)
				var rows []ui.Rect
				for _, code := range names {
					name := a.look().Row(quoteOf(a.prices.Peek(), code), a.data.Aliases[code]).Name
					if r, ok := tt.Find(name); ok {
						rows = append(rows, r)
					}
				}
				if len(rows) < 7 {
					t.Fatal(len(rows), tt.Texts())
				}
				for _, r := range rows {
					for x := r.X + 4; x < width; x += 24 {
						a.closeDetail()
						*at = at.Add(time.Second)
						tt.Advance(time.Second)
						p := ui.Point{X: x, Y: r.Y + r.H/2}
						tt.ClickCount(p, 1)
						*at = at.Add(150 * time.Millisecond)
						tt.ClickCount(p, 2)
						if !untouched(t, a, string(was), fmt.Sprintf("%v plain %v %s at %v", width, plain, filter, p)) {
							return
						}
					}
				}
			}
		}
	}
}

func TestTheButtonsOfADetailJustOpenedWait(t *testing.T) {
	a, tt, at := stocked(t, 700, true)
	a.edit.filter.Set("g0")
	w := a.look().Words()
	const code = "110011"
	open := func() {
		a.closeDetail()
		*at = at.Add(time.Second)
		a.tap(code)
		tt.Advance(time.Second)
	}
	open()
	was, _ := json.Marshal(a.data.Data)
	// The first "Remove" is that of the rule, the last that of the code.
	for _, label := range []string{w.Pin, w.Rename, w.Remove, w.EditHolding, a.look().AddRule()} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		untouched(t, a, string(was), label)
	}
	last := func() ui.Point {
		var p ui.Point
		for _, n := range tt.AccessAll() {
			if n.Name == w.Remove && n.Role == ui.RoleButton {
				p = ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2}
			}
		}
		return p
	}
	tt.ClickAt(last())
	untouched(t, a, string(was), "remove the code")

	*at = at.Add(doubleClick)
	for label, asked := range map[string]*ui.Signal[bool]{w.Rename: a.edit.naming, w.EditHolding: a.edit.holding, a.look().AddRule(): a.edit.ruling} {
		press(t, tt, label)
		if !asked.Peek() {
			t.Error(label, "asks nothing later")
		}
		asked.Set(false)
		tt.Advance(time.Second)
	}
	press(t, tt, w.Remove)
	if len(a.data.Alerts.Rules[code]) != 0 {
		t.Error("the rule is not removed later")
	}
	press(t, tt, w.Pin)
	if a.data.MenuBar != code {
		t.Error("not pinned later")
	}
	tt.Advance(time.Second)
	tt.ClickAt(last())
	tt.Advance(time.Second)
	if !a.edit.asking.Peek() && slices.Contains(a.data.FundGroups[0].Codes, code) {
		t.Error("the code is not removed later")
	}
}
