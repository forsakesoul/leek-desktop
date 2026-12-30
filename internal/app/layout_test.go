package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/store"
)

const (
	wideW   = 980
	narrowW = 700
)

// window is the main window with nothing open, and what it shows: "L" the
// list, "D" the detail, with the code it is of.
func window(t *testing.T, width float32) (a *app, tt *ui.Tester, is func(step, panes, code string)) {
	a = newTestApp(t)
	at := time.Now()
	a.now = func() time.Time { at = at.Add(time.Second); return at } // no click follows another at once
	a.closeDetail()
	tt = ui.NewTester(a.mainView, width, 700)
	tt.Advance(time.Second)
	return a, tt, func(step, panes, code string) {
		t.Helper()
		tt.Advance(time.Second)
		got := ""
		if _, ok := tt.Find("Add service…"); ok {
			got = "L"
		}
		if tt.HasText("Add alert rule") {
			got += "D"
		}
		opened := a.edit.opened.Peek()
		if got != panes || opened != code || a.edit.selected.Peek() != code {
			t.Errorf("%s: %q of %q, marked %q; want %q of %q", step, got, opened, a.edit.selected.Peek(), panes, code)
		}
	}
}

func press(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	tt.Advance(time.Second)
	if err := tt.Click(name); err != nil {
		t.Fatal(err, tt.Texts())
	}
}

// The table of what each way of doing does, a column at a time.
func TestAWideWindowWithNothingOpen(t *testing.T) {
	_, tt, is := window(t, wideW)
	is("at first", "L", "")
	if _, ok := tt.Find("Hide list"); ok {
		t.Error("a button to hide the list with nothing beside it")
	}
	tt.Key(0, ui.KeyEscape)
	is("Esc", "L", "")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.HoldModifiers(0)
	is("search", "L", "")
	if !tt.Focused("Add service…") {
		t.Error("the search has no keyboard")
	}
	press(t, tt, "edge")
	is("another view", "L", "")
	tt.Resize(narrowW, 700)
	is("narrowed", "L", "")
	tt.Resize(wideW, 700)
	is("widened", "L", "")
	press(t, tt, "edge/txkg")
	is("a row", "LD", "hk00700")
}

func TestAWideWindowWithTheDetailOpen(t *testing.T) {
	a, tt, is := window(t, wideW)
	press(t, tt, "core/gzmt")
	is("a row", "LD", "sh600519")
	press(t, tt, "edge/txkg")
	is("another row", "LD", "hk00700")
	clickAt := func(name string) {
		t.Helper()
		r, _ := tt.Find(name) // the list is first: the detail has the name too
		tt.ClickAt(ui.Point{X: r.X + 4, Y: r.Y + r.H/2})
	}
	clickAt("edge/txkg")
	is("the same row", "L", "")
	press(t, tt, "core/gzmt")
	press(t, tt, "Close")
	is("×", "L", "")
	press(t, tt, "core/gzmt")
	tt.Key(0, ui.KeyEscape)
	is("Esc", "L", "")
	press(t, tt, "core/gzmt")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.HoldModifiers(0)
	is("search", "LD", "sh600519")
	if !tt.Focused("Add service…") {
		t.Error("the search has no keyboard")
	}
	// Esc takes one layer at a time: what is typed first.
	tt.Type("x")
	tt.Key(0, ui.KeyEscape)
	is("Esc over a search", "LD", "sh600519")
	// And a dialog before anything.
	press(t, tt, "Rename")
	tt.Key(0, ui.KeyEscape)
	is("Esc over a dialog", "LD", "sh600519")
	if a.edit.naming.Peek() {
		t.Error("the dialog stays")
	}
	press(t, tt, "core")
	is("a view that has it", "LD", "sh600519")
	press(t, tt, "edge")
	is("a view without it", "L", "")
	press(t, tt, "All services")
	press(t, tt, "core/gzmt")
	tt.Resize(narrowW, 700)
	is("narrowed", "D", "sh600519")
}

