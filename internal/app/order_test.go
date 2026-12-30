package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

// opened is ranked with nothing said of the order, as if the windows had just
// been opened, and what is put off kept to run by hand.
func opened(t *testing.T, width float32) (a *app, tt *ui.Tester, pass func(time.Duration), later *[]func()) {
	a, tt, pass = ranked(t, width)
	later = new([]func())
	a.later = func(_ time.Duration, fn func()) { *later = append(*later, fn) }
	a.data.Sort = ""
	a.saved.Set(a.data.Clone())
	a.resortAll()
	tt.Frame()
	return a, tt, pass, later
}

// panels mounts the small and the floating panel.
func panels(a *app) (panel, float *ui.Tester) {
	panel = ui.NewTester(a.panelView, panelWidth, 700)
	float = ui.NewTester(a.floatView, floatWidth, 400)
	panel.Advance(time.Second)
	float.Advance(time.Second)
	return panel, float
}

func TestHighFirstUnlessSaidAndTheChoiceIsKept(t *testing.T) {
	a, tt, _, _ := opened(t, wideW)
	wantOrder(t, "nothing said", screen(t, a, tt), highOrder)
	a.data.Sort = "sideways"
	a.resortAll()
	wantOrder(t, "a way not known", screen(t, a, tt), highOrder)
	a.data.Sort = ""
	for _, c := range []struct{ head, kept string }{{high, "low"}, {low, "hand"}, {byHand, ""}} {
		press(t, tt, c.head)
		if got := store.Open(a.data.Dir()).Sort; got != c.kept {
			t.Fatalf("kept %q, want %q", got, c.kept)
		}
	}
}

func TestThePanelsShowTheOrder(t *testing.T) {
	a, _, _, _ := opened(t, wideW)
	panel, float := panels(a)
	for name, tt := range map[string]*ui.Tester{"small": panel, "floating": float} {
		wantOrder(t, name, screen(t, a, tt), highOrder)
	}
}

// away is where the pointer is once it has left a window.
var away = ui.Point{X: -10, Y: -10}

func TestThePanelsHoldStillUnderThePointer(t *testing.T) {
	for _, name := range []string{"small", "floating"} {
		a, main, pass, later := opened(t, 700)
		panel, float := panels(a)
		tt := map[string]*ui.Tester{"small": panel, "floating": float}[name]
		// With the detail alone, the main window keeps its order for ‹ ›.
		a.openCode("sh600519")
		main.Frame()
		held, at := slices.Clone(a.sort.order.Peek()), a.sort.at
		tt.MoveTo(rowAt(t, tt, "sh600519"))
		pass(time.Minute)
		changes(a, turned)
		a.settled()
		a.settled()
		wantOrder(t, name+" under the pointer", screen(t, a, tt), highOrder)
		if len(*later) != 0 {
			t.Fatal(name+": looks put off under the pointer", len(*later))
		}
		tt.MoveTo(away) // and no quote since
		if got := screen(t, a, tt); got[0] != "sh600519" {
			t.Fatal(name+" not sorted once the pointer left", got)
		}
		wantOrder(t, "the main window", a.sort.order.Peek(), held)
		if a.sort.at != at {
			t.Fatal("the main window was taken too")
		}
	}
}

func TestAFirstPriceSeenUnderThePointerIsPlacedAsItLeaves(t *testing.T) {
	a, tt, pass, later := opened(t, wideW)
	wantOrder(t, "with no price", screen(t, a, tt)[7:], []string{"hf_CL"})
	tt.MoveTo(rowAt(t, tt, "sh600519"))
	pass(time.Minute)
	changes(a, map[string]float64{"hf_CL": 9, "sh600519": 1})
	a.settled()
	tt.MoveTo(away)
	if got := screen(t, a, tt); got[0] != "hf_CL" || len(*later) != 0 {
		t.Fatal("not placed", got, len(*later))
	}
}

