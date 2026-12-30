package app

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

const nowManual = "Now in manual order"

// sortedWindow is opened, in the order way says.
func sortedWindow(t *testing.T, way string) (a *app, tt *ui.Tester, pass func(time.Duration)) {
	a, tt, pass, _ = opened(t, wideW)
	a.data.Sort = way
	a.saved.Set(a.data.Clone())
	a.resortAll()
	tt.Frame()
	return a, tt, pass
}

// by is a point of the row of code that drops a drag before it, or after. The
// text found is not at the middle of its row, but within a quarter of it.
func by(t *testing.T, tt *ui.Tester, code string, after bool) ui.Point {
	t.Helper()
	pitch := float32(math.MaxFloat32)
	var ys []float32
	for _, text := range tt.Texts() {
		if r, ok := tt.Find(text); ok && strings.Contains(text, "/n-") {
			ys = append(ys, r.Y)
		}
	}
	slices.Sort(ys)
	for i := 1; i < len(ys); i++ {
		if d := ys[i] - ys[i-1]; d > 1 {
			pitch = min(pitch, d)
		}
	}
	p := rowAt(t, tt, code)
	if after {
		p.Y += pitch * .4
	} else {
		p.Y -= pitch * .4
	}
	return p
}

func drag(t *testing.T, tt *ui.Tester, code, target string, after bool) {
	t.Helper()
	tt.Drag(rowAt(t, tt, code), by(t, tt, target, after))
	tt.Advance(time.Second)
}

// unwritten runs do and fails if it wrote the data file.
func unwritten(t *testing.T, a *app, step string, do func()) {
	t.Helper()
	file := filepath.Join(a.data.Dir(), "data.json")
	if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	do()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal(step+": written", err)
	}
}

func TestDraggingASortedListTakesItsOrder(t *testing.T) {
	for way, c := range map[string]struct {
		code, target string
		screen       []string
	}{
		"":    {"hk00700", "usr_aapl", []string{"nf_IF0", "sh600519", "sz000001", "hk00700", "usr_aapl", "sh000001", "hf_CL", "110022"}},
		"low": {"sh000001", "sh600519", []string{"usr_aapl", "sz000001", "sh000001", "sh600519", "nf_IF0", "hk00700", "hf_CL", "110022"}},
	} {
		a, tt, pass := sortedWindow(t, way)
		drag(t, tt, c.code, c.target, false)
		wantOrder(t, way+": on screen", screen(t, a, tt), c.screen)
		kept := store.Open(a.data.Dir())
		if kept.Sort != "hand" {
			t.Fatalf("%q: kept %q", way, kept.Sort)
		}
		wantOrder(t, way+": kept", kept.Codes(), c.screen)
		pass(time.Minute)
		changes(a, turned)
		a.settled()
		wantOrder(t, way+": later", screen(t, a, tt), c.screen)
		if _, ok := tt.Find(nowManual); !ok {
			t.Fatal("no way back said", tt.Texts())
		}
	}
}

// Those on top are moved among themselves, and the rest among themselves.
func TestDraggingKeepsThoseOnTop(t *testing.T) {
	a, tt, _ := sortedWindow(t, "")
	a.data.Top = []string{"sh000001", "usr_aapl"} // a write would drop the figures
	a.saved.Set(a.data.Clone())
	a.resortAll()
	tt.Advance(time.Second)
	before := []string{"usr_aapl", "sh000001", "hk00700", "nf_IF0", "sh600519", "sz000001", "110022", "hf_CL"}
	wantOrder(t, "at first", screen(t, a, tt), before)

	// Past the edge of its part is no move of it: nothing is written.
	unwritten(t, a, "the last on top, down", func() { drag(t, tt, "sh000001", "sz000001", true) })
	unwritten(t, a, "the first of the rest, up", func() { drag(t, tt, "hk00700", "usr_aapl", false) })
	wantOrder(t, "still sorted", screen(t, a, tt), before)
	if a.data.Sort != "" || a.dragged.Peek() != nil {
		t.Fatal("left the sorted list", a.data.Sort)
	}

	drag(t, tt, "usr_aapl", "sh600519", true) // stops at the edge
	want := []string{"sh000001", "usr_aapl", "hk00700", "nf_IF0", "sh600519", "sz000001", "hf_CL", "110022"}
	wantOrder(t, "clamped", screen(t, a, tt), want)
	// Each part has the places it had.
	wantOrder(t, "kept", a.data.Stocks, []string{"hk00700", "sh000001", "nf_IF0", "usr_aapl", "sh600519", "sz000001", "hf_CL"})
	a.toggleTop("sh000001")
	a.toggleTop("usr_aapl")
	tt.Advance(time.Second)
	wantOrder(t, "unpinned", screen(t, a, tt), append(slices.Clone(a.data.Stocks), "110022"))
}