func TestAWideWindowWithTheListPutAway(t *testing.T) {
	a, tt, is := window(t, wideW)
	m := 0
	away := func() {
		t.Helper()
		if a.edit.opened.Peek() == "" {
			press(t, tt, "core/gzmt")
		}
		press(t, tt, "Hide list")
		m++
		is("put away "+string(rune('0'+m)), "D", "sh600519")
	}
	away()
	if !tt.HasText("1 / 8") {
		t.Errorf("no place in the view: %q", tt.Texts())
	}
	press(t, tt, "Previous service")
	is("before the first", "D", "110022")
	press(t, tt, "Next service")
	is("after the last", "D", "sh600519")
	press(t, tt, "Show list")
	is("brought back", "LD", "sh600519")
	away()
	press(t, tt, "Close")
	is("×", "L", "")
	away()
	tt.MoveTo(ui.Point{X: 40, Y: 600}) // off the button, whose tip would go first
	tt.Key(0, ui.KeyEscape)
	is("Esc", "L", "")
	away()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.HoldModifiers(0)
	is("search", "LD", "sh600519")
	if !tt.Focused("Add service…") {
		t.Error("the search has no keyboard")
	}
	away()
	press(t, tt, "core")
	is("a view that has it", "D", "sh600519")
	press(t, tt, "edge")
	is("a view without it", "D", "hk00700")
	press(t, tt, "mesh")
	is("an empty view", "L", "")
	press(t, tt, "All services")
	away()
	tt.Resize(narrowW, 700)
	is("narrowed", "D", "sh600519")
	if _, ok := tt.Find("Back"); !ok {
		t.Error("no way back")
	}
	tt.Resize(wideW, 700)
	is("widened again", "D", "sh600519")
}

func TestANarrowWindow(t *testing.T) {
	_, tt, is := window(t, narrowW)
	is("at first", "L", "")
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyF)
	tt.HoldModifiers(0)
	is("Esc and search on the list", "L", "")
	if !tt.Focused("Add service…") {
		t.Error("the search has no keyboard")
	}
	press(t, tt, "edge")
	is("another view", "L", "")
	tt.Resize(wideW, 700)
	is("widened on the list", "L", "")
	tt.Resize(narrowW, 700)
	press(t, tt, "All services")
	n := 0
	open := func() {
		t.Helper()
		n++
		press(t, tt, "core/gzmt")
		is("a row "+string(rune('0'+n)), "D", "sh600519")
	}
	open()
	if _, ok := tt.Find("Hide list"); ok {
		t.Error("a button to hide the list in a narrow window")
	}
	press(t, tt, "Back")
	is("back", "L", "")
	open()
	tt.Key(0, ui.KeyEscape)
	is("Esc", "L", "")
	open()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.HoldModifiers(0)
	is("search", "L", "")
	if !tt.Focused("Add service…") {
		t.Error("the search has no keyboard")
	}
	open()
	press(t, tt, "All services")
	is("the view it is in", "L", "")
	open()
	tt.Resize(wideW, 700)
	is("widened on the detail", "LD", "sh600519")
}

// A row opens as it is let go of, so that dragging it, or asking its menu,
// opens nothing.
func TestWhatDoesNotOpenARow(t *testing.T) {
	a, tt, is := window(t, wideW)
	a.data.Sort = "hand" // only the order by hand drags
	a.saved.Set(a.data.Clone())
	tt.Frame()
	from, _ := tt.Find("edge/txkg")
	to, _ := tt.Find("core/gzmt")
	at := ui.Point{X: from.X + 4, Y: from.Y + from.H/2}
	tt.Drag(at, ui.Point{X: at.X, Y: to.Y})
	is("dragged", "L", "")
	if a.data.Stocks[0] != "hk00700" {
		t.Errorf("not reordered: %q", a.data.Stocks)
	}
	if err := tt.RightClick("edge/txkg"); err != nil {
		t.Fatal(err)
	}
	tt.CloseMenu()
	tt.Advance(time.Second)
	if a.edit.opened.Peek() != "" {
		t.Error("its menu opens it")
	}
	// The other half of a double click is not a second one.
	real := time.Now()
	a.now = func() time.Time { return real }
	r, _ := tt.Find("core/gzmt")
	p := ui.Point{X: r.X + 4, Y: r.Y + r.H/2}
	tt.ClickCount(p, 1)
	tt.ClickCount(p, 2)
	is("double clicked", "LD", "sh600519")
}

