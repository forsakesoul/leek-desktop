package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

const (
	byHand = "Sort by change, manual order"
	high   = "Sort by change, high to low"
	low    = "Sort by change, low to high"
)

// ranked is the veiled window with every row under a name of its own and a
// change of its own, and a clock that moves only when told.
func ranked(t *testing.T, width float32) (a *app, tt *ui.Tester, pass func(time.Duration)) {
	a = newTestApp(t)
	at := time.Date(2026, 12, 25, 3, 30, 0, 0, time.UTC)
	a.now = func() time.Time { return at }
	a.data.Aliases = map[string]string{}
	for _, c := range a.data.Codes() {
		a.data.Aliases[c] = "n-" + c
	}
	a.data.Sort = "hand" // where these start from, no longer the default
	a.saved.Set(a.data.Data)
	// hf_CL has no price; sz000001 and 110022 are level, in that order by hand.
	changes(a, map[string]float64{"sh600519": 1, "sh000001": -2, "hk00700": 3, "usr_aapl": -1, "sz000001": 0, "nf_IF0": 2, "110022": 0})
	a.closeDetail()
	at = at.Add(time.Minute)
	tt = ui.NewTester(a.mainView, width, 800)
	tt.Frame()
	return a, tt, func(d time.Duration) { at = at.Add(d); tt.Advance(time.Second) }
}

func changes(a *app, to map[string]float64) {
	prices := map[string]quote.Quote{}
	for code, change := range to {
		prices[code] = quote.Quote{Code: code, Price: 10, PrevClose: 10, Percent: change, Decimals: 2}
	}
	a.prices.Set(prices)
}

var (
	manual    = []string{"sh600519", "sh000001", "hk00700", "usr_aapl", "sz000001", "nf_IF0", "hf_CL", "110022"}
	highOrder = []string{"hk00700", "nf_IF0", "sh600519", "sz000001", "110022", "usr_aapl", "sh000001", "hf_CL"}
	lowOrder  = []string{"sh000001", "usr_aapl", "sz000001", "110022", "sh600519", "nf_IF0", "hk00700", "hf_CL"}
)

// label is the text a row of code is under, or "".
func label(tt *ui.Tester, code string) string {
	for _, text := range tt.Texts() {
		if strings.HasSuffix(text, "/n-"+strings.ToLower(code)) {
			return text
		}
	}
	return ""
}

// screen is the codes in the order their rows are on screen.
func screen(t *testing.T, a *app, tt *ui.Tester) []string {
	t.Helper()
	tt.Frame()
	y := map[string]float32{}
	var codes []string
	for _, c := range a.data.Codes() {
		if r, ok := tt.Find(label(tt, c)); ok {
			y[c], codes = r.Y, append(codes, c)
		}
	}
	slices.SortFunc(codes, func(x, z string) int { return cmp.Compare(y[x], y[z]) })
	return codes
}

func wantOrder(t *testing.T, step string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s:\n got %v\nwant %v", step, got, want)
	}
}

func rowAt(t *testing.T, tt *ui.Tester, code string) ui.Point {
	t.Helper()
	r, ok := tt.Find(label(tt, code))
	if !ok {
		t.Fatal("no row of " + code)
	}
	return r.Center()
}

func TestTheHeadSortsByChange(t *testing.T) {
	a, tt, _ := ranked(t, wideW)
	wantOrder(t, "at first", screen(t, a, tt), manual)
	press(t, tt, byHand)
	wantOrder(t, "high first", screen(t, a, tt), highOrder)
	if _, ok := tt.Find("↓ Change"); !ok {
		t.Fatal("no arrow down", tt.Texts())
	}
	press(t, tt, high)
	wantOrder(t, "low first", screen(t, a, tt), lowOrder)
	if _, ok := tt.Find("↑ Change"); !ok {
		t.Fatal("no arrow up", tt.Texts())
	}
	press(t, tt, low)
	wantOrder(t, "by hand again", screen(t, a, tt), manual)
	wantOrder(t, "the order kept", a.data.Codes(), manual)
}