func TestHeldUpByTimeAloneItIsTriedOnceWhenThatHasPassed(t *testing.T) {
	a, tt, pass, _ := opened(t, wideW)
	var waits []time.Duration
	var later []func()
	a.later = func(d time.Duration, fn func()) { waits, later = append(waits, d), append(later, fn) }
	ui.NewTester(a.panelView, panelWidth, 700).Frame()
	pass(time.Minute)
	a.resortSide()
	side, at := slices.Clone(a.side.order.Peek()), a.side.at
	a.touch()
	pass(4 * time.Second)
	changes(a, turned)
	a.side.pending = false // the panels have nothing due
	a.sort.pending = true
	a.retry(&a.sort)
	a.retry(&a.sort)
	if !slices.Equal(waits, []time.Duration{6 * time.Second}) {
		t.Fatal("put off", waits)
	}
	pass(6 * time.Second)
	later[0]()
	if got := screen(t, a, tt); got[0] != "sh600519" {
		t.Fatal("not sorted when due", got)
	}
	wantOrder(t, "the panels", a.side.order.Peek(), side)
	if a.side.at != at {
		t.Fatal("the panels were taken too")
	}
}

func TestADialogPutAwayLetsTheOrderBeTaken(t *testing.T) {
	for name, open := range map[string]func(a *app) *ui.Signal[bool]{
		"asking": func(a *app) *ui.Signal[bool] {
			a.ask(func(look.Look) string { return "sure?" }, func() {})
			return a.edit.asking
		},
		"naming": func(a *app) *ui.Signal[bool] {
			a.askName("", func(w look.Words) string { return w.Alias }, func(string) {})
			return a.edit.naming
		},
		"holding":   func(a *app) *ui.Signal[bool] { a.editHolding("sh600519"); return a.edit.holding },
		"importing": func(a *app) *ui.Signal[bool] { a.edit.importing.Set(true); return a.edit.importing },
		"restoring": func(a *app) *ui.Signal[bool] { a.edit.restoring.Set(true); return a.edit.restoring },
		"ruling":    func(a *app) *ui.Signal[bool] { a.addRule("sh600519"); return a.edit.ruling },
		"settings":  func(a *app) *ui.Signal[bool] { a.openSettings(); return a.edit.settings },
	} {
		a, tt, pass, later := opened(t, wideW)
		shut := open(a)
		tt.Frame()
		pass(time.Minute)
		changes(a, turned)
		a.settled()
		wantOrder(t, "with "+name, a.sort.order.Peek(), highOrder)
		shut.Set(false)
		tt.Frame()
		if got := a.sort.order.Peek(); got[0] != "sh600519" || len(*later) != 0 {
			t.Fatal(name, got, len(*later))
		}
	}
}

func TestChoosingDoneLetsBothBeTaken(t *testing.T) {
	a, main, pass, _ := opened(t, wideW)
	panel := ui.NewTester(a.panelView, panelWidth, 700)
	a.edit.choosing.Set(true)
	panel.Advance(time.Second)
	main.Frame()
	pass(time.Minute)
	changes(a, turned)
	a.settled()
	wantOrder(t, "choosing", a.side.order.Peek(), highOrder)
	wantOrder(t, "choosing", a.sort.order.Peek(), highOrder)
	a.edit.choosing.Set(false) // by the keyboard, the pointer nowhere near
	panel.Frame()
	main.Frame()
	for name, got := range map[string][]string{"panel": a.side.order.Peek(), "main": a.sort.order.Peek()} {
		if got[0] != "sh600519" {
			t.Error(name, "not sorted once done choosing", got)
		}
	}
}

func TestAListBackOnShowIsTaken(t *testing.T) {
	a, tt, pass, later := opened(t, 700)
	a.openCode("sh000001")
	tt.Frame()
	pass(time.Minute)
	changes(a, turned)
	a.settled()
	wantOrder(t, "the detail alone", a.sort.order.Peek(), highOrder)
	tt.Resize(wideW, 800) // the list comes back with no click
	tt.Frame()
	if got := a.sort.order.Peek(); got[0] != "sh600519" || len(*later) != 0 {
		t.Fatal("not taken", got, len(*later))
	}
}