func TestARefreshKeepsTheClickOnARow(t *testing.T) {
	a, tt, is := window(t, wideW)
	clickAcross(t, a, tt, "edge/txkg")
	is("opened through a refresh", "LD", "hk00700")
}

// Removing what the detail shows closes it; with the list put away the next
// takes its place, until there is none.
func TestRemovingTheOneOpen(t *testing.T) {
	a, _, is := window(t, wideW)
	remove := func(code string) {
		a.change(func(d *store.Data) error { return removeFrom(d, "all", code) })
	}
	a.openCode("sh000001")
	remove("sh000001")
	is("beside the list", "L", "")
	a.openCode("hk00700")
	a.edit.noList.Set(true)
	remove("hk00700")
	is("the list away", "D", "usr_aapl")
	for _, code := range a.data.Codes() {
		remove(code)
	}
	is("the last", "L", "")
}

func TestClosingTheWindowClosesTheDetail(t *testing.T) {
	var a *app
	mygo.RunOnMain(func() {
		a = newTestApp(t)
		a.open()
		a.openCode("hk00700")
		a.edit.noList.Set(true)
		// Already open, it only comes forward; a switch of looks keeps it.
		a.open()
		a.toggleLook()
		if a.edit.opened.Peek() != "hk00700" {
			t.Error("closed by coming forward")
		}
		a.window.Close()
	})
	mygo.RunOnMain(func() {
		if a.window != nil || a.edit.opened.Peek() != "" || a.edit.noList.Peek() {
			t.Errorf("closed: %q, list away %v", a.edit.opened.Peek(), a.edit.noList.Peek())
		}
	})
}

func TestTheChartIsPutAway(t *testing.T) {
	a, f, wait := charting(t)
	tt := ui.NewTester(a.mainView, wideW, 700)
	press(t, tt, "Daily")
	wait()
	asked := len(f.asked)
	beside := func() bool { tt.Advance(time.Second); return !tt.HasText("Trend") }
	if !beside() {
		t.Fatal("no chart beside the list")
	}
	// Put away through a refresh: the detail narrows and no period is left.
	a.onMain = func(func()) {}
	clickAcross(t, a, tt, "Chart")
	if _, ok := tt.Find("Daily"); ok || beside() || a.kline.period != live {
		t.Errorf("put away: %q", tt.Texts())
	}
	if !store.Open(a.data.Dir()).NoChart {
		t.Error("not kept")
	}
	a.openCode("hk00700")
	tt.Advance(time.Second)
	a.fetchCandles()
	if len(f.asked) != asked {
		t.Errorf("asked with no chart: %q", f.asked[asked:])
	}
	press(t, tt, "Chart")
	if !beside() || a.edit.period.Peek() != daily || a.kline.code != "hk00700" || a.kline.period != daily {
		t.Errorf("brought back: %d, wants %q %d", a.edit.period.Peek(), a.kline.code, a.kline.period)
	}
	// Nothing to put away where there is no chart.
	a.openCode("110022")
	tt.Advance(time.Second)
	if _, ok := tt.Find("Chart"); ok {
		t.Errorf("a fund: %q", tt.Texts())
	}
}

// What a reader is told of a row follows the quotes.
func TestARowReadsItsNewPrice(t *testing.T) {
	a, tt, _ := window(t, wideW)
	tickPrices(a)
	tt.Advance(time.Second)
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleListItem && strings.Contains(n.Name, "core/gzmt") {
			if !strings.Contains(n.Name, "1,532.44") {
				t.Errorf("reads %q", n.Name)
			}
			return
		}
	}
	t.Errorf("no row: %+v", tt.AccessAll())
}