func TestTheHeadKeepsTheKeyboard(t *testing.T) {
	a, tt, _ := ranked(t, wideW)
	press(t, tt, byHand)
	for _, want := range [][]string{lowOrder, manual, highOrder} {
		a.saved.Set(a.data.Clone()) // as a name written would
		changes(a, map[string]float64{"sh600519": 1, "sh000001": -2, "hk00700": 3, "usr_aapl": -1, "sz000001": 0, "nf_IF0": 2, "110022": 0})
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		wantOrder(t, "enter on the head", screen(t, a, tt), want)
	}
}

func TestASortedListDoesNotDrag(t *testing.T) {
	a, tt, _ := ranked(t, wideW)
	press(t, tt, byHand)
	from, to := rowAt(t, tt, "hk00700"), rowAt(t, tt, "usr_aapl")
	tt.Drag(from, to)
	wantOrder(t, "after a drag", a.data.Codes(), manual)
	a.move("all", []int{0}, 3)
	wantOrder(t, "after a move", a.data.Codes(), manual)
	if err := tt.RightClick(label(tt, "hk00700")); err != nil {
		t.Fatal(err)
	}
	if menu := fmt.Sprint(tt.Menu()); strings.Contains(menu, "Move up") || strings.Contains(menu, "Move down") {
		t.Fatal("moves offered while sorted", menu)
	}
	if err := tt.ChooseMenuItem("Back to manual order"); err != nil {
		t.Fatal(err)
	}
	wantOrder(t, "back", screen(t, a, tt), manual)
	from, to = rowAt(t, tt, "sh600519"), rowAt(t, tt, "hk00700")
	tt.Drag(from, ui.Point{X: to.X, Y: to.Y + 10})
	if a.data.Codes()[0] == "sh600519" {
		t.Fatal("the order by hand no longer drags")
	}
}

var turned = map[string]float64{"sh600519": 9, "sh000001": 8, "hk00700": -9, "usr_aapl": 7, "sz000001": 6, "nf_IF0": 5, "110022": 4}

func TestRowsHoldStillUnderThePointer(t *testing.T) {
	a, tt, pass := ranked(t, wideW)
	press(t, tt, byHand)
	tt.MoveTo(rowAt(t, tt, "sh600519"))
	for range 3 {
		pass(time.Minute)
		changes(a, turned)
		a.settled()
		wantOrder(t, "with the pointer over it", screen(t, a, tt), highOrder)
	}
	if _, ok := tt.Find("+9.00%"); !ok {
		t.Fatal("the figures do not follow", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: 20, Y: 20})
	a.settled()
	if got := screen(t, a, tt); got[0] != "sh600519" || got[len(got)-2] != "hk00700" {
		t.Fatal("not sorted again once the pointer left", got)
	}
}

func TestWhenTheListSortsItself(t *testing.T) {
	for _, c := range []struct {
		name  string
		width float32
		do    func(a *app, tt *ui.Tester, pass func(time.Duration))
		moves bool
	}{
		{"left alone", wideW, func(*app, *ui.Tester, func(time.Duration)) {}, true},
		{"a key on the list", wideW, func(a *app, tt *ui.Tester, pass func(time.Duration)) {
			// The mark is moved by the arrows, then the pointer goes.
			a.edit.selected.Set("sh000001")
			tt.Frame()
			pass(5 * time.Second)
		}, false},
		{"a detail just left", wideW, func(a *app, tt *ui.Tester, pass func(time.Duration)) {
			a.openCode("sh000001")
			pass(time.Minute)
			a.closeDetail()
		}, false},
		{"a dialog", wideW, func(a *app, tt *ui.Tester, _ func(time.Duration)) { a.edit.asking.Set(true) }, false},
		{"the detail alone", 700, func(a *app, tt *ui.Tester, pass func(time.Duration)) {
			a.openCode("sh000001")
			tt.Frame()
			pass(time.Minute)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, tt, pass := ranked(t, c.width)
			press(t, tt, byHand)
			tt.MoveTo(ui.Point{X: 20, Y: 20})
			pass(time.Minute)
			c.do(a, tt, pass)
			was := slices.Clone(a.sort.order.Peek())
			changes(a, turned)
			a.settled()
			if moved := !slices.Equal(was, a.sort.order.Peek()); moved != c.moves {
				t.Fatal("sorted again:", moved)
			}
		})
	}
}

