package app

import (
	"context"
	"errors"
	"image"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/alert"
	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/updates"
)

// The tests run inside the app, on a fake desktop.
func TestMain(m *testing.M) { os.Exit(apptest.Run(m)) }

type answer string

func (body answer) RoundTrip(*http.Request) (*http.Response, error) {
	if body == "" {
		return nil, errors.New("no network")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

// newTestApp lists one of everything, with quotes and series, and no network.
func newTestApp(t *testing.T) *app {
	data := store.Open(t.TempDir())
	data.Stocks = []string{"sh600519", "sh000001", "hk00700", "usr_aapl", "sz000001", "nf_IF0", "hf_CL"}
	data.FundGroups = []store.Group{{Name: "养老定投", Codes: []string{"110022"}}, {Name: "盈亏观察", Codes: []string{}}}
	data.MenuBar = "sh600519"
	data.Plain, data.Hint = false, false // as after choosing to veil
	data.Aliases = map[string]string{"sh600519": "gzmt", "hk00700": "txkg"}
	a := newApp(quote.New(&http.Client{Transport: answer("")}, false, nil), data)
	a.onMain = func(func()) {}
	a.listSeen = func() bool { return true }                     // a tester's window is in sight
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json") // never the real one
	at := time.Date(2026, 12, 25, 3, 30, 0, 0, time.UTC)
	prices, series := map[string]quote.Quote{}, map[string]quote.Series{}
	for i, code := range data.Codes() {
		change := []float64{0.31, -0.42}[i%2]
		prices[code] = quote.Quote{
			Code: code, Name: "贵州茅台股票基金", Currency: "CNY", Price: 1531.44, PrevClose: 1526.75, DayClose: 1526.75, Percent: change,
			Open: 1520, High: 1540, Low: 1510, Decimals: 2, Source: []quote.Source{quote.Sina, quote.Tencent}[i%2], Time: at,
		}
		if quote.HasMinutes(code) {
			series[code] = quote.Series{Prev: 1526.75, Times: []string{"0930", "0931"}, Prices: []float64{1518, 1531}}
		}
	}
	a.prices.Set(prices)
	a.series.Set(series)
	a.openCode(data.MenuBar) // most tests look at a detail
	return a
}

var (
	forbidden = regexp.MustCompile(`(?i)stock|fund|leek|股|基金|盈亏`)
	realCode  = regexp.MustCompile(`(?i)(sh|sz|bj)\d{6}|hk\d{5}|usr_|nf_|hf_`)
)

func revealing(text string) bool {
	return forbidden.MatchString(text) || realCode.MatchString(text) ||
		strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
}

func noneRevealing(t *testing.T, where string, texts []string) {
	t.Helper()
	if len(texts) == 0 {
		t.Errorf("%s: nothing shown", where)
	}
	for _, text := range texts {
		if revealing(text) {
			t.Errorf("%s gives away %q", where, text)
		}
	}
}

// redOrGreen counts the pixels in the colors of a rise or a fall that have
// another to their right. A colored word has them; the lone ones along the
// edges of ClearType text, a column of each hue, do not count.
func redOrGreen(img *image.RGBA) int {
	// Those of the default theme, light, which is what a Tester shows.
	return colorsOf(img, palettes["slate"][0])
}

// colorsOf is redOrGreen under another theme or appearance.
func colorsOf(img *image.RGBA, p palette) (n int) {
	up, down := style.Hex(p.up), style.Hex(p.down)
	near := func(a, b uint8) bool { return max(int(a)-int(b), int(b)-int(a)) < 16 } // the console accent, a teal, is 18 from the slate green
	colored := func(x, y int) bool {
		c := img.RGBAAt(x, y) // zero outside
		for _, want := range []style.Color{up, down} {
			w := want
			if near(c.R, w.R) && near(c.G, w.G) && near(c.B, w.B) {
				return true
			}
		}
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if colored(x, y) && colored(x+1, y) {
				n++
			}
		}
	}
	return n
}

// The smallest colored thing shown must not slip past the count.
func TestASmallColoredWordIsSeen(t *testing.T) {
	for _, color := range []style.Color{colorUp, colorDown} {
		for _, word := range []string{"+3", "−1", "涨"} {
			tt := ui.NewTester(func() {
				ui.Current().SetThemes(themes(""))
				ui.Text(word).Style(style.FontSize(11.5), style.TextColor(color))
			}, 60, 30)
			tt.Frame()
			if redOrGreen(tt.Image()) == 0 {
				t.Errorf("%q in %v is missed", word, color)
			}
		}
	}
}

func TestVeiledShowsNothingOfMarkets(t *testing.T) {
	a := newTestApp(t)
	main := ui.NewTester(a.mainView, 980, 600)
	sweep := func(where string, tt *ui.Tester) {
		t.Helper()
		tt.Frame()
		noneRevealing(t, where, tt.Texts())
		if n := redOrGreen(tt.Image()); n > 0 {
			t.Errorf("%s: %d red or green pixels", where, n)
		}
	}
	sweep("main window", main)
	panel := ui.NewTester(a.panelView, panelWidth, panelHeight)
	sweep("panel", panel)

	for _, filter := range []string{"a", "hk", "futures", "g0", "g1"} {
		a.edit.filter.Set(filter)
		sweep("view "+filter, main)
	}
	a.edit.filter.Set("all")

	// Holdings do not show at all, and their dialog opens with empty fields.
	hold(a, "sh600519", 4321, 987.65)
	hold(a, "110022", 4321, 987.65)
	noAmounts := func(where string, tt *ui.Tester) {
		t.Helper()
		sweep(where, tt)
		for _, text := range tt.Texts() {
			if strings.Contains(text, "4,321") || strings.Contains(text, "4321") || strings.Contains(text, "987") {
				t.Errorf("%s gives away %q", where, text)
			}
		}
		for _, text := range tt.Texts() {
			if strings.Contains(text, "•") || strings.Contains(text, "Δ") || text == "Set capacity" || text == "Edit capacity" {
				t.Errorf("%s hints at holdings: %q", where, text)
			}
		}
	}
	noAmounts("holdings", main)
	noAmounts("holdings in the panel", panel)
	a.editHolding("sh600519")
	main.Advance(time.Second)
	noAmounts("holding dialog", main)
	if a.edit.quantity.Peek()+a.edit.cost.Peek() != "" {
		t.Error("the fields are filled while veiled")
	}
	a.saveHolding() // saved untouched
	if len(a.data.Holdings) != 2 {
		t.Error("an untouched veiled dialog removed a holding")
	}
	a.ask(func(l look.Look) string { return l.AlsoHeld() }, func() {})
	main.Advance(time.Second)
	sweep("remove with a holding", main)
	a.edit.asking.Set(false)
	main.Advance(time.Second)

	// So do alert rules: listed, edited, asked about and muted.
	a.data.AddRule("sh600519", store.Rule{Target: 987.65})
	a.data.Alerts.Off = true
	a.saved.Set(a.data.Clone())
	a.muted.Set(true)
	sweep("rules", main)
	for _, text := range main.Texts() {
		if strings.Contains(text, "987") {
			t.Errorf("a rule gives away %q", text)
		}
	}
	if !main.HasText("latency above threshold") {
		t.Errorf("rules: %q", main.Texts())
	}
	a.addRule("sh600519")
	a.edit.ruleValue.Set("x")
	a.saveRule()
	main.Advance(time.Second)
	sweep("rule dialog", main)
	a.edit.ruling.Set(false)
	a.remove("all", "sh600519")
	main.Advance(time.Second)
	sweep("remove with rules", main)
	a.edit.asking.Set(false)
	main.Advance(time.Second)
	a.muted.Set(false)

	for where, err := range map[string]error{
		"duplicate": store.ErrDuplicate, "damaged": errors.Join(store.ErrDamaged, errors.New("/x/sh600519")),
		"unknown": errors.New("Get https://hq.sinajs.cn/list=sh600519: 股票"),
	} {
		a.problem.Set(saying(err))
		a.edit.note.Set(saying(err))
		sweep(where, main)
		sweep(where+" in the panel", panel)
	}
	a.problem.Set(func(l look.Look) string { return l.NotSaved(errors.New("写 sh600519")) })
	sweep("not saved", main)
	a.taken.Set(func(l look.Look) string { return l.Taken(hideKey) })
	sweep("shortcut taken", main)
	a.problem.Set(nil)
	a.taken.Set(nil)

	a.edit.matches.Set([]quote.Match{{Code: "sh600519", Name: "贵州茅台", Abbr: "gzmt"}, {Code: "nf_IF0"}, {Code: "110022", Name: "易方达消费行业基金", Fund: true}})
	sweep("search results", main)
	a.clearSearch()

	for _, row := range []string{"core/gzmt", "batch-1"} {
		main.Frame()
		if err := main.RightClick(row); err != nil {
			t.Fatal(err, main.Texts())
		}
		noneRevealing(t, "menu of "+row, main.Menu())
		main.CloseMenu()
	}

	close := func() {
		a.edit.asking.Set(false)
		a.edit.naming.Set(false)
		a.edit.settings.Set(false)
		main.Advance(time.Second)
	}
	for where, show := range map[string]func(){
		"remove":       func() { a.remove("all", "sh600519") },
		"rename group": func() { a.renameGroup(0, "养老定投") },
		"alias":        func() { a.rename("sh600519") },
		"group":        a.newGroup, "settings": a.openSettings,
	} {
		show()
		main.Advance(time.Second)
		sweep(where+" dialog", main)
		close()
	}

	var labels []string
	for _, item := range a.menu().Items() {
		if item.Label != "" {
			labels = append(labels, item.Label)
		}
	}
	noneRevealing(t, "tray menu", append(labels, a.title(), look.AppName))
}

// hold gives a test app a holding, in memory.
func hold(a *app, code string, quantity, cost float64) {
	a.data.SetHolding(code, store.Holding{Quantity: quantity, Cost: cost})
	a.saved.Set(a.data.Clone())
}

func TestHoldingsAreEnteredAndRemoved(t *testing.T) {
	a := newTestApp(t)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	tt := ui.NewTester(a.mainView, 980, 600)
	a.editHolding("sh600519")
	tt.Advance(time.Second)
	a.edit.quantity.Set("100")
	a.saveHolding()
	if a.edit.holdingNote.Peek() == nil || len(a.data.Holdings) != 0 {
		t.Fatal("took a holding without a cost")
	}
	a.edit.cost.Set("1500")
	a.saveHolding()
	if got := store.Open(a.data.Dir()).Holdings["sh600519"]; got != (store.Holding{Quantity: 100, Cost: 1500}) {
		t.Fatalf("on disk %+v", got)
	}
	// Saving keeps what the store knows, which is nothing: put the price back.
	quotes := newTestApp(t).prices.Peek()
	a.prices.Set(quotes)
	tt.Advance(time.Second)
	for _, want := range []string{"100", "1,500", "+3,144.00", "累计盈亏 +3,144.00", "编辑持仓"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	a.editHolding("sh600519")
	a.edit.quantity.Set("")
	a.edit.cost.Set("")
	a.saveHolding()
	if len(a.data.Holdings) != 0 {
		t.Error("emptying did not remove it")
	}
}

const sample = `{
  "leek-fund.stocks": ["sh600000", "hk00001", "nf_IF0", "nonsense"], // made up
  "leek-fund.funds": [["000001"]],
  "leek-fund.fundGroups": ["股票型基金"],
  "leek-fund.stockPrice": {"sh600000": {"amount": 4321, "unitPrice": 987.65}, "nf_IF0": {"amount": 1, "unitPrice": 1}},
  "leek-fund.stockPortfolio": {},
}`

func TestImport(t *testing.T) {
	a := newTestApp(t)
	hold(a, "sh600519", 4321, 987.65)
	if err := a.data.Save(); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.mainView, 980, 600)
	veiled := func(where string) {
		t.Helper()
		tt.Advance(time.Second)
		noneRevealing(t, where, tt.Texts())
	}

	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(a.settingsPath, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("{ broken")
	a.openImport()
	veiled("unreadable file")
	if !tt.HasText("not a config file") {
		t.Errorf("texts %q", tt.Texts())
	}

	write(sample)
	a.openImport()
	veiled("preview")
	for _, want := range []string{"Services: 3", "Jobs: 1", "Service capacities: 1", "Job capacities: not found, kept for what stays listed", "Skipped (not understood): 1"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	if a.edit.takeHeld.Peek() {
		t.Error("a newer layout takes holdings unasked")
	}
	a.edit.takeHeld.Set(true)
	tt.Advance(time.Second)
	tt.Click("Import")
	if !slices.Equal(a.data.Stocks, []string{"sh600000", "hk00001", "nf_IF0"}) || a.data.FundGroups[0].Name != "股票型基金" ||
		len(a.data.Holdings) != 1 || a.data.Holdings["sh600000"].Quantity != 4321 {
		t.Errorf("imported %+v", a.data.Data)
	}
	kept, err := filepath.Glob(filepath.Join(a.data.Dir(), "data.json.before-import-*"))
	if err != nil || len(kept) != 1 {
		t.Errorf("no copy kept: %v %v", kept, err)
	}
	if b, err := os.ReadFile(a.settingsPath); err != nil || string(b) != sample {
		t.Error("the settings file changed")
	}
}

func TestImportIsPickedWithoutSettings(t *testing.T) {
	a := newTestApp(t)
	picked := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(picked, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	posted := make(chan func())
	a.onMain = func(f func()) { posted <- f }
	apptest.AnswerOpen([]string{picked})
	a.openImport()
	(<-posted)()
	if p := a.edit.plan.Peek(); p == nil || len(p.Stocks) != 3 {
		t.Errorf("plan %+v", p)
	}
}

func TestAlerts(t *testing.T) {
	a := newTestApp(t)
	posted := make(chan func(), 8)
	a.onMain = func(f func()) { posted <- f }
	for _, code := range a.data.Stocks {
		a.abbrTried[code] = true // those lookups would be posted too
	}
	mygo.ClearNotifications()
	a.addRule("hk00700")
	a.edit.ruleValue.Set("400")
	a.saveRule()
	a.addRule("hk00700")
	a.edit.ruleValue.Set("400")
	a.saveRule()
	if a.edit.ruleNote.Peek() == nil || len(a.data.Alerts.Rules["hk00700"]) != 1 {
		t.Fatalf("rules %+v", a.data.Alerts)
	}
	round := func(price float64) {
		a.checkAlerts([]quote.Quote{{Code: "hk00700", Name: "腾讯控股", Price: price, Percent: 1.5, Decimals: 1, Source: quote.Tencent}})
	}
	cross := func() []mygo.NotificationOptions {
		t.Helper()
		a.judge = alert.Judge{}
		round(390)
		round(401)
		(<-posted)()
		return apptest.Notifications()
	}
	got := cross()
	if len(got) != 1 || got[0].Title != look.AppName || got[0].Body != "edge/txkg latency above threshold" || revealing(got[0].Body) {
		t.Fatalf("veiled: %+v", got)
	}
	a.data.Plain = true
	mygo.ClearNotifications()
	if got := cross(); len(got) != 1 || got[0].Title != "腾讯控股" || !strings.Contains(got[0].Body, "价格 涨到 400") {
		t.Errorf("plain: %+v", got)
	}
	a.toggleLook()
	if n := apptest.Notifications(); len(n) != 0 {
		t.Errorf("kept after veiling: %+v", n)
	}

	apptest.FailNotifications(mygo.ErrNotificationsDenied)
	defer apptest.FailNotifications(nil)
	cross()
	tt := ui.NewTester(a.mainView, 980, 600)
	if !a.muted.Peek() || !tt.HasText(look.Look{Veiled: true}.NotificationsOff()) {
		t.Errorf("denied: %q", tt.Texts())
	}

	// Switched off nothing is told, and nothing is owed once on again.
	a.data.Alerts.Off = true
	a.judge = alert.Judge{}
	round(390)
	round(401)
	a.data.Alerts.Off = false
	round(402)
	select {
	case <-posted:
		t.Error("told while off")
	default:
	}
}

func TestClickedNotificationSelects(t *testing.T) {
	a := newTestApp(t)
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		a.showNotified("hk00700/falsefalse400")
		if a.window == nil || a.edit.selected.Peek() != "hk00700" {
			t.Error("did not select it")
		}
		if a.window != nil {
			a.window.Close()
		}
	})
	<-done
}

func TestVeilingClearsWhatWasTyped(t *testing.T) {
	a := newTestApp(t)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	tt := ui.NewTester(a.mainView, 980, 600)
	a.edit.query.Set("贵州茅台")
	a.edit.matches.Set([]quote.Match{{Code: "sh600519", Name: "贵州茅台"}})
	a.edit.note.Set(func(look.Look) string { return "贵州茅台" })
	a.editHolding("sh600519")
	a.edit.quantity.Set("4321")
	a.edit.importing.Set(true)
	tt.Advance(time.Second)
	a.toggleLook()
	tt.Advance(time.Second)
	tt.Advance(time.Second)
	noneRevealing(t, "after veiling", tt.Texts())
	for _, text := range tt.Texts() {
		if strings.Contains(text, "4321") {
			t.Errorf("kept %q", text)
		}
	}
	if a.edit.query.Peek() != "" || a.edit.importing.Peek() || a.edit.holding.Peek() {
		t.Error("kept what was typed or picked")
	}
}

func TestImportSaysWhatItDrops(t *testing.T) {
	a := newTestApp(t)
	hold(a, "sh600519", 1, 1)
	hold(a, "hk00700", 1, 1)
	a.data.AddRule("hk00700", store.Rule{Target: 1})
	if err := os.WriteFile(a.settingsPath, []byte(`{"leek-fund.stocks": ["sh600519"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.mainView, 980, 600)
	a.openImport()
	tt.Advance(time.Second)
	for _, want := range []string{
		"Removes 1 capacity settings and 1 alert rules you have now.",
		"Service capacities: not found, kept for what stays listed", "Alert rules: not found, kept for what stays listed",
	} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
}

func TestFirstRunExplainsItself(t *testing.T) {
	dir := t.TempDir()
	data := store.Open(dir)
	a := newApp(quote.New(&http.Client{Transport: answer("")}, false, nil), data)
	a.onMain = func(func()) {}
	key, _ := ui.ParseKeyShortcut(lookKey) // ⌃⌥M, or Ctrl+Alt+M
	hint := "按 " + key.String() + " 伪装成服务监控，再按一次切回"
	a.openCode(a.data.MenuBar)
	tt := ui.NewTester(a.mainView, 980, 600)
	if !tt.HasText(hint) || !tt.HasText("伪装时叫 core/proxy") {
		t.Fatalf("first run: %q", tt.Texts())
	}
	a.openSettings()
	tt.Advance(time.Second)
	for _, want := range []string{"伪装对照", "A 股", "core", "最新价", "Latency", "新浪", "primary"} {
		if !tt.HasText(want) {
			t.Errorf("table: no %q in %q", want, tt.Texts())
		}
	}
	a.edit.settings.Set(false)
	tt.Advance(time.Second)
	tt.Click("知道了")
	if tt.HasText(hint) || store.Open(dir).Hint {
		t.Error("the hint comes back")
	}
	if again := store.Open(dir); !again.Plain || again.Broken != nil {
		t.Errorf("the choice is not kept: %+v", again.Data)
	}

	// Veiled shows none of it, with Option held too.
	a.data.Plain, a.data.Hint = false, true
	a.saved.Set(a.data.Clone())
	a.openSettings()
	tt.Advance(time.Second)
	for _, alt := range []ui.Modifiers{0, ui.Alt} {
		tt.HoldModifiers(alt)
		tt.Frame()
		for _, text := range tt.Texts() {
			if strings.Contains(text, "伪装时") || strings.Contains(text, "伪装对照") || strings.Contains(text, "伪装成") {
				t.Errorf("held %v, veiled shows %q", alt, text)
			}
		}
	}
}

// A data file from before keeps the look it had.
func TestAnExistingFileKeepsItsLook(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"version":3,"stocks":["sh600000"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := store.Open(dir); s.Plain || s.Hint || s.Broken != nil {
		t.Errorf("%+v %v", s.Data, s.Broken)
	}
}

func TestHiddenNotifiesVeiled(t *testing.T) {
	a := newTestApp(t)
	posted := make(chan func(), 1)
	a.onMain = func(f func()) { posted <- f }
	a.data.Plain, a.hidden = true, true
	mygo.ClearNotifications()
	a.data.AddRule("hk00700", store.Rule{Target: 400})
	for _, price := range []float64{390, 401} {
		a.checkAlerts([]quote.Quote{{Code: "hk00700", Name: "腾讯控股", Price: price, Source: quote.Tencent}})
	}
	(<-posted)()
	if got := apptest.Notifications(); len(got) != 1 || got[0].Title != look.AppName || revealing(got[0].Body) {
		t.Errorf("hidden in the plain look: %+v", got)
	}
}

func TestSwitchingEndsTheHint(t *testing.T) {
	a := newApp(quote.New(&http.Client{Transport: answer("")}, false, nil), store.Open(t.TempDir()))
	a.onMain = func(func()) {}
	if !a.data.Hint {
		t.Fatal("a first run has no hint")
	}
	a.toggleLook()
	if a.data.Hint {
		t.Error("the hint stays")
	}
}

func TestAnUnreadableBackupIsNamed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.json.bak"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newApp(quote.New(&http.Client{Transport: answer("")}, false, nil), store.Open(dir))
	tt := ui.NewTester(a.mainView, 980, 600)
	want := "the copy cannot be read either; move or repair, then reopen: " + a.data.Backup()
	if !tt.HasText(want) || tt.HasText("Use previous copy") {
		t.Errorf("texts %q", tt.Texts())
	}
	data := filepath.Join(dir, "data.json")
	if err := os.WriteFile(data, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a = newApp(a.quotes, store.Open(dir))
	if tt = ui.NewTester(a.mainView, 980, 600); !tt.HasText("the copy cannot be read either; move or repair, then reopen: " + data + " + " + a.data.Backup()) {
		t.Errorf("both damaged: %q", tt.Texts())
	}
	// A file that only cannot be opened says nothing against its copy.
	if runtime.GOOS == "windows" {
		return // where no mode keeps a file from being read
	}
	if err := os.WriteFile(filepath.Join(dir, "data.json.bak"), []byte(`{"version":4}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(data, 0); err != nil {
		t.Fatal(err)
	}
	a = newApp(a.quotes, store.Open(dir))
	if tt = ui.NewTester(a.mainView, 980, 600); !errors.Is(a.data.Broken, store.ErrUnreadable) || tt.HasText("move or repair") ||
		!tt.HasText("previous copy: "+a.data.Backup()) {
		t.Errorf("unreadable: %v %q", a.data.Broken, tt.Texts())
	}
}

func TestTrayAwayFromMacOS(t *testing.T) {
	defer func(mac bool) { look.Mac = mac }(look.Mac)
	look.Mac = false
	a := newTestApp(t)
	if got := a.tip(); got != a.title() || revealing(got) {
		t.Errorf("tip %q", got)
	}
	a.hidden = true
	if got := a.tip(); got != look.AppName {
		t.Errorf("hidden tip %q", got)
	}
	if got := (look.Look{}).Words().Pin; got != "放托盘" {
		t.Errorf("pin %q", got)
	}
}

func TestOptionShowsWhatIsReal(t *testing.T) {
	defer func(mac bool) { look.Mac = mac }(look.Mac)
	look.Mac = true
	a := newTestApp(t)
	for name, tt := range map[string]*ui.Tester{
		"main":  ui.NewTester(a.mainView, 980, 600),
		"panel": ui.NewTester(a.panelView, panelWidth, panelHeight),
	} {
		real := func() bool { tt.Frame(); return tt.HasText("贵州茅台股票基金") }
		if real() {
			t.Fatalf("%s starts out unveiled", name)
		}
		tt.HoldModifiers(ui.Alt)
		if !real() || redOrGreen(tt.Image()) == 0 {
			t.Errorf("%s: Option shows %q", name, tt.Texts())
		}
		tt.SetFocused(false)
		if real() {
			t.Errorf("%s stays unveiled without the keyboard", name)
		}
		tt.SetFocused(true)
		tt.HoldModifiers(0)
		if real() {
			t.Errorf("%s stays unveiled after Option", name)
		}
	}
}

func TestEditing(t *testing.T) {
	a := newTestApp(t)
	at := time.Now()
	a.now = func() time.Time { at = at.Add(time.Second); return at } // no button is pressed as a row opens
	tt := ui.NewTester(a.mainView, 980, 600)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
	}

	// A late answer to an earlier query is dropped.
	a.edit.query.Set("maotai")
	a.searchChanged()
	early := a.edit.seq
	a.edit.query.Set("wuliangye")
	a.searchChanged()
	a.searched(a.edit.seq, []quote.Match{{Code: "sz000858", Name: "五粮液", Abbr: "wly"}}, nil)
	a.searched(early, []quote.Match{{Code: "sh600000", Name: "浦发银行"}}, nil)
	tt.Frame()
	if !tt.HasText("core/wly") || tt.HasText("core/600000") {
		t.Fatalf("search shows %q", tt.Texts())
	}
	click("Add")
	if !slices.Contains(a.data.Stocks, "sz000858") || a.data.Aliases["sz000858"] != "wly" || a.edit.query.Peek() != "" {
		t.Fatalf("not added: %v %v", a.data.Stocks, a.data.Aliases)
	}
	a.addStock(quote.Match{Code: "sz000858"})
	tt.Frame()
	if !tt.HasText("already listed") {
		t.Errorf("no word of the duplicate: %q", tt.Texts())
	}

	tt.Key(ui.Cmd, ui.KeyF)
	if !tt.Focused("Add service…") {
		t.Error("Cmd+F does not focus the search")
	}

	// A question asked while Option is down is veiled once it is up.
	tt.HoldModifiers(ui.Alt)
	a.remove("all", "sh000001")
	tt.Advance(time.Second)
	tt.HoldModifiers(0)
	tt.Advance(time.Second)
	if !tt.HasText("Remove core/cache?") {
		t.Errorf("the question reads %q", tt.Texts())
	}
	click("Cancel")

	// The arrows move the mark, and Enter opens what is marked.
	a.closeDetail()
	click("core/gzmt")
	tt.Key(0, ui.KeyDown)
	if got := a.edit.selected.Peek(); got != "sh000001" || a.edit.opened.Peek() != "sh600519" {
		t.Errorf("selected %q, open %q", got, a.edit.opened.Peek())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if got := a.edit.opened.Peek(); got != "sh000001" {
		t.Errorf("open %q", got)
	}
	click("Rename")
	a.edit.name.Set("index")
	click("Save")
	if a.data.Aliases["sh000001"] != "index" || !tt.HasText("core/index") {
		t.Errorf("aliases %v", a.data.Aliases)
	}

	// Deleting what the menu bar shows asks first, and moves it on.
	click("core/gzmt")
	click("Remove")
	if !slices.Contains(a.data.Stocks, "sh600519") {
		t.Fatal("removed without asking")
	}
	click("Confirm")
	if slices.Contains(a.data.Stocks, "sh600519") || a.data.MenuBar != "sh000001" {
		t.Errorf("menu bar %q, stocks %v", a.data.MenuBar, a.data.Stocks)
	}

	// Funds go to a chosen group.
	a.edit.matches.Set([]quote.Match{{Code: "000001", Name: "华夏成长", Fund: true}})
	tt.Frame()
	click("Add to batch-2")
	if got := a.data.FundGroups[1].Codes; !slices.Equal(got, []string{"000001"}) {
		t.Errorf("groups %+v", a.data.FundGroups)
	}
}

func TestReorderingAFilteredView(t *testing.T) {
	a := newTestApp(t)
	a.data.Sort = "hand" // only the order by hand is moved
	stocks := func() []string { return a.data.Stocks }
	// The mainland ones are first, second and fifth.
	a.move("a", []int{2}, 0)
	want := []string{"sz000001", "sh600519", "hk00700", "usr_aapl", "sh000001", "nf_IF0", "hf_CL"}
	if !slices.Equal(stocks(), want) {
		t.Errorf("after moving in core: %v", stocks())
	}
	// Among all services a fund cannot go among the stocks.
	a.move("all", []int{7}, 0)
	if !slices.Equal(stocks(), want) || len(a.data.FundGroups[0].Codes) != 1 {
		t.Errorf("after moving a fund across: %v", stocks())
	}
	// A stock dragged among the funds stops at the last of the stocks.
	a.move("all", []int{0}, 8)
	across := []string{"sh600519", "hk00700", "usr_aapl", "sh000001", "nf_IF0", "hf_CL", "sz000001"}
	if !slices.Equal(stocks(), across) || len(a.data.FundGroups[0].Codes) != 1 {
		t.Errorf("after moving a stock across: %v", stocks())
	}
	a.move("all", []int{6}, 0)

	// The same by dragging.
	a.edit.filter.Set("a")
	tt := ui.NewTester(a.mainView, 980, 600)
	upper, ok2 := tt.Find("core/search")
	lower, ok3 := tt.Find("core/gzmt")
	if !ok2 || !ok3 {
		t.Fatalf("rows: %q", tt.Texts())
	}
	tt.Drag(ui.Point{X: lower.X + 5, Y: lower.Y + 5}, ui.Point{X: upper.X + 5, Y: upper.Y - 8})
	if got := stocks(); got[0] != "sh600519" || got[1] != "sz000001" || got[2] != "hk00700" {
		t.Errorf("after dragging: %v", got)
	}
}

func TestFailedSeriesKeepsTheLast(t *testing.T) {
	a := newTestApp(t)
	now := time.Date(2026, 12, 24, 0, 50, 0, 0, time.UTC) // 8:50 in China
	got := func(date string, err error, at time.Time) {
		a.gotSeries("sh600519", quote.Series{Date: date, Times: []string{"1500", "1501", "1502"}, Prices: []float64{1, 2, 3}}, err, at)
	}
	// Outside US hours there is one price: not the day's series yet.
	night := time.Date(2026, 12, 24, 5, 10, 0, 0, time.UTC) // 0:10 in New York
	got("", quote.ErrNoSeries, now)
	if len(a.series.Peek()["sh600519"].Prices) != 2 {
		t.Error("lost the series")
	}
	a.minutes.Codes = map[string]fetched{}
	a.gotSeries("usr_aapl", quote.Series{}, quote.ErrNoSeries, night)
	open := night.Add(9*time.Hour + 30*time.Minute) // 9:40
	polled := a.prices.Peek()
	aapl := polled["usr_aapl"]
	aapl.Time = open
	polled["usr_aapl"] = aapl
	a.prices.Set(polled)
	if a.seriesDue("usr_aapl", night.Add(time.Hour)) || !a.seriesDue("usr_aapl", open) {
		t.Error("one more try, once open")
	}
	a.gotSeries("usr_aapl", quote.Series{Date: "20261224", Prices: []float64{1, 2}, Times: []string{"0930", "0931"}}, nil, open)
	if a.seriesDue("usr_aapl", open.Add(time.Hour)) {
		t.Error("asked again after the day's series came")
	}
	a.minutes.Codes = map[string]fetched{}
	if !a.seriesDue("sh600519", now) {
		t.Fatal("not due at first")
	}
	// Before the open the series is the day before's: one more try, once
	// the market has opened and traded.
	got("20261223", nil, now)
	today := a.prices.Peek()
	q := today["sh600519"]
	q.Time = now.Add(2 * time.Hour)
	today["sh600519"] = q
	a.prices.Set(today)
	for after, want := range map[time.Duration]bool{5 * time.Minute: false, 30 * time.Minute: false, 45 * time.Minute: true, 24 * time.Hour: false} {
		if due := a.seriesDue("sh600519", now.Add(after)); due != want {
			t.Errorf("%v later: due %v", after, due)
		}
	}
	got("20261224", nil, now.Add(45*time.Minute))
	if a.seriesDue("sh600519", now.Add(5*time.Hour)) {
		t.Error("asked again after the day's series came")
	}
	// Twice a day at most, however they ended.
	a.minutes.Codes = map[string]fetched{}
	got("", errors.New("timeout"), now)
	got("", errors.New("timeout"), now.Add(time.Hour))
	if a.seriesDue("sh600519", now.Add(3*time.Hour)) {
		t.Error("a third try")
	}
	// A request not sent is no try, and a block is waited out.
	a.minutes.Codes = map[string]fetched{}
	got("", quote.ErrHeld, now)
	if len(a.minutes.Codes) != 0 {
		t.Error("counted what was not sent")
	}
	got("", quote.ErrBlocked, now)
	if a.seriesDue("sz000001", now.Add(29*time.Minute)) || !a.seriesDue("sz000001", now.Add(31*time.Minute)) {
		t.Error("a block is not waited out")
	}
	// Points polled since are kept on the way out.
	polledOn := maps.Clone(a.series.Peek())
	polledOn["sh600519"] = quote.Series{Date: "20261224", Times: []string{"0930", "0931", "0932", "0933"}, Prices: []float64{1, 2, 3, 4}}
	a.series.Set(polledOn)
	a.keepMinutes()
	if kept := newApp(a.quotes, store.Open(a.data.Dir())); len(kept.series.Peek()["sh600519"].Prices) != 4 {
		t.Error("lost what was polled")
	}
	// All of it outlives the run.
	again := newApp(a.quotes, store.Open(a.data.Dir()))
	if !again.minutes.Until.Equal(now.Add(blockedWait)) || again.minutes.Codes["sh600519"].Tries != 1 || len(again.series.Peek()["sh600519"].Prices) == 0 {
		t.Errorf("after a restart: %+v", again.minutes)
	}
}

func TestDamagedFileListsNothingUntilRestored(t *testing.T) {
	dir := t.TempDir()
	good := store.Open(dir)
	good.Stocks = []string{"sh600000"}
	for range 2 { // the second leaves a backup
		if err := good.Save(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newApp(quote.New(&http.Client{Transport: answer("")}, false, nil), store.Open(dir))
	a.onMain = func(func()) {}
	a.addStock(quote.Match{Code: "sh600519", Name: "x"})
	a.addFund(0, "110022")
	if codes := a.data.Codes(); len(codes) != 0 {
		t.Fatalf("listed %v", codes)
	}
	tt := ui.NewTester(a.mainView, 980, 600)
	for _, text := range tt.Texts() {
		if forbidden.MatchString(text) {
			t.Errorf("veiled: %q", text)
		}
	}
	if !tt.HasText("previous copy: " + good.Backup()) {
		t.Fatalf("texts: %q", tt.Texts())
	}
	tt.Click("Use previous copy")
	if a.data.Broken != nil || !slices.Equal(a.data.Stocks, []string{"sh600000"}) || tt.HasText("Use previous copy") {
		t.Errorf("restore: %v %v", a.data.Broken, a.data.Stocks)
	}
	kept, err := filepath.Glob(filepath.Join(dir, "data.json.damaged-*"))
	if err != nil || len(kept) != 1 {
		t.Errorf("the damaged file is kept: %v %v", kept, err)
	}
}

func TestFuturesAreCheckedBeforeAdding(t *testing.T) {
	a := newTestApp(t)
	a.checked(a.edit.seq, quote.Match{Code: "nf_ZZ9"}, false)
	if slices.Contains(a.data.Stocks, "nf_ZZ9") || a.edit.note.Peek() == nil {
		t.Error("added without an answer")
	}
	a.checked(a.edit.seq, quote.Match{Code: "nf_AU0"}, true)
	if !slices.Contains(a.data.Stocks, "nf_AU0") {
		t.Error("not added")
	}
}

func TestAbbreviationsAreLookedUp(t *testing.T) {
	a := newTestApp(t)
	// The search answers the same whatever is asked, so only one is known.
	a.quotes = quote.New(&http.Client{Transport: answer(`v_hint="sh~000001~x~szzs~ZS"`)}, false, nil)
	posted := make(chan func())
	a.onMain = func(f func()) { posted <- f }
	a.backfill()
	for range 2 { // sh000001 and sz000001 lack one
		(<-posted)()
	}
	if a.data.Aliases["sh000001"] != "szzs" || a.data.Aliases["sz000001"] != "search" || a.data.Aliases["sh600519"] != "gzmt" {
		t.Errorf("aliases %v", a.data.Aliases)
	}
	if store.Open(t.TempDir()).Aliases != nil {
		t.Error("a fresh store has none")
	}
}

func TestHidingBringsBackWhatWasOpen(t *testing.T) {
	a, on, _ := running(t, func() *app { return newTestApp(t) })
	on(func() {
		a.open()
		a.togglePanel()
	})
	if !mygo.GlobalShortcut.IsRegistered(hideKey) || !mygo.GlobalShortcut.IsRegistered(lookKey) {
		t.Fatal("shortcuts not registered")
	}
	on(a.toggleHidden)
	on(func() {
		if a.panel != nil || a.window.IsVisible() || a.title() != "" {
			t.Errorf("hidden: panel %v, window visible %v, title %q", a.panel, a.window.IsVisible(), a.title())
		}
	})
	on(a.toggleHidden)
	on(func() {
		if a.panel == nil || !a.window.IsVisible() || a.title() == "" {
			t.Errorf("back: panel %v, window %v, title %q", a.panel, a.window, a.title())
		}
	})
	// Only what was open comes back.
	on(func() { a.panel.Close() })
	on(a.toggleHidden)
	on(a.toggleHidden)
	on(func() {
		if a.panel != nil {
			t.Error("a panel that was closed came back")
		}
		a.window.Close()
	})

	on(a.toggleLook)
	on(func() {
		if !a.data.Plain || !strings.Contains(a.title(), "▲") && !strings.Contains(a.title(), "--") {
			t.Errorf("plain title %q", a.title())
		}
	})
}

// With a series of an earlier day to show, the first request of a day waits
// for the open and a quote of that day.
func TestTheFirstRequestWaitsForTheOpen(t *testing.T) {
	a := newTestApp(t)
	at := func(day, hour, minute int) time.Time { // in China
		return time.Date(2026, 12, day, hour-8, minute, 0, 0, time.UTC)
	}
	due := func(when time.Time, traded time.Time) bool {
		prices := maps.Clone(a.prices.Peek())
		q := prices["sh600519"]
		q.Time = traded
		prices["sh600519"] = q
		a.prices.Set(prices)
		return a.seriesDue("sh600519", when)
	}
	a.minutes.Codes = map[string]fetched{}
	a.minutes.Series = map[string]quote.Series{}
	if !due(at(25, 0, 5), at(24, 15, 0)) {
		t.Error("nothing to show, and not asked for")
	}
	a.minutes.Series["sh600519"] = quote.Series{Date: "20261224", Prices: []float64{1, 2}}
	a.minutes.Codes["sh600519"] = fetched{Day: "20261224", Done: true, Tries: 1}
	for _, c := range []struct {
		when, traded time.Time
		want         bool
	}{
		{at(25, 0, 5), at(24, 15, 0), false},
		{at(25, 9, 40), at(24, 15, 0), false}, // a holiday
		{at(25, 9, 20), at(25, 9, 20), false}, // before the open
		{at(25, 9, 31), at(25, 9, 31), true},
	} {
		if got := due(c.when, c.traded); got != c.want {
			t.Errorf("at %v, traded %v: due %v", c.when, c.traded, got)
		}
	}
}

func TestPlacingKeepsThePanelOnADisplay(t *testing.T) {
	laptop, external := mygo.Rectangle{X: 0, Y: 30, Width: 1512, Height: 950}, mygo.Rectangle{X: -2560, Y: -458, Width: 2560, Height: 1440}
	box := func(x, y int) mygo.Rectangle { return mygo.Rectangle{X: x, Y: y, Width: 220, Height: 200} }
	both := []mygo.Rectangle{laptop, external}
	for name, c := range map[string]struct {
		at, want mygo.Rectangle
		areas    []mygo.Rectangle
	}{
		"inside":           {box(100, 100), box(100, 100), both},
		"on the other":     {box(-900, -200), box(-900, -200), both},
		"unplugged":        {box(-900, -200), box(0, 30), []mygo.Rectangle{laptop}},
		"over an edge":     {box(1400, 900), box(1292, 780), both},
		"far from all":     {box(5000, 5000), box(1292, 780), both},
		"no display known": {box(5000, 5000), box(5000, 5000), nil},
	} {
		if got := placeFloat(c.at, c.areas); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// running builds an app and starts it on the fake desktop, all on the main
// thread, where what other apps left to be done runs too. on runs there; stop
// ends the app, as the end of the test does, after which nothing it asked for
// or set a timer for touches it.
func running(t *testing.T, build func() *app) (a *app, on func(func()), stop func()) {
	on = mygo.RunOnMain
	stopped := false // of the main thread
	on(func() {
		a = build()
		a.onMain = func(f func()) {
			mygo.RunOnMain(func() {
				if !stopped {
					f()
				}
			})
		}
		a.ready()
	})
	stop = func() {
		on(func() {
			if stopped {
				return
			}
			stopped = true
			a.closeFloat()
			if a.panel != nil {
				a.panel.Close()
			}
			if a.window != nil {
				a.window.Close()
			}
			a.timer.Stop()
			mygo.GlobalShortcut.UnregisterAll()
			a.tray.Destroy()
		})
		on(func() {}) // behind what closing them queued
	}
	t.Cleanup(stop)
	return a, on, stop
}

func TestCallingUpAndHiding(t *testing.T) {
	a, on, _ := running(t, func() *app { return newTestApp(t) })
	check := func(step string, panel, float, window, hidden bool) {
		t.Helper()
		on(func() {
			t.Helper()
			seen := a.window != nil && a.window.IsVisible()
			if (a.panel != nil) != panel || (a.float != nil) != float || seen != window || a.hidden != hidden {
				t.Errorf("%s: panel %v, float %v, window %v, hidden %v", step, a.panel != nil, a.float != nil, seen, a.hidden)
			}
			if a.hidden && a.title() != "" {
				t.Errorf("%s: title %q", step, a.title())
			}
		})
	}
	if !mygo.GlobalShortcut.IsRegistered(showKey) {
		t.Fatal("no shortcut to call it up")
	}
	on(a.summon)
	check("unpinned", true, false, false, false)
	on(a.summon)
	check("again", false, false, false, false)
	on(func() { a.setPinned(true, false) })
	check("pinned", false, true, false, false)
	on(a.summon)
	check("put away", false, false, false, false)
	on(a.summon)
	on(a.open)
	check("called up", false, true, true, false)
	on(a.toggleHidden)
	check("hidden", false, false, false, true)
	on(a.toggleHidden)
	check("as it was", false, true, true, false)
	on(a.toggleHidden)
	on(a.summon)
	check("from hidden, without the window", false, true, false, false)
	on(func() { a.setPinned(false, true) })
	check("unpinned by its pin", true, false, false, false)
	on(func() { a.window.Close() })
}

// Only a pinned panel that was on screen comes back with the app, and nothing
// does after everything was hidden.
func TestWhatARestartBringsBack(t *testing.T) {
	for name, c := range map[string]struct {
		leave         func(a *app)
		float, hidden bool
	}{
		"left up":   {func(a *app) {}, true, false},
		"put away":  {(*app).summon, false, false},
		"hidden":    {(*app).toggleHidden, false, true},
		"unpinned":  {func(a *app) { a.setPinned(false, false) }, false, false},
		"called up": {func(a *app) { a.toggleHidden(); a.summon() }, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, on, stop := running(t, func() *app { return newTestApp(t) })
			on(func() { a.setPinned(true, false); c.leave(a); a.keepFloat() })
			stop()
			again, after, _ := running(t, func() *app { return newApp(a.quotes, store.Open(a.data.Dir())) })
			after(func() {
				if (again.float != nil) != c.float || again.hidden != c.hidden {
					t.Errorf("float %v, hidden %v", again.float != nil, again.hidden)
				}
			})
			if name != "hidden" {
				return
			}
			after(again.toggleHidden)
			after(func() {
				if again.float == nil {
					t.Error("the hide shortcut does not bring the panel back")
				}
			})
		})
	}
}

func TestTheFloatingPanel(t *testing.T) {
	a := newTestApp(t)
	hold(a, "sh600519", 4321, 987.65)
	tt := ui.NewTester(a.floatView, floatWidth, float32(floatHeight(len(a.data.Codes()))))
	check := func() {
		t.Helper()
		tt.Frame()
		noneRevealing(t, "floating panel", tt.Texts())
		for _, text := range tt.Texts() {
			if strings.Contains(text, "1,531") || strings.Contains(text, "4,321") || strings.Contains(text, "987") {
				t.Errorf("shows %q", text)
			}
		}
		if n := redOrGreen(tt.Image()); n > 0 {
			t.Errorf("%d red or green pixels", n)
		}
	}
	check()
	if !tt.HasText("core/gzmt") || !tt.HasText("+0.31%") {
		t.Errorf("rows: %q", tt.Texts())
	}
	tt.HoldModifiers(ui.Alt) // it has no peek
	check()
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	tt.Frame()
	if !tt.HasText("1,531.44") || redOrGreen(tt.Image()) == 0 {
		t.Errorf("plain: %q", tt.Texts())
	}
}

func TestThemesAreReadable(t *testing.T) {
	light := func(hex string) float64 {
		c := style.Hex(hex)
		part := func(v uint8) float64 {
			f := float64(v) / 255
			if f <= .04045 {
				return f / 12.92
			}
			return math.Pow((f+.055)/1.055, 2.4)
		}
		return .2126*part(c.R) + .7152*part(c.G) + .0722*part(c.B)
	}
	check := func(name, text, on string) {
		a, b := light(text), light(on)
		if ratio := (max(a, b) + .05) / (min(a, b) + .05); ratio < 4.5 {
			t.Errorf("%s: %s on %s is %.2f", name, text, on, ratio)
		}
	}
	for _, name := range themeNames {
		for i, p := range palettes[name] {
			where := name + []string{" light", " dark"}[i]
			for _, text := range []string{p.ink, p.ink2, p.acc, p.up, p.down} {
				for _, on := range []string{p.win, p.side, p.sel} {
					check(where, text, on)
				}
			}
			check(where+", on the accent", p.win, p.acc)
			if i == 1 {
				check(where+", segment taken", p.ink, p.on)
			}
		}
	}
}

func TestNoPeekAwayFromMacOS(t *testing.T) {
	defer func(mac bool) { look.Mac = mac }(look.Mac)
	look.Mac = false
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 600)
	tt.HoldModifiers(ui.Alt)
	tt.Frame()
	noneRevealing(t, "with Alt held", tt.Texts())
}

// The theme and light or dark take effect before Done.
func TestAThemeTakesEffectAtOnce(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 800)
	a.openSettings()
	tt.Advance(time.Second)
	for _, choice := range []string{"Graphite", "Dark"} {
		if err := tt.Click(choice); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	if kept := store.Open(a.data.Dir()); kept.Theme != "graphite" || kept.Mode != "dark" {
		t.Errorf("kept %+v", kept.Data)
	}
	a.data.Mode = ""
	a.applyMode()
}

// So do the panel, its opacity and opening at login.
func TestThePanelSettingsTakeEffectAtOnce(t *testing.T) {
	a := newTestApp(t)
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		a.setPinned(true, false)
		a.setFade(0)
		a.write() // what the pause after a drag does
		a.edit.atLogin.Set(true)
		a.setOpenAtLogin()
		if a.float == nil || a.opacity() != 1 || !mygo.App.OpenAtLogin() || !a.edit.atLogin.Peek() {
			t.Error("not in effect")
		}
		a.edit.atLogin.Set(false)
		a.setOpenAtLogin()
		a.closeFloat()
	})
	<-done
	if kept := store.Open(a.data.Dir()); !kept.Pinned || kept.Faded() != 0 {
		t.Errorf("kept %+v", kept.Data)
	}
}

// The question is that of what was asked about, whatever else was drawn.
func TestAQuestionReadsAsAsked(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 600)
	for _, code := range []string{"sh000001", "hk00700"} {
		a.remove("all", code)
		tt.Advance(time.Second)
		want := "Remove " + look.Alias(code, a.data.Aliases[code]) + "?"
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
		a.edit.asking.Set(false)
		tt.Advance(time.Second)
	}
}

// Veiled has no color of a rise or a fall in any theme, light or dark, and
// the plain look has both.
func TestNoRiseOrFallColorsInAnyTheme(t *testing.T) {
	a := newTestApp(t)
	for _, name := range themeNames {
		for i, dark := range []bool{false, true} {
			for _, plain := range []bool{false, true} {
				a.data.Theme, a.data.Plain = name, plain
				a.saved.Set(a.data.Clone())
				for where, tt := range map[string]*ui.Tester{
					"main":  ui.NewTester(a.mainView, 980, 600),
					"panel": ui.NewTester(a.panelView, panelWidth, panelHeight),
					"float": ui.NewTester(a.floatView, floatWidth, float32(floatHeight(len(a.data.Codes())))),
				} {
					tt.SetDark(dark)
					tt.Frame()
					if n := colorsOf(tt.Image(), palettes[name][i]); (n > 0) != plain {
						t.Errorf("%s dark %v plain %v, %s: %d pixels", name, dark, plain, where, n)
					}
				}
			}
		}
	}
}

// feed gives a test app a new version to find, and the main thread's work to run.
func feed(a *app, version string, fail *error) (run func()) {
	posted := make(chan func(), 64)
	a.onMain = func(f func()) { posted <- f }
	a.updating.find = func(context.Context) (*found, error) {
		if *fail != nil {
			return nil, *fail
		}
		return &found{version, func(_ context.Context, progress func(int64, int64)) error {
			progress(42, 100)
			return nil
		}}, nil
	}
	return func() {
		t := time.After(time.Second)
		for {
			select {
			case f := <-posted:
				f()
			case <-time.After(50 * time.Millisecond):
				return
			case <-t:
				return
			}
		}
	}
}

// The sidebar draws the line again only when the update moves on, so what it
// drew while everything was hidden has to be right afterwards too.
func TestTheUpdateLineOutlastsHiding(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 600)
	a.hidden = true
	a.upd.Set(updateView{State: updates.Available, Version: "9.0.0"})
	tt.Texts()
	a.hidden = false
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "Update to 9.0.0") {
		t.Error("no update line after unhiding")
	}
}

func TestUpdatingAndRestarting(t *testing.T) {
	a := newTestApp(t)
	for _, code := range a.data.Stocks {
		a.abbrTried[code] = true
	}
	fail := errors.New("Get https://github.com/x: no network")
	run := feed(a, "9.0.0", &fail)
	restarted := 0
	a.updating.relaunch = func() { restarted++ }
	state := func() updates.State { return a.upd.Peek().State }
	menu := func() string {
		label, _ := a.updateAction(a.look())
		return label
	}

	a.checkUpdate(false) // in the background nothing is said of a failure
	run()
	if state() != updates.Idle || menu() != "" {
		t.Errorf("after a silent failure: %v %q", state(), menu())
	}
	a.checkUpdate(true)
	run()
	if state() != updates.CheckFailed {
		t.Errorf("asked for, and failed: %v", state())
	}

	fail = nil
	a.checkUpdate(true)
	run()
	if state() != updates.Available || menu() != "Update to 9.0.0" {
		t.Fatalf("found: %v %q", state(), menu())
	}
	a.download()
	run()
	if state() != updates.Ready || a.updating.record.Installing != "9.0.0" || menu() != "Restart to update" {
		t.Fatalf("installed: %v %+v", state(), a.updating.record)
	}
	a.updating.started = time.Time{}
	a.checkDue(time.Now().Add(48 * time.Hour))
	a.checkUpdate(true)
	if a.updating.checking || state() != updates.Ready {
		t.Error("looks again while waiting for the restart")
	}

	// The window a blocked restart opens is drawn on the main thread.
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		a.edit.holding.Set(true)
		a.restart()
		a.edit.holding.Set(false)
		a.openSettings()
		a.edit.appearance.Set(1) // chosen and not yet taken
		a.restart()
		if restarted != 0 {
			t.Error("restarted over what was being filled in")
		}
		a.edit.appearance.Set(0)
		a.restart()
		if restarted != 1 {
			t.Errorf("restarted %d times", restarted)
		}
		if a.window != nil {
			a.window.Close()
		}
	})
	<-done
}