// The row with two recorders has the least room for its label.
func TestTheStepKeysLabelIsOneLine(t *testing.T) {
	for _, plain := range []bool{false, true} {
		a := newTestApp(t)
		a.data.Plain = plain
		a.saved.Set(a.data.Clone())
		a.openSettings()
		tt := ui.NewTester(a.mainView, narrowW, 1600)
		tt.Advance(time.Second)
		w := a.look().Words()
		one, ok := tt.Find(w.ShowKey)
		two, found := tt.Find(w.StepKeys)
		if !ok || !found || !near(two.H, one.H) {
			t.Errorf("plain %v: %q is %v high, %q %v", plain, w.StepKeys, two.H, w.ShowKey, one.H)
		}
	}
}

// A name is written while veiled for each code added, one at a time: a click in
// flight then is still taken.
func TestAClickOutlastsANameBeingWritten(t *testing.T) {
	a, tt, _ := window(t, wideW)
	panel := ui.NewTester(a.panelView, panelWidth, panelHeight)
	writes := 0
	click := func(in *ui.Tester, name string, taken func() bool) {
		t.Helper()
		in.Advance(time.Second)
		r, ok := in.Find(name)
		if !ok {
			t.Errorf("no %q in %q", name, in.Texts())
			return
		}
		at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		in.Press(at, 0)
		writes++
		a.save(func(d *store.Data) error { return d.SetAlias("sh000001", "n"+string(rune('a'+writes))) })
		in.Frame()
		in.Release(at)
		in.Advance(time.Second)
		if !taken() {
			t.Errorf("the click on %q is lost", name)
		}
	}
	click(tt, "edge/txkg", func() bool { return a.edit.opened.Peek() == "hk00700" })
	click(tt, "Rename", a.edit.naming.Peek)
	a.edit.naming.Set(false)
	click(tt, "core", func() bool { return a.edit.filter.Peek() == "a" })
	a.closeDetail()
	// A row of the panel opens the window, which the main thread alone may.
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		click(panel, "core/gzmt", func() bool { return a.edit.opened.Peek() == "sh600519" })
		if a.window != nil {
			a.window.Close()
		}
	})
	<-done
}

// The names written do show at once.
func TestAWrittenNameAndTheFilterShowAtOnce(t *testing.T) {
	a, tt, _ := window(t, wideW)
	views := []*ui.Tester{tt, ui.NewTester(a.panelView, panelWidth, panelHeight), ui.NewTester(a.floatView, floatWidth, 400)}
	press(t, tt, "core/gzmt")
	a.save(func(d *store.Data) error { return d.SetAlias("sh600519", "fresh") })
	for i, v := range views {
		v.Advance(time.Second)
		if !v.HasText("core/fresh") {
			t.Errorf("view %d: %q", i, v.Texts())
		}
	}
}

// Veiled the head of the list counts what the filter lists, under its name.
func TestTheVeiledHeadFollowsTheFilter(t *testing.T) {
	a, tt, _ := window(t, wideW)
	for filter, head := range map[string]string{"all": "All services 8", "a": "core 3", "hk": "edge 1", "g0": "batch-1 1"} {
		a.pickFilter(filter, true)
		tt.Advance(time.Second)
		if !tt.HasText(head) {
			t.Errorf("%s: no %q in %q", filter, head, tt.Texts())
		}
	}
}

func TestAWrittenNameLeavesTheKeyboardWhereItWas(t *testing.T) {
	a, tt, is := window(t, wideW)
	write := func(name string) {
		t.Helper()
		a.save(func(d *store.Data) error { return d.SetAlias("sh000001", name) })
		tt.Advance(time.Second)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.HoldModifiers(0)
	tt.Type("ab")
	write("one")
	if !tt.Focused("Add service…") || a.edit.query.Peek() != "ab" {
		t.Errorf("the search: %q", a.edit.query.Peek())
	}
	a.clearSearch()
	press(t, tt, "core/gzmt")
	write("two")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	is("down a row after a write", "LD", "sh000001")
}