func TestDraggingAMarketOfTheSortedList(t *testing.T) {
	a, tt, _ := sortedWindow(t, "")
	a.pickFilter("a", true)
	tt.Advance(time.Second)
	wantOrder(t, "the market", screen(t, a, tt), []string{"sh600519", "sz000001", "sh000001"})
	drag(t, tt, "sh000001", "sh600519", false)
	wantOrder(t, "dragged", screen(t, a, tt), []string{"sh000001", "sh600519", "sz000001"})
	wantOrder(t, "the others stay", a.data.Stocks, []string{"sh000001", "sh600519", "hk00700", "usr_aapl", "sz000001", "nf_IF0", "hf_CL"})
}

// funded has two groups that share a fund.
func funded(t *testing.T, filter string) (*app, *ui.Tester) {
	a, tt, _ := sortedWindow(t, "")
	a.data.FundGroups = []store.Group{{Name: "one", Codes: []string{"110022", "000001"}}, {Name: "two", Codes: []string{"000002", "110022"}}}
	for _, c := range []string{"000001", "000002"} {
		a.data.Aliases[c] = "n-" + c
	}
	a.saved.Set(a.data.Clone())
	prices := a.prices.Peek()
	for code, change := range map[string]float64{"110022": 0, "000001": 5, "000002": -1} {
		prices[code] = quote.Quote{Code: code, Price: 10, PrevClose: 10, Percent: change, Decimals: 2}
	}
	a.prices.Set(prices)
	a.pickFilter(filter, true)
	tt.Advance(time.Second)
	return a, tt
}

func TestDraggingFundsOfASortedList(t *testing.T) {
	a, tt := funded(t, "g0")
	wantOrder(t, "the group", screen(t, a, tt), []string{"000001", "110022"})
	drag(t, tt, "110022", "000001", false)
	wantOrder(t, "the group dragged", a.data.FundGroups[0].Codes, []string{"110022", "000001"})
	wantOrder(t, "the other group", a.data.FundGroups[1].Codes, []string{"000002", "110022"})
	wantOrder(t, "the stocks", a.data.Stocks, manual[:7])
	if a.data.Sort != "hand" {
		t.Fatal(a.data.Sort)
	}

	// In "all" a fund does not move, and a stock takes every order along.
	a, tt = funded(t, "all")
	unwritten(t, a, "a fund in all", func() { drag(t, tt, "000002", "000001", false) })
	if a.data.Sort != "" {
		t.Fatal(a.data.Sort)
	}
	drag(t, tt, "nf_IF0", "hk00700", false)
	wantOrder(t, "stocks", a.data.Stocks, []string{"nf_IF0", "hk00700", "sh600519", "sz000001", "usr_aapl", "sh000001", "hf_CL"})
	wantOrder(t, "first group", a.data.FundGroups[0].Codes, []string{"000001", "110022"})
	wantOrder(t, "second group", a.data.FundGroups[1].Codes, []string{"110022", "000002"})
}

