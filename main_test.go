package main

import (
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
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
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/alert"
	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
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

// fringe is how many such pixels the colored edges of ClearType text may
// make on Windows; a red or green word has dozens.
var fringe = map[string]int{"windows": 4}[runtime.GOOS]

// redOrGreen counts the pixels in the colors of a rise or a fall.
func redOrGreen(img *image.RGBA) (n int) {
	near := func(v uint32, want int) bool { return max(int(v>>8)-want, want-int(v>>8)) < 24 }
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if near(r, 0xd0) && near(g, 0x3b) && near(bl, 0x2f) || near(r, 0x0a) && near(g, 0x8f) && near(bl, 0x6a) {
				n++
			}
		}
	}
	return n
}

func TestVeiledShowsNothingOfMarkets(t *testing.T) {
	a := newTestApp(t)
	main := ui.NewTester(a.mainView, 980, 600)
	sweep := func(where string, tt *ui.Tester) {
		t.Helper()
		tt.Frame()
		noneRevealing(t, where, tt.Texts())
		img := tt.Image()
		logHits(t, where, img)
		if n := redOrGreen(img); n > fringe {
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

	// Holdings show as dots, and their dialog opens with empty fields.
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
		if !strings.Contains(strings.Join(tt.Texts(), " "), "•••") {
			t.Errorf("%s: no holdings shown: %q", where, tt.Texts())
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
	if !main.HasText("latency above •••") {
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

	a.edit.matches.Set([]quote.Match{{Code: "sh600519", Name: "贵州茅台", Abbr: "gzmt"}, {Code: "nf_IF0"}})
	a.edit.fund.Set(quote.Match{Code: "110022", Name: "易方达消费行业基金"})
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
	tt.Click("Restore")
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
	if len(got) != 1 || got[0].Title != "Pulse" || got[0].Body != "edge/txkg latency above threshold" || revealing(got[0].Body) {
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
	tt := ui.NewTester(a.mainView, 980, 600)
	if !tt.HasText(hint) || !tt.HasText("伪装时叫 core/600519") {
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
	if got := apptest.Notifications(); len(got) != 1 || got[0].Title != "Pulse" || revealing(got[0].Body) {
		t.Errorf("hidden in the plain look: %+v", got)
	}
}

func TestSwitchingEndsTheHint(t *testing.T) {
	a := newApp(quote.New(&http.Client{Transport: answer("")}, false, nil), store.Open(t.TempDir()))
	a.onMain = func(func()) {}
	if !opensAtStart(a.data) {
		t.Fatal("a first run shows nothing")
	}
	a.toggleLook()
	if a.data.Hint || opensAtStart(a.data) {
		t.Error("still opens unasked")
	}
	a.data.Hint = true // as a file of 0.2.1 may have it
	if opensAtStart(a.data) {
		t.Error("opens veiled for a hint it cannot show")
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
		if !real() || redOrGreen(tt.Image()) <= fringe {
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
	if !tt.HasText("Remove core/000001?") {
		t.Errorf("the question reads %q", tt.Texts())
	}
	click("Cancel")

	// The arrows move the selection, which the detail follows.
	click("core/gzmt")
	tt.Key(0, ui.KeyDown)
	if got := a.edit.selected.Peek(); got != "sh000001" {
		t.Errorf("selected %q", got)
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
	a.edit.fund.Set(quote.Match{Code: "000001", Name: "华夏成长"})
	tt.Frame()
	click("Add to batch-2")
	if got := a.data.FundGroups[1].Codes; !slices.Equal(got, []string{"000001"}) {
		t.Errorf("groups %+v", a.data.FundGroups)
	}
}

func TestReorderingAFilteredView(t *testing.T) {
	a := newTestApp(t)
	stocks := func() []string { return a.data.Stocks }
	// The mainland ones are first, second and fifth.
	a.move("a", []int{2}, 0)
	want := []string{"sz000001", "sh600519", "hk00700", "usr_aapl", "sh000001", "nf_IF0", "hf_CL"}
	if !slices.Equal(stocks(), want) {
		t.Errorf("after moving in core: %v", stocks())
	}
	// Among all services a fund cannot go among the stocks.
	a.move("all", []int{7}, 0)
	a.move("all", []int{0}, 8)
	if !slices.Equal(stocks(), want) || len(a.data.FundGroups[0].Codes) != 1 {
		t.Errorf("after moving across: %v", stocks())
	}

	// The same by dragging.
	a.edit.filter.Set("a")
	tt := ui.NewTester(a.mainView, 980, 600)
	upper, ok2 := tt.Find("core/000001")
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
	for after, want := range map[time.Duration]bool{5 * time.Minute: false, 30 * time.Minute: false, 45 * time.Minute: true, 24 * time.Hour: true} {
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
	if a.data.Aliases["sh000001"] != "szzs" || a.data.Aliases["sz000001"] != "" || a.data.Aliases["sh600519"] != "gzmt" {
		t.Errorf("aliases %v", a.data.Aliases)
	}
	if store.Open(t.TempDir()).Aliases != nil {
		t.Error("a fresh store has none")
	}
}

func TestHidingBringsBackWhatWasOpen(t *testing.T) {
	a := newTestApp(t)
	a.onMain = mygo.RunOnMain
	on := func(f func()) {
		done := make(chan struct{})
		mygo.RunOnMain(func() { f(); close(done) })
		<-done
	}
	on(func() {
		a.ready()
		a.open()
		a.toggle()
	})
	defer on(func() {
		a.timer.Stop()
		mygo.GlobalShortcut.UnregisterAll()
		a.tray.Destroy()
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

// logHits is temporary: which pixels of a veiled view count as red or green.
func logHits(t *testing.T, where string, img *image.RGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			one := img.SubImage(image.Rect(x, y, x+1, y+1)).(*image.RGBA)
			if redOrGreen(one) == 0 {
				continue
			}
			var around []string
			for dy := -1; dy <= 1; dy++ {
				for dx := -2; dx <= 2; dx++ {
					c := img.RGBAAt(x+dx, y+dy)
					around = append(around, fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B))
				}
			}
			t.Logf("HIT %s (%d,%d) %v", where, x, y, around)
		}
	}
}
