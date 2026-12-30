package app

import (
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// facing is the plain window on the detail of code, at a clock of its own.
func facing(t *testing.T, code string) (a *app, tt *ui.Tester, now *time.Time) {
	a = newTestApp(t)
	at := time.Date(2026, 12, 25, 3, 30, 0, 0, time.UTC) // Friday, half past eleven in Shanghai
	a.now = func() time.Time { return at }
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	a.openCode(code)
	tt = ui.NewTester(a.mainView, wideW, 1000)
	tt.Advance(time.Second)
	return a, tt, &at
}

func rect(t *testing.T, tt *ui.Tester, name string) ui.Rect {
	t.Helper()
	tt.Advance(time.Second)
	r, ok := tt.Find(name)
	if !ok {
		t.Fatal("no", name, tt.Texts())
	}
	return r
}

func TestTheFactsStandInTwoColumnsBeforeTheyCome(t *testing.T) {
	a, tt, now := facing(t, "sh600519")
	for _, pair := range [][2]string{{"今开", "昨收"}, {"最高", "最低"}, {"成交额", "换手率"}, {"市盈率", "总市值"}} {
		l, r := rect(t, tt, pair[0]), rect(t, tt, pair[1])
		if !near(l.Y, r.Y) || l.X >= r.X {
			t.Errorf("%v not side by side: %v %v", pair, l, r)
		}
	}
	dashes := 0
	for _, text := range tt.Texts() {
		if text == "--" {
			dashes++
		}
	}
	if dashes < 4 {
		t.Errorf("%d places held in %q", dashes, tt.Texts())
	}
	button := rect(t, tt, "录入持仓").Y
	a.gotFacts("sh600519", quote.Facts{Kind: quote.StockFacts, Amount: 3166580645, Turnover: .17, PE: -5.79, Cap: 1914487e6}, nil, *now)
	for _, want := range []string{"31.7亿", "0.17%", "亏损", "1.91万亿"} {
		if !tt.HasText(want) {
			t.Error("no", want, tt.Texts())
		}
	}
	if y := rect(t, tt, "录入持仓").Y; y != button || !a.edit.movedAt.IsZero() {
		t.Errorf("the button moved from %v to %v", button, y)
	}
	// A failure leaves what there was.
	a.gotFacts("sh600519", quote.Facts{}, errors.New("down"), *now)
	if !tt.HasText("31.7亿") {
		t.Error("lost", tt.Texts())
	}
	// Those of another code are not shown.
	a.gotFacts("sh000001", quote.Facts{Kind: quote.AmountOnly, Amount: 5563e8}, nil, *now)
	if tt.HasText("5,563亿") || tt.HasText("5563亿") {
		t.Error("another's", tt.Texts())
	}
}

// A US fund is not told from a share by its code: the answer takes rows away,
// and the buttons that come up under the pointer wait.
func TestRowsThatGoHoldTheButtonsBack(t *testing.T) {
	a, tt, now := facing(t, "usr_aapl")
	before := rect(t, tt, "改别名").Y
	a.gotFacts("usr_aapl", quote.Facts{Kind: quote.AmountOnly, Amount: 2e10}, nil, *now)
	if after := rect(t, tt, "改别名").Y; after >= before {
		t.Fatalf("no row went: %v to %v", before, after)
	}
	press(t, tt, "改别名")
	if a.edit.naming.Peek() {
		t.Error("pressed as it arrived")
	}
	*now = now.Add(doubleClick)
	press(t, tt, "改别名")
	if !a.edit.naming.Peek() {
		t.Error("still held back")
	}
}

func TestVeiledThereAreNoFactsAndNoneAreAskedFor(t *testing.T) {
	a, tt, _ := facing(t, "sh600519")
	a.gotFacts("sh600519", quote.Facts{Kind: quote.StockFacts, Amount: 3166580645, Turnover: .17, PE: 23, Cap: 1914487e6}, nil, a.now())
	a.toggleLook()
	tt.Advance(time.Second)
	noneRevealing(t, "detail", tt.Texts())
	for _, text := range tt.Texts() {
		if strings.ContainsAny(text, "亿额率") {
			t.Error("veiled:", text)
		}
	}
	if a.edit.facts.code != "" {
		t.Error("still wanted of", a.edit.facts.code)
	}
}

func TestWhenFactsAreAskedFor(t *testing.T) {
	a := newTestApp(t)
	noon := time.Date(2026, 12, 25, 3, 30, 0, 0, time.UTC)
	night := time.Date(2026, 12, 25, 13, 0, 0, 0, time.UTC)
	due := func(step, code string, now time.Time, want bool) {
		t.Helper()
		if a.factsDue(code, now) != want {
			t.Errorf("%s: due %v", step, !want)
		}
	}
	due("never asked", "sh600519", night, true)
	due("a coin", "cc_btc", noon, false)
	due("a fund", "110022", noon, false)
	a.edit.facts.at["sh600519"] = night
	due("closed, and never answered", "sh600519", night.Add(time.Minute), true)
	a.edit.facts.got.Set(map[string]quote.Facts{"sh600519": {}})
	a.edit.facts.at["sh600519"] = noon
	due("within the minute", "sh600519", noon.Add(59*time.Second), false)
	due("a minute on", "sh600519", noon.Add(time.Minute), true)
	// The quotes of newTestApp are of half past eleven, before this one was asked.
	a.edit.facts.at["sh600519"] = night
	due("closed, and nothing traded since", "sh600519", night.Add(time.Hour), false)
	a.edit.facts.at["sh600519"] = noon.Add(-time.Hour)
	due("closed, asked before the last trade", "sh600519", night, true)
}

type factsSource struct {
	asked []string
	body  []byte
}

func (c *factsSource) RoundTrip(r *http.Request) (*http.Response, error) {
	c.asked = append(c.asked, r.URL.String())
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(c.body)))}, nil
}