func TestDraggingARowWithNoPrice(t *testing.T) {
	a, tt, _ := sortedWindow(t, "")
	drag(t, tt, "hf_CL", "hk00700", false)
	if got := screen(t, a, tt); got[0] != "hf_CL" || got[1] != "hk00700" {
		t.Fatal(got)
	}
}

// lift starts dragging the row of code and holds it.
func lift(t *testing.T, tt *ui.Tester, code string) {
	t.Helper()
	p := rowAt(t, tt, code)
	tt.PressButton(p, 0, 1)
	p.Y += 20
	tt.MoveTo(p)
}

func TestTheOrderHoldsStillWhileARowIsDragged(t *testing.T) {
	a, tt, pass := sortedWindow(t, "")
	lift(t, tt, "hk00700")
	tt.MoveTo(away)
	pass(time.Minute)
	changes(a, turned)
	a.settled()
	pass(time.Minute)
	a.settled()
	wantOrder(t, "held", screen(t, a, tt), highOrder)
	to := by(t, tt, "usr_aapl", false)
	tt.MoveTo(to)
	tt.ReleaseButton(to, 0)
	tt.Advance(time.Second)
	wantOrder(t, "dropped on what was seen", screen(t, a, tt), []string{"nf_IF0", "sh600519", "sz000001", "hk00700", "usr_aapl", "sh000001", "hf_CL", "110022"})
}

func TestADragGivenUpLetsTheListSortAgain(t *testing.T) {
	a, tt, pass := sortedWindow(t, "")
	lift(t, tt, "hk00700")
	changes(a, turned)
	a.settled()
	unwritten(t, a, "given up", func() {
		tt.Key(0, ui.KeyEscape)
		tt.ReleaseButton(away, 0)
		tt.MoveTo(away)
	})
	if a.sort.held {
		t.Fatal("still held")
	}
	pass(time.Minute)
	a.settled()
	if got := screen(t, a, tt); got[0] != "sh600519" {
		t.Fatal("not sorted again", got)
	}
}

// A list that has taken the place of the one dragged from does not take the
// drop.
func TestADragOutlastedByItsListIsGivenUp(t *testing.T) {
	a, tt, _ := sortedWindow(t, "")
	lift(t, tt, "sh600519")
	a.pickFilter("a", true)
	tt.Advance(time.Second)
	unwritten(t, a, "dropped on another list", func() {
		to := by(t, tt, "sh000001", true)
		tt.MoveTo(to)
		tt.ReleaseButton(to, 0)
		tt.Advance(time.Second)
	})
	if a.data.Sort != "" || a.sort.held {
		t.Fatal(a.data.Sort, a.sort.held)
	}
}

// Nor does one made anew under the same filter.
func TestADragOutlastedByARedrawIsGivenUp(t *testing.T) {
	a, tt, _ := sortedWindow(t, "")
	lift(t, tt, "sh600519")
	a.toggleTop("110022")
	tt.Advance(time.Second)
	to := by(t, tt, "sh000001", true)
	tt.MoveTo(to)
	tt.ReleaseButton(to, 0)
	tt.Advance(time.Second)
	if a.data.Sort != "" || a.sort.held || a.dragged.Peek() != nil {
		t.Fatal(a.data.Sort, a.sort.held, a.data.Stocks)
	}
}

// many is a sorted window with a list far longer than it shows.
func many(t *testing.T, way string) (a *app, tt *ui.Tester, code func(int) string) {
	a, tt, _ = sortedWindow(t, way)
	code = func(i int) string { return fmt.Sprintf("sh600%03d", i) }
	a.data.Stocks, a.data.FundGroups = nil, nil
	prices := map[string]quote.Quote{}
	for i := range 60 {
		a.data.Stocks = append(a.data.Stocks, code(i))
		a.data.Aliases[code(i)] = "n-" + code(i)
		prices[code(i)] = quote.Quote{Code: code(i), Price: 10, PrevClose: 10, Percent: float64(-i), Decimals: 2}
	}
	a.prices.Set(prices)
	a.saved.Set(a.data.Clone())
	a.resortAll()
	tt.Advance(time.Second)
	return a, tt, code
}