func TestTheListSortsItselfNoMoreThanEveryTenSeconds(t *testing.T) {
	a, tt, pass := ranked(t, wideW)
	press(t, tt, byHand)
	tt.MoveTo(ui.Point{X: 20, Y: 20})
	a.sort.touched = time.Time{}
	pass(5 * time.Second)
	changes(a, turned)
	a.settled()
	wantOrder(t, "within ten seconds", screen(t, a, tt), highOrder)
	pass(6 * time.Second)
	a.settled()
	if screen(t, a, tt)[0] != "sh600519" {
		t.Fatal("not sorted after ten seconds", screen(t, a, tt))
	}
}

func TestAPressOpensTheRowPressed(t *testing.T) {
	a, tt, pass := ranked(t, wideW)
	press(t, tt, byHand)
	at := rowAt(t, tt, "nf_IF0")
	tt.Press(at, 0)
	pass(time.Minute)
	changes(a, turned)
	a.settled()
	tt.Release(at)
	if got := a.edit.opened.Peek(); got != "nf_IF0" {
		t.Fatal("opened", got)
	}
}

func TestTheNeighboursAreThoseOnScreen(t *testing.T) {
	a, tt, _ := ranked(t, 700)
	press(t, tt, byHand)
	press(t, tt, label(tt, "nf_IF0"))
	if _, ok := tt.Find("2 / 8"); !ok {
		t.Fatal("not counted as sorted", tt.Texts())
	}
	press(t, tt, "Next service")
	if got := a.edit.opened.Peek(); got != "sh600519" {
		t.Fatal("next is", got)
	}
	a.around(-1)
	a.around(-1)
	if got := a.edit.opened.Peek(); got != "hk00700" {
		t.Fatal("previous is", got)
	}
}

func TestTheArrowKeysFollowTheScreen(t *testing.T) {
	a, tt, _ := ranked(t, wideW)
	press(t, tt, byHand)
	press(t, tt, label(tt, "hk00700"))
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if got := a.edit.opened.Peek(); got != "nf_IF0" {
		t.Fatal("down from the first is", got, strings.Join(tt.Texts(), "|"))
	}
}

func TestWhatSortsAtOnce(t *testing.T) {
	a, tt, _ := ranked(t, wideW)
	press(t, tt, byHand)
	changes(a, turned)
	a.pickFilter("a", true)
	wantOrder(t, "a filter picked", a.listed(), []string{"sh600519", "sh000001", "sz000001"})
	a.pickFilter("all", true)
	// Taken off, a code only drops out.
	changes(a, map[string]float64{"sh600519": 1, "sh000001": 2, "hk00700": 3, "usr_aapl": 4, "sz000001": 5, "nf_IF0": 6, "110022": 7})
	was := slices.DeleteFunc(slices.Clone(a.listed()), func(c string) bool { return c == "usr_aapl" })
	a.remove("all", "usr_aapl")
	a.edit.confirm()
	wantOrder(t, "one taken off", screen(t, a, tt), was)
	a.addStock(quote.Match{Code: "sh600000"})
	// The quote store of a test is empty, so what the order holds tells.
	if got := a.sort.order.Peek(); !slices.Contains(got, "sh600000") {
		t.Fatal("not sorted on adding", got)
	}
}

func TestSortingLeavesTheOrderByHand(t *testing.T) {
	a, tt, _ := ranked(t, wideW)
	before := slices.Clone(a.data.PanelCodes())
	press(t, tt, byHand)
	wantOrder(t, "the small panel", a.data.PanelCodes(), before)
	wantOrder(t, "the codes", a.data.Codes(), manual)
}

func TestAQuoteUpdateSortsAgain(t *testing.T) {
	a, tt, pass := ranked(t, wideW)
	press(t, tt, byHand)
	tt.MoveTo(ui.Point{X: 20, Y: 20})
	pass(time.Minute)
	a.update() // the store of a test has no quotes: all level, as by hand
	wantOrder(t, "after an update", a.sort.order.Peek(), manual)
}