// Off, nothing is asked; a start tells what became of the last update.
func TestWhatAStartKnowsOfUpdating(t *testing.T) {
	a := newTestApp(t)
	asked := false
	a.updating.find = func(context.Context) (*found, error) { asked = true; return nil, nil }
	a.data.NoUpdateCheck = true
	a.checkDue(time.Now())
	if asked || a.updating.checking {
		t.Error("asked though turned off")
	}
	a.updating.record = updates.Record{Installing: "9.0.0"}
	a.keepRecord()
	a.resumeUpdates(updates.Fine, "0.0.2", "")
	if v := a.upd.Peek(); v.State != updates.UpdateFailed || v.Version != "9.0.0" || a.updating.record.Installing != "" {
		t.Errorf("not applied: %+v", v)
	}
	a.resumeUpdates(updates.Fine, "0.0.2", "9.0.0")
	if v := a.upd.Peek(); v.State != updates.Undone || v.Version != "9.0.0" {
		t.Errorf("rolled back: %+v", v)
	}
}

func TestRestoringMovesThePanelWithTheData(t *testing.T) {
	a := newTestApp(t)
	done := make(chan struct{})
	fade := 0
	mygo.RunOnMain(func() {
		defer close(done)
		a.setPinned(true, false)
		a.data.Pinned = false
		a.applyFloat()
		if a.float != nil {
			t.Error("the panel stays up over data that has none")
		}
		a.data.Pinned, a.data.Fade = true, &fade
		a.applyFloat()
		if a.float == nil || a.opacity() != 1 {
			t.Error("the panel does not come with the data")
		}
		a.openSettings()
		a.setPinned(false, false) // as the pin of the panel does, without a tray
		if a.edit.pinned.Peek() {
			t.Error("the switch still says pinned")
		}
	})
	<-done
}