// inView is the first and last of many whose rows are wholly in the window.
func inView(t *testing.T, a *app, tt *ui.Tester) (first, last int) {
	t.Helper()
	first, last = -1, -1
	tt.Frame()
	for i, c := range a.data.Stocks {
		r, ok := tt.Find(label(tt, c))
		if label(tt, c) == "" || !ok || r.Y < 120 || r.Y > 750 {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		t.Fatal("no rows", tt.Texts())
	}
	return first, last
}

func TestADragKeepsTheListWhereItIsScrolled(t *testing.T) {
	for _, way := range []string{"", "hand"} {
		a, tt, code := many(t, way)
		tt.Scroll(rowAt(t, tt, code(3)), 0, 1200)
		tt.Advance(time.Second)
		first, _ := inView(t, a, tt)
		if first < 10 {
			t.Fatal("not scrolled", first)
		}
		opened := code(first + 5)
		a.openCode(opened)
		tt.Advance(time.Second)
		first, _ = inView(t, a, tt)
		// The first row in view goes down the list.
		moved, target := a.data.Stocks[first], a.data.Stocks[first+3]
		drag(t, tt, moved, target, true)
		if a.data.Sort != "hand" || a.data.Stocks[first+3] != moved {
			t.Fatal(way, "not moved", a.data.Sort, a.data.Stocks[first:first+5])
		}
		if now, _ := inView(t, a, tt); now < first-3 || now > first+3 {
			t.Fatalf("%q: from row %d to %d", way, first, now)
		}
		if a.edit.opened.Peek() != opened || a.edit.selected.Peek() != opened {
			t.Fatal("the detail moved", a.edit.opened.Peek(), a.edit.selected.Peek())
		}
		// The next click is taken.
		next := a.data.Stocks[first+1]
		tt.ClickAt(rowAt(t, tt, next))
		tt.Advance(time.Second)
		if a.edit.opened.Peek() != next {
			t.Fatal("a click lost", a.edit.opened.Peek(), next)
		}
		// Another order, or another filter, starts at the top.
		a.setSort("low")
		tt.Advance(time.Second)
		head := label(tt, a.sort.order.Peek()[0])
		column, found := tt.Find(low)
		if r, ok := tt.Find(head); head == "" || !ok || !found || r.Y < column.Y+column.H || r.Y > 750 {
			t.Fatal("not at the top", head, r, column)
		}
	}
}

func TestUndoingADrag(t *testing.T) {
	a, tt, _ := sortedWindow(t, "low")
	a.data.FundGroups = []store.Group{{Name: "one", Codes: []string{"110022", "000001"}}}
	a.saved.Set(a.data.Clone())
	a.resortAll()
	stocks, funds := slices.Clone(a.data.Stocks), slices.Clone(a.data.FundGroups[0].Codes)
	tt.Advance(time.Second)
	drag(t, tt, "sh000001", "sh600519", false)
	drag(t, tt, "nf_IF0", "usr_aapl", false) // by hand by now
	// What names and pins are changed since stays changed.
	a.toggleTop("hk00700")
	a.save(func(d *store.Data) error { return d.RenameGroup(0, "renamed") })
	tt.Advance(time.Second)
	press(t, tt, "Undo")
	tt.Advance(time.Second)
	kept := store.Open(a.data.Dir())
	if kept.Sort != "low" || kept.FundGroups[0].Name != "renamed" || !slices.Contains(kept.Top, "hk00700") {
		t.Fatal(kept.Sort, kept.FundGroups, kept.Top)
	}
	wantOrder(t, "stocks", kept.Stocks, stocks)
	wantOrder(t, "funds", kept.FundGroups[0].Codes, funds)
	// Taken anew, not as it was before the drag: a write here drops the
	// figures, which leaves the order by hand.
	wantOrder(t, "taken anew", screen(t, a, tt), []string{"hk00700", "sh600519", "sh000001", "usr_aapl", "sz000001", "nf_IF0", "hf_CL", "110022"})
	if _, ok := tt.Find(nowManual); ok {
		t.Fatal("still offered", tt.Texts())
	}
}

func TestWhatTakesTheUndoOfADragAway(t *testing.T) {
	for name, c := range map[string]struct {
		do     func(t *testing.T, a *app, tt *ui.Tester)
		stands bool
	}{
		"got it":           {func(t *testing.T, a *app, tt *ui.Tester) { press(t, tt, "OK") }, false},
		"the head":         {func(t *testing.T, a *app, tt *ui.Tester) { press(t, tt, byHand) }, false},
		"the menu's order": {func(t *testing.T, a *app, _ *ui.Tester) { a.setSort("hand") }, false},
		"a restore": {func(t *testing.T, a *app, _ *ui.Tester) {
			if err := a.replace("restore", func(*store.Data) {}); err != nil {
				t.Fatal(err)
			}
		}, false},
		"the .bak": {func(t *testing.T, a *app, _ *ui.Tester) {
			a.persist() // the first write keeps no .bak
			a.restore()
		}, false},
		"a code removed": {func(t *testing.T, a *app, _ *ui.Tester) {
			a.change(func(d *store.Data) error { return removeFrom(d, "all", "hf_CL") })
		}, false},
		"a fund in another group": {func(t *testing.T, a *app, _ *ui.Tester) {
			a.change(func(d *store.Data) error { d.FundGroups[1].Codes = []string{"110022"}; return nil })
		}, false},
		"a group added": {func(t *testing.T, a *app, _ *ui.Tester) {
			a.change(func(d *store.Data) error { d.FundGroups = append(d.FundGroups, store.Group{Name: "new"}); return nil })
		}, false},
		"a name": {func(t *testing.T, a *app, _ *ui.Tester) {
			a.save(func(d *store.Data) error { return d.SetAlias("hk00700", "other") })
		}, true},
		"a holding": {func(t *testing.T, a *app, _ *ui.Tester) {
			a.change(func(d *store.Data) error { d.SetHolding("hk00700", store.Holding{Quantity: 1, Cost: 1}); return nil })
		}, true},
		"a pin":              {func(t *testing.T, a *app, _ *ui.Tester) { a.toggleTop("hk00700") }, true},
		"a move by the menu": {func(t *testing.T, a *app, _ *ui.Tester) { a.move("all", []int{0}, 2) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt, _ := sortedWindow(t, "")
			drag(t, tt, "hk00700", "usr_aapl", false)
			if a.dragged.Peek() == nil {
				t.Fatal("nothing to undo")
			}
			c.do(t, a, tt)
			tt.Advance(time.Second)
			if _, ok := tt.Find(nowManual); ok != c.stands {
				t.Fatal("offered", ok, tt.Texts())
			}
		})
	}
}

// There is one undo at a time: a drag takes that of a restore away.
func TestADragTakesTheUndoOfARestoreAway(t *testing.T) {
	a, tt, _ := sortedWindow(t, "")
	a.pickFilter("a", true)
	a.undo.Set(&undone{a.data.Data.Lists(), editable(a.data.Data), a.now()})
	tt.Advance(time.Second)
	// Dragged back to how it is by hand, only the way of sorting changes.
	drag(t, tt, "sh000001", "sz000001", false)
	wantOrder(t, "as by hand", a.data.Codes(), manual)
	if a.undo.Peek() != nil || a.dragged.Peek() == nil {
		t.Fatal(a.undo.Peek(), a.dragged.Peek())
	}
}

// By hand a drag offers no way back.
func TestADragByHandHasNoUndo(t *testing.T) {
	a, tt, _ := sortedWindow(t, "hand")
	drag(t, tt, "hk00700", "sh600519", false)
	if a.data.Stocks[0] != "hk00700" || a.dragged.Peek() != nil {
		t.Fatal(a.data.Stocks, a.dragged.Peek())
	}
}