func TestFactsAreAskedForWhileTheDetailShows(t *testing.T) {
	a := newTestApp(t)
	body, err := os.ReadFile("../quote/testdata/facts_tx.gbk")
	if err != nil {
		t.Fatal(err)
	}
	source := &factsSource{body: body}
	a.quotes = quote.New(&http.Client{Transport: source}, false, nil)
	posted := make(chan func(), 8)
	a.onMain = func(fn func()) { posted <- fn }
	now := time.Date(2026, 12, 25, 3, 30, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	shown := true
	a.shows = func() bool { return shown }
	answered := func() {
		t.Helper()
		for a.edit.facts.busy {
			select {
			case fn := <-posted:
				fn()
			case <-time.After(2 * time.Second):
				t.Fatal("no answer")
			}
		}
	}
	// Leafed past: nothing goes out until the pause is over.
	a.wantFacts("sh000001")
	a.wantFacts("sh600519")
	if len(source.asked) != 0 {
		t.Fatal("asked at once")
	}
	// What the source was asked is read only once its answer is in.
	for deadline := time.After(2 * time.Second); a.edit.facts.got.Peek() == nil; {
		select {
		case fn := <-posted:
			fn()
		case <-deadline:
			t.Fatal("never asked")
		}
	}
	if len(source.asked) != 1 || !strings.HasSuffix(source.asked[0], "q=sh600519") || a.edit.facts.got.Peek()["sh600519"].PE != 23.30 {
		t.Fatalf("%v %+v", source.asked, a.edit.facts.got.Peek())
	}
	a.fetchCandles() // the beat of the quotes
	answered()
	now = now.Add(time.Minute)
	a.fetchCandles()
	answered()
	if len(source.asked) != 2 {
		t.Errorf("after a minute: %v", source.asked)
	}
	now = now.Add(time.Minute)
	shown = false
	a.fetchCandles()
	answered()
	shown = true
	a.closeDetail()
	a.fetchCandles()
	answered()
	if len(source.asked) != 2 {
		t.Errorf("asked with no detail: %v", source.asked)
	}
}

func buying(t *testing.T) (*app, *ui.Tester) {
	a, tt, _ := facing(t, "sh600519")
	hold(a, "sh600519", 100, 1480)
	a.editHolding("sh600519")
	tt.Advance(time.Second)
	return a, tt
}

func TestBuyingMore(t *testing.T) {
	a, tt := buying(t)
	press(t, tt, "加仓")
	tt.Advance(time.Second)
	if tt.HasText("清除持仓") || !tt.HasText("填完这里显示新的数量和成本价") || !tt.HasText("想算手续费，就摊进买入价") {
		t.Fatal(tt.Texts())
	}
	saved := func() store.Holding { return a.data.Holdings["sh600519"] }
	// Half filled or wrong, neither the button nor Enter does anything.
	for _, typed := range [][2]string{{"", ""}, {"50", ""}, {"50", "x"}, {"-1", "1530"}} {
		a.edit.bought.Set(typed[0])
		a.edit.paid.Set(typed[1])
		tt.Advance(time.Second)
		if n, ok := tt.AccessByRole(ui.RoleButton, "保存"); !ok || !n.Disabled {
			t.Errorf("%v: save can be pressed (%v)", typed, ok)
		}
		a.saveHolding()
		if !a.edit.holding.Peek() || a.edit.holdingNote.Peek() != nil || saved() != (store.Holding{Quantity: 100, Cost: 1480}) {
			t.Fatalf("%v: %v %v", typed, saved(), a.edit.holding.Peek())
		}
	}
	a.edit.bought.Set("")
	a.edit.paid.Set("")
	tt.Advance(time.Second)
	into := func(field, text string) {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleTextField, field)
		if !ok {
			t.Fatal("no field", field)
		}
		tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
		tt.Type(text)
	}
	into("加仓数量", "50")
	into("买入价", "1530")
	tt.Advance(time.Second)
	for _, want := range []string{"100 → 150", "1,480 → 1,496.6667"} {
		if !tt.HasText(want) {
			t.Error("no", want, tt.Texts())
		}
	}
	// Each way keeps what was typed in it.
	press(t, tt, "修改")
	tt.Advance(time.Second)
	if a.edit.quantity.Peek() != "100" || a.edit.cost.Peek() != "1480" || !tt.HasText("清除持仓") {
		t.Error(a.edit.quantity.Peek(), a.edit.cost.Peek(), tt.Texts())
	}
	press(t, tt, "加仓")
	tt.Advance(time.Second)
	// Of what is held as it is saved.
	hold(a, "sh600519", 200, 1480)
	a.edit.paid.Set("")
	tt.Advance(time.Second)
	into("买入价", "1530")
	tt.Key(0, ui.KeyEnter)
	if got := saved(); got != (store.Holding{Quantity: 250, Cost: 1490}) || a.edit.holding.Peek() {
		t.Errorf("saved %v, open %v", got, a.edit.holding.Peek())
	}
	a.editHolding("sh600519")
	if a.edit.holdingWay.Peek() != 0 || a.edit.bought.Peek()+a.edit.paid.Peek() != "" {
		t.Error("opens as it was left")
	}
}