// A version taken back is no longer offered, and after a failed install one
// press looks again and installs what there is now.
func TestAnUpdateTakenBackIsDropped(t *testing.T) {
	a := newTestApp(t)
	var fail error
	run := feed(a, "9.0.0", &fail)
	offered, asked, installs := "9.0.0", 0, []string{}
	a.updating.find = func(context.Context) (*found, error) {
		asked++
		v := offered
		if v == "" {
			return nil, nil
		}
		return &found{v, func(context.Context, func(int64, int64)) error {
			installs = append(installs, v)
			if v == "9.0.0" {
				return errors.New("gone")
			}
			return nil
		}}, nil
	}
	a.checkUpdate(false)
	run()
	offered = ""
	a.checkUpdate(false)
	run()
	if s := a.upd.Peek().State; s != updates.Idle || a.updating.next != nil {
		t.Errorf("taken back: %v, kept %v", s, a.updating.next != nil)
	}
	offered = "9.0.0"
	a.checkUpdate(false)
	run()
	a.download()
	run()
	offered, asked = "9.0.1", 0
	a.download() // Retry
	run()
	if v := a.upd.Peek(); v.State != updates.Ready || asked != 1 || strings.Join(installs, " ") != "9.0.0 9.0.1" {
		t.Errorf("retried: %+v, asked %d, installed %v", v, asked, installs)
	}
}