func TestOnlyWhatShowsIsTaken(t *testing.T) {
	a, _, pass, later := opened(t, wideW)
	seen := true
	a.listSeen = func() bool { return seen }
	a.touch()
	a.sort.pending = true
	a.retry(&a.sort)
	// Everything is hidden with a look on its way, then the floating panel is
	// called up alone.
	seen = false
	float := ui.NewTester(a.floatView, floatWidth, 400)
	float.Frame()
	pass(time.Minute)
	changes(a, turned)
	(*later)[0]()
	a.settled()
	wantOrder(t, "the main window, out of sight", a.sort.order.Peek(), highOrder)
	if got := screen(t, a, float); got[0] != "sh600519" {
		t.Fatal("the floating panel does not sort", got)
	}
	seen = true
	a.retry(&a.sort)
	if got := a.sort.order.Peek(); got[0] != "sh600519" || len(*later) != 1 {
		t.Fatal("not taken once back", got, len(*later))
	}
}

// Back from hidden, the window that was there is shown again, not made anew.
func TestAWindowShownAgainIsTaken(t *testing.T) {
	mygo.RunOnMain(func() {
		a, tt, pass, _ := opened(t, wideW)
		a.listSeen = func() bool { return a.window != nil && a.window.IsVisible() }
		a.open()
		defer func() { a.window.Close() }()
		a.toggleHidden()
		pass(time.Minute)
		changes(a, turned)
		a.settled()
		wantOrder(t, "hidden", a.sort.order.Peek(), highOrder)
		a.toggleHidden()
		tt.Frame()
		if got := a.sort.order.Peek(); got[0] != "sh600519" {
			t.Error("not taken once shown", got, a.window.IsVisible())
		}
	})
}

func TestNothingIsPutOffByHandOrOutOfSight(t *testing.T) {
	a := newTestApp(t)
	a.later = func(time.Duration, func()) { t.Fatal("put off") }
	a.sort.touched = a.now()
	a.settled() // no window is up
	a.listSeen = func() bool { return false }
	ui.NewTester(a.mainView, wideW, 800).Frame()
	a.settled() // hidden, with its list still mounted
	a.listSeen = func() bool { return true }
	a.data.Sort = "hand"
	ui.NewTester(a.panelView, panelWidth, panelHeight).Frame()
	a.side.touched = a.now()
	a.settled()
}

// Taken off and added again, a code is new, and level ones are as by hand.
func TestAddedAgainACodeIsPlacedAnew(t *testing.T) {
	a := newTestApp(t)
	a.data.Stocks, a.data.FundGroups = []string{"sh600519", "sh000001"}, nil
	a.write()
	a.resortAll()
	a.change(func(d *store.Data) error { d.RemoveStock("sh600519"); return nil })
	a.change(func(d *store.Data) error { return d.AddStock("sh600519") })
	for name, got := range map[string][]string{"main": a.sort.order.Peek(), "panels": a.side.order.Peek()} {
		wantOrder(t, name, got, []string{"sh000001", "sh600519"})
	}
}

// The row with the keyboard, or held down, is the one that opens though the
// rows have changed places.
func TestARowOfTheSmallPanelKeepsItsPlaceInHand(t *testing.T) {
	for name, way := range map[string]func(a *app, tt *ui.Tester, reorder func()){
		"enter": func(a *app, tt *ui.Tester, reorder func()) {
			for range 20 {
				tt.Key(0, ui.KeyTab)
				tt.Frame()
				if tt.Focused(label(tt, "nf_IF0")) {
					break
				}
			}
			reorder()
			if a.side.order.Peek()[0] != "sh600519" {
				t.Error("the rows did not change places")
			}
			tt.Key(0, ui.KeyEnter)
		},
		"press": func(a *app, tt *ui.Tester, reorder func()) {
			at := rowAt(t, tt, "nf_IF0")
			tt.Press(at, 0)
			reorder()
			tt.Release(at)
		},
	} {
		// The window a row opens is the main thread's.
		mygo.RunOnMain(func() {
			a, _, pass, _ := opened(t, wideW)
			defer func() {
				if a.window != nil {
					a.window.Close()
				}
			}()
			tt := ui.NewTester(a.panelView, panelWidth, 700)
			tt.Advance(time.Second)
			way(a, tt, func() {
				pass(time.Minute)
				changes(a, turned)
				a.settled()
				tt.Frame()
			})
			if got := a.edit.selected.Peek(); got != "nf_IF0" {
				t.Errorf("%s opened %q", name, got)
			}
		})
	}
}