func TestNothingToAddToWithoutAHolding(t *testing.T) {
	a, tt, _ := facing(t, "sh600519")
	a.editHolding("sh600519")
	tt.Advance(time.Second)
	if tt.HasText("加仓") {
		t.Error(tt.Texts())
	}
}

// Opened while Option shows what is real, the dialog must not show what is
// held once it is let go of.
func TestVeiledTheDialogHasNoBuyingMore(t *testing.T) {
	defer func(mac bool) { look.Mac = mac }(look.Mac)
	look.Mac = true
	a, tt, _ := facing(t, "sh600519")
	hold(a, "sh600519", 100, 1480)
	a.toggleLook()
	tt.HoldModifiers(ui.Alt)
	tt.Advance(time.Second)
	a.editHolding("sh600519")
	tt.Advance(time.Second)
	for _, gone := range []string{"加仓", "Add"} {
		if _, ok := tt.AccessNamed(gone); ok {
			t.Error("offers", gone, tt.Texts())
		}
	}
	a.edit.holdingWay.Set(1)
	a.edit.bought.Set("50")
	a.edit.paid.Set("1530")
	tt.HoldModifiers(0)
	tt.Advance(time.Second)
	texts := tt.Texts()
	noneRevealing(t, "holding dialog", texts)
	// The dialog is the one there always was.
	if _, ok := tt.AccessNamed("Add units"); ok {
		t.Error("still adding:", texts)
	}
	for _, text := range texts {
		if strings.Contains(text, "→") || strings.Contains(text, "1,480") {
			t.Error("shows what is held:", text)
		}
	}
	if slices.Contains(texts, "100") {
		t.Error(texts)
	}
}

// Turning to the veiled look forgets what was typed to add.
func TestVeilingForgetsWhatWasBought(t *testing.T) {
	a, _ := buying(t)
	a.edit.holdingWay.Set(1)
	a.edit.bought.Set("50")
	a.edit.paid.Set("1530")
	a.toggleLook()
	if a.edit.holdingWay.Peek() != 0 || a.edit.bought.Peek()+a.edit.paid.Peek() != "" || a.edit.holding.Peek() {
		t.Error("kept", a.edit.bought.Peek(), a.edit.paid.Peek())
	}
}