// An opacity not yet written goes out before a quit or a restart, and a
// restart waits for what cannot be written.
func TestNothingUnwrittenIsLostToARestart(t *testing.T) {
	a := newTestApp(t)
	a.onMain = func(func()) {} // the pause after a drag never ends
	restarted := 0
	a.updating.relaunch = func() { restarted++ }
	a.upd.Set(updateView{State: updates.Ready, Version: "9.0.0"})
	onDisk := func() int { return store.Open(a.data.Dir()).Faded() }

	a.setFade(40)
	a.quit()
	if onDisk() != 40 {
		t.Errorf("after quitting: %d", onDisk())
	}

	done := make(chan struct{})
	mygo.RunOnMain(func() { // a blocked restart draws the window
		defer close(done)
		bak := filepath.Join(a.data.Dir(), "data.json.bak")
		os.Remove(bak)
		if err := os.MkdirAll(filepath.Join(bak, "in-the-way"), 0o700); err != nil {
			t.Error(err)
		}
		a.setFade(50)
		a.restart()
		if restarted != 0 || a.problem.Peek() == nil {
			t.Errorf("restarted %d times over an unwritten change", restarted)
		}
		os.RemoveAll(bak)
		a.restart()
		if restarted != 1 || onDisk() != 50 {
			t.Errorf("restarted %d times, on disk %d", restarted, onDisk())
		}
		if a.window != nil {
			a.window.Close()
		}
	})
	<-done
}