func TestStepFollowsThePanels(t *testing.T) {
	a, _, pass, _ := opened(t, wideW)
	a.side.order.Set(nil) // no panel has been up
	a.data.MenuBar = "hk00700"
	prices := func() {
		changes(a, map[string]float64{"sh600519": 1, "sh000001": -2, "hk00700": 3, "usr_aapl": -1, "sz000001": 0, "nf_IF0": 2, "110022": 0})
	}
	var got []string
	for range len(highOrder) {
		prices()
		a.step(1)
		got = append(got, a.data.MenuBar)
	}
	wantOrder(t, "press after press", got, append(slices.Clone(highOrder[1:]), highOrder[0]))
	// The quotes turn between two presses: the order in hand is followed.
	changes(a, turned)
	a.step(1)
	if a.data.MenuBar != "nf_IF0" {
		t.Fatal("skipped to", a.data.MenuBar)
	}
	pass(time.Minute)
	changes(a, turned)
	a.data.MenuBar = "sh600519"
	a.step(1)
	if a.data.MenuBar != "sh000001" {
		t.Fatal("not taken anew after a rest", a.data.MenuBar)
	}
}

// With a panel on screen, the press that moves the menu bar does not have the
// order taken anew under it.
func TestStepHoldsTheOrderOfAPanelOnScreen(t *testing.T) {
	a, _, pass, _ := opened(t, wideW)
	panels(a)
	a.data.MenuBar = "hk00700"
	pass(time.Minute)
	a.step(1)
	a.step(1)
	if a.data.MenuBar != "sh600519" {
		t.Fatal("after two presses", a.data.MenuBar)
	}
	wantOrder(t, "held", a.side.order.Peek(), highOrder)
}

func TestOnTopComesFirstInEveryOrder(t *testing.T) {
	a, tt, _, _ := opened(t, wideW)
	a.data.Top = []string{"sh000001", "110022"}
	for way, want := range map[string][]string{
		"":     {"110022", "sh000001", "hk00700", "nf_IF0", "sh600519", "sz000001", "usr_aapl", "hf_CL"},
		"low":  {"sh000001", "110022", "usr_aapl", "sz000001", "sh600519", "nf_IF0", "hk00700", "hf_CL"},
		"hand": {"sh000001", "110022", "sh600519", "hk00700", "usr_aapl", "sz000001", "nf_IF0", "hf_CL"},
	} {
		a.data.Sort = way
		a.saved.Set(a.data.Clone())
		a.resortAll()
		wantOrder(t, "sorted "+way, screen(t, a, tt), want)
	}
	a.data.Sort = "hand" // the loop above ends on any of the three
	a.saved.Set(a.data.Clone())
	a.resortAll()
	panel, float := panels(a)
	for _, p := range []*ui.Tester{panel, float} {
		wantOrder(t, "a panel", screen(t, a, p)[:2], []string{"sh000001", "110022"})
	}
	a.pickFilter("a", true)
	wantOrder(t, "a market", a.listed(), []string{"sh000001", "sh600519", "sz000001"})
	a.pickFilter("g0", true)
	wantOrder(t, "a group", a.listed(), []string{"110022"})
}