// Enough of them that an unstable sort would not leave equals alone.
func TestEqualsStayAsByHand(t *testing.T) {
	a := newTestApp(t)
	level := map[string]float64{}
	var want []string
	a.data.Stocks = nil
	for i := range 40 {
		code := fmt.Sprintf("sh6000%02d", i)
		a.data.Stocks = append(a.data.Stocks, code)
		level[code] = float64(i % 2)
	}
	for _, rest := range []int{1, 0} {
		for _, c := range a.data.Stocks {
			if level[c] == float64(rest) {
				want = append(want, c)
			}
		}
	}
	changes(a, level)
	a.resort() // high first, as with nothing said
	wantOrder(t, "equals", a.sort.order.Peek()[:40], want)
}

// The head is not made anew as a name is written, or the press is lost.
func TestTheHeadTakesAClickOverAWrittenName(t *testing.T) {
	a := newTestApp(t)
	a.data.Plain, a.data.Sort = true, "hand"
	a.saved.Set(a.data.Clone())
	a.closeDetail()
	tt := ui.NewTester(a.mainView, wideW, 800)
	tt.Frame()
	head, ok := tt.Find("按涨跌幅排序，手动顺序")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.Press(head.Center(), 0)
	a.data.Aliases["sz000001"] = "payh"
	a.write()
	tt.Frame()
	tt.Release(head.Center())
	if a.data.Sort != "" {
		t.Fatal("the click was lost")
	}
}

// restored is the sorted window just after a backup brought in usr_msft,
// which has no price yet, and the pointer elsewhere.
func restored(t *testing.T) (a *app, tt *ui.Tester) {
	a, tt, pass := ranked(t, wideW)
	a.write()
	press(t, tt, byHand)
	press(t, tt, label(tt, "hk00700")) // a click on the list just before
	a.closeDetail()
	pass(time.Minute)
	a.edit.backup.Set(&vscode.Backup{Data: store.Data{
		Stocks: []string{"sh600519", "sh000001", "usr_msft"}, FundGroups: []store.Group{},
		Aliases: map[string]string{"sh600519": "n-sh600519", "sh000001": "n-sh000001", "usr_msft": "n-usr_msft"},
	}})
	a.applyRestore()
	// The store of a test is empty: these are the prices kept on show.
	changes(a, map[string]float64{"sh600519": 1, "sh000001": -2})
	a.resort()
	tt.MoveTo(ui.Point{X: 20, Y: 20})
	wantOrder(t, "with no price", screen(t, a, tt), []string{"sh600519", "sh000001", "usr_msft"})
	return a, tt
}

var arrived = map[string]float64{"sh600519": 1, "sh000001": -2, "usr_msft": 1.4}

func TestAFirstPriceTakesItsPlace(t *testing.T) {
	a, tt := restored(t)
	changes(a, arrived)
	a.settled() // no time has passed, and the restore was no click on the list
	wantOrder(t, "priced", screen(t, a, tt), []string{"usr_msft", "sh600519", "sh000001"})
}

func TestAFirstPriceMovesNothingUnderTheHand(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(a *app, tt *ui.Tester)
	}{
		{"the pointer over the list", func(a *app, tt *ui.Tester) { tt.MoveTo(rowAt(t, tt, "sh000001")) }},
		{"a row just clicked", func(a *app, tt *ui.Tester) {
			press(t, tt, label(tt, "sh000001"))
			tt.MoveTo(ui.Point{X: 20, Y: 20})
		}},
		{"an arrow just pressed", func(a *app, tt *ui.Tester) {
			press(t, tt, label(tt, "sh000001"))
			a.sort.touched = time.Time{}
			tt.Key(0, ui.KeyDown)
			tt.MoveTo(ui.Point{X: 20, Y: 20})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, tt := restored(t)
			c.do(a, tt)
			changes(a, arrived)
			a.settled()
			wantOrder(t, "priced", screen(t, a, tt), []string{"sh600519", "sh000001", "usr_msft"})
		})
	}
}