// A key chosen for hiding before there was a panel goes on hiding.
func TestHidingWinsAContestedKey(t *testing.T) {
	defer func(was func(string, func()) error) { registerKey = was }(registerKey)
	taken := map[string]func(){}
	registerKey = func(key string, fn func()) error {
		if taken[key] != nil {
			return errors.New("taken")
		}
		taken[key] = fn
		return nil
	}
	a := newTestApp(t)
	a.data.HideKey = showKey
	a.registerShortcuts()
	taken[showKey]()
	if !a.hidden {
		t.Error("the key no longer hides")
	}
}

func TestNoRestartUnderAFileDialog(t *testing.T) {
	a := newTestApp(t)
	restarted := 0
	a.updating.relaunch = func() { restarted++ }
	a.upd.Set(updateView{State: updates.Ready, Version: "9.0.0"})
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		defer close(done)
		a.picking = true
		a.restart()
		if a.window != nil {
			a.window.Close()
		}
	})
	<-done
	if restarted != 0 {
		t.Error("restarted")
	}
}

// A slider in hand stays the same one, through a pause long enough to write,
// and nothing under the settings is made again.
func TestTheOpacitySliderDragsInOnePiece(t *testing.T) {
	a := newTestApp(t)
	due := make(chan func(), 64)
	a.onMain = func(f func()) { due <- f }
	pause := func() { // past the write, as a hand holding still
		time.Sleep(saveAfter + 200*time.Millisecond)
		for len(due) > 0 {
			(<-due)()
		}
	}
	onDisk := func() int { return store.Open(a.data.Dir()).Faded() }
	tt := ui.NewTester(a.mainView, 980, 600)
	a.openSettings()
	tt.Advance(time.Second)
	id := func(role ui.AccessRole, name string) int {
		i, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		return int(i.ID)
	}
	slider, _ := tt.AccessByRole(ui.RoleSlider, "Opacity")
	done := id(ui.RoleButton, "Done")
	r := slider.Bounds
	at := func(f float32) ui.Point { return ui.Point{X: r.X + 10 + f*(r.W-20), Y: r.Y + r.H/2} }
	move := func(f float32, want int) {
		t.Helper()
		tt.MoveTo(at(f))
		tt.Frame()
		if a.data.Faded() != want {
			t.Errorf("at %v faded %d, want %d", f, a.data.Faded(), want)
		}
	}
	tt.Press(at(1), 0)
	move(.75, 15)
	move(.5, 30)
	if onDisk() != 20 {
		t.Errorf("written while moving: %d", onDisk())
	}
	pause()
	tt.Frame()
	if onDisk() != 30 {
		t.Errorf("not written at rest: %d", onDisk())
	}
	move(.25, 45)
	move(.35, 39)
	if onDisk() != 30 {
		t.Errorf("written while moving again: %d", onDisk())
	}
	tt.Release(at(.35))
	if id(ui.RoleSlider, "Opacity") != int(slider.ID) || id(ui.RoleButton, "Done") != done {
		t.Error("the settings were made again")
	}
	pause()
	if onDisk() != 39 || !tt.HasExactText("61%") {
		t.Errorf("at the end %d", onDisk())
	}
	tt.Key(0, ui.KeyRight) // the press left the slider focused
	tt.Frame()
	if a.data.Faded() >= 39 {
		t.Errorf("the arrows left it at %d", a.data.Faded())
	}
}

// What is set at once leaves the settings scrolled where they were, and the
// keyboard on what was pressed.
func TestASettingTakenAtOnceKeepsThePlace(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 600)
	a.openSettings()
	tt.Advance(time.Second)
	tt.Scroll(ui.Point{X: 490, Y: 300}, 0, 150)
	tt.Advance(time.Second)
	before, _ := tt.AccessByRole(ui.RoleButton, "Graphite")
	if err := tt.Click("Graphite"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	after, _ := tt.AccessByRole(ui.RoleButton, "Graphite")
	if a.data.Theme != "graphite" || after.Bounds != before.Bounds || !after.Focused {
		t.Errorf("theme %q, was %+v, is %+v, focused %v", a.data.Theme, before.Bounds, after.Bounds, after.Focused)
	}
}