func TestMovingByHandStaysWithinItsPart(t *testing.T) {
	a := newTestApp(t)
	a.data.Sort = "hand"
	a.data.Top = []string{"hk00700", "usr_aapl", "110022"}
	// On screen: hk00700 usr_aapl 110022, sh600519 sh000001 sz000001 nf_IF0 hf_CL
	stocks := slices.Clone(a.data.Stocks)
	a.move("all", []int{0}, 6) // past its part, to the edge of it
	wantOrder(t, "down out of the top", a.data.Stocks, []string{"sh600519", "sh000001", "usr_aapl", "hk00700", "sz000001", "nf_IF0", "hf_CL"})
	a.move("all", []int{6}, 0) // usr_aapl hk00700 110022 sh600519 sh000001 sz000001 nf_IF0
	wantOrder(t, "up into the top", a.data.Stocks, []string{"nf_IF0", "sh600519", "usr_aapl", "hk00700", "sh000001", "sz000001", "hf_CL"})
	was := slices.Clone(a.data.Stocks)
	a.move("all", []int{2}, 0) // a fund has no order across the two
	a.move("all", []int{0, 4}, 1)
	a.move("all", []int{20}, 0)
	a.move("all", []int{0}, -1)
	a.move("all", []int{0}, len(a.data.Codes())+1)
	wantOrder(t, "a fund, both parts, out of range", a.data.Stocks, was)
	// Off the top, a row is where it was by hand.
	a.data.Stocks = stocks
	a.data.Top = []string{"hk00700"}
	a.toggleTop("hk00700")
	wantOrder(t, "off the top", project(a.data.Codes(), nil, a.data.Top, 0), a.data.Codes())
	wantOrder(t, "by hand", a.data.Stocks, stocks)
}

func TestMovesEndAtTheEdgeOfTheTop(t *testing.T) {
	a, tt, _, _ := opened(t, wideW)
	a.data.Sort, a.data.Top = "hand", []string{"sh600519", "sh000001"}
	a.saved.Set(a.data.Clone())
	tt.Frame()
	for code, off := range map[string]string{"sh000001": "Move down", "hk00700": "Move up"} {
		if err := tt.RightClick(label(tt, code)); err != nil {
			t.Fatal(err)
		}
		if tt.ChooseMenuItem(off) == nil {
			t.Error(off, "offered on", code)
		}
		tt.CloseMenu()
	}
	// A fund beside stocks has no order to move in.
	for _, off := range []string{"Move up", "Move down"} {
		if err := tt.RightClick(label(tt, "110022")); err != nil {
			t.Fatal(err)
		}
		if tt.ChooseMenuItem(off) == nil {
			t.Error(off, "offered on a fund")
		}
		tt.CloseMenu()
	}
}

func TestOnTopGoesWithTheCode(t *testing.T) {
	a := newTestApp(t)
	a.write()
	a.toggleTop("hk00700")
	if got := store.Open(a.data.Dir()).Top; !slices.Equal(got, []string{"hk00700"}) {
		t.Fatal("kept", got)
	}
	a.change(func(d *store.Data) error { return removeFrom(d, "all", "hk00700") })
	if len(a.data.Top) != 0 {
		t.Fatal("still on top", a.data.Top)
	}
	a.toggleTop("sh000001")
	a.edit.backup.Set(&vscode.Backup{Data: store.Data{Stocks: []string{"sh600519"}, Top: []string{"sh600519"}}})
	a.applyRestore()
	if !slices.Equal(a.data.Top, []string{"sh600519"}) {
		t.Fatal("restored", a.data.Top)
	}
	a.undoRestore()
	if !slices.Equal(a.data.Top, []string{"sh000001"}) {
		t.Fatal("undone", a.data.Top)
	}
	a.edit.backup.Set(&vscode.Backup{Data: store.Data{Stocks: []string{"sh600519"}}})
	a.applyRestore()
	a.toggleTop("sh600519")
	if a.undo.Peek() != nil {
		t.Fatal("a restore still undone after putting a row on top")
	}
}

func TestOnTopSaysNothing(t *testing.T) {
	a := newTestApp(t)
	a.data.Top = []string{"sh600519"}
	a.saved.Set(a.data.Clone())
	tt := ui.NewTester(a.mainView, wideW, 800)
	tt.Advance(time.Second)
	if _, ok := tt.Find("Pinned to top"); !ok {
		t.Fatal("no mark", tt.Texts())
	}
	noneRevealing(t, "on top", tt.Texts())
	press(t, tt, "Unpin from top")
	if len(a.data.Top) != 0 {
		t.Fatal("still on top")
	}
	tt.Advance(time.Second)
	if err := tt.RightClick("edge/txkg"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if menu := tt.Menu(); !slices.Contains(menu, "Pin to top") {
		t.Fatal("not offered", menu)
	}
	if err := tt.ChooseMenuItem("Pin to top"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.data.Top, []string{"hk00700"}) {
		t.Fatal("from the list", a.data.Top)
	}
}
