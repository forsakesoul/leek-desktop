package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/review"
	"leek-desktop/internal/store"
)

// line is what Sina says of a share: open, close before, price, and when.
func sinaLine(code, price, day, clock string) string {
	return `var hq_str_` + code + `="Moutai,1518.75,1526.75,` + price + `,1537.70,1518.00` + strings.Repeat(",1", 24) + `,` + day + `,` + clock + `,00";` + "\n"
}

// counting counts what goes to the network, and answers the quotes.
type counting struct {
	n    atomic.Int32
	body string
}

func (c *counting) RoundTrip(*http.Request) (*http.Response, error) {
	c.n.Add(1)
	if c.body == "" {
		return nil, errors.New("no network")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(c.body))}, nil
}

type desk struct {
	a                      *app
	root                   string
	opened, shown, trashed []string
	failOpen               bool
	at                     *time.Time
	wait                   func()
	posted                 chan func()
	net                    *counting
}

// atDesk is a plain window with no editor or trash of the system's. Answers
// are taken in as wait is called.
func atDesk(t *testing.T) *desk {
	a := newTestApp(t)
	d := &desk{a: a, root: filepath.Join(a.data.Dir(), "reviews"), net: &counting{}}
	at := time.Date(2026, 12, 25, 15, 34, 0, 0, time.Local) // a Friday
	d.at = &at
	a.now = func() time.Time { return *d.at }
	posted := make(chan func(), 256)
	d.posted = posted
	a.onMain = func(f func()) { posted <- f }
	// Only the search's pause is waited out: the clock here stands still, and
	// whatever else waits on it would ask again for ever.
	a.later = func(wait time.Duration, f func()) {
		if wait == reviewPause {
			a.onMain(f)
		}
	}
	a.quotes = quote.New(&http.Client{Transport: d.net}, false, nil)
	a.data.Plain, a.data.ReviewTold = true, true
	a.saved.Set(a.data.Clone())
	a.closeDetail()
	for _, code := range a.data.Codes() {
		a.abbrTried[code] = true
	}
	d.wait = func() {
		// Bounded, so that asking again for ever fails and does not hang.
		for range 200 {
			select {
			case f := <-posted:
				f()
			case <-time.After(150 * time.Millisecond):
				return
			}
		}
	}
	open, show, trash := openFile, showFile, trashFile
	openFile = func(path string) error {
		if d.failOpen {
			return errors.New("no editor for " + path)
		}
		d.opened = append(d.opened, filepath.Base(path))
		return nil
	}
	showFile = func(path string) { d.shown = append(d.shown, filepath.Base(path)) }
	trashFile = func(path string) error {
		d.trashed = append(d.trashed, filepath.Base(path))
		return os.Remove(path)
	}
	t.Cleanup(func() { openFile, showFile, trashFile = open, show, trash })
	return d
}

func (d *desk) write(t *testing.T, key, text string) {
	t.Helper()
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.root, key), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (d *desk) read(t *testing.T, key string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(d.root, key))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (d *desk) kind() int {
	if d.a.reviews.dlg == nil {
		return -1
	}
	return d.a.reviews.dlg.kind
}

func (d *desk) keys() []string {
	var out []string
	for _, m := range d.a.shownReviews() {
		out = append(out, m.Key)
	}
	return out
}

const mine = "# 2026-12-25 周五 复盘\n\n我写的。\n\n## 腾讯控股 hk00700\n\n想法：先看看\n"

func TestNoWayInChangesAReviewUnasked(t *testing.T) {
	for name, enter := range map[string]func(d *desk){
		"detail or menu": func(d *desk) { d.a.addToday("sh600519") },
		"new dialog": func(d *desk) {
			d.a.newReview()
			d.wait()
			d.a.reviews.dlg.checks["sh600519"].Set(true)
			d.a.writeReview()
		},
		"add stocks": func(d *desk) {
			d.a.addStocks("2026-12-25.md")
			d.a.reviews.dlg.checks["sh600519"].Set(true)
		},
	} {
		d := atDesk(t)
		d.write(t, "2026-12-25.md", mine)
		enter(d)
		d.wait()
		if got := d.read(t, "2026-12-25.md"); got != mine {
			t.Errorf("%s changed the file unasked:\n%s", name, got)
		}
		if name == "new dialog" {
			// That day is written: it is opened, and the boxes count for nothing.
			if !slices.Equal(d.opened, []string{"2026-12-25.md"}) {
				t.Error(name, d.opened, d.kind())
			}
			continue
		}
		d.a.addPicked()
		d.wait()
		got := d.read(t, "2026-12-25.md")
		if !strings.HasPrefix(got, mine) || !strings.Contains(got, " sh600519\n") {
			t.Errorf("%s:\n%s", name, got)
		}
		if opens := len(d.opened); name == "add stocks" && opens != 0 || name != "add stocks" && opens != 1 {
			t.Error(name, "opened", d.opened)
		}
	}
}

func TestACodeAlreadyThereIsOnlyOpened(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	d.a.addToday("hk00700")
	d.wait()
	if d.read(t, "2026-12-25.md") != mine || d.kind() != -1 || len(d.opened) != 1 {
		t.Error(d.kind(), d.opened)
	}
}

func TestTodaysShortcutPicksTheReview(t *testing.T) {
	// The only one of the day, whatever its name.
	d := atDesk(t)
	d.write(t, "2026-12-25 晚上.md", mine)
	d.a.addToday("hk00700")
	d.wait()
	if !slices.Equal(d.opened, []string{"2026-12-25 晚上.md"}) {
		t.Error(d.opened)
	}
	// Several and none standard: the user picks.
	d.write(t, "2026-12-25 早上.md", mine)
	d.opened = nil
	d.a.addToday("sh600519")
	d.wait()
	if len(d.opened) != 0 || d.kind() != dialogMessage || !d.a.reviews.on.Peek() {
		t.Error("not left to the user", d.opened, d.kind())
	}
	// A standard one that cannot be read is not replaced.
	d = atDesk(t)
	d.write(t, "2026-12-25.md", "\x00")
	d.a.addToday("sh600519")
	d.wait()
	if d.read(t, "2026-12-25.md") != "\x00" || len(d.opened) != 0 || d.kind() != dialogMessage {
		t.Error(d.kind(), d.opened)
	}
}

func TestAFailedOpenWritesNothingAgain(t *testing.T) {
	d := atDesk(t)
	d.failOpen = true
	d.a.addToday("sh600519")
	d.wait()
	made := d.read(t, "2026-12-25.md")
	if d.kind() != dialogMessage || d.a.reviews.dlg.key != "2026-12-25.md" {
		t.Fatal(d.kind())
	}
	tt := drawn(d.a)
	tt.Advance(time.Second)
	if !tt.HasText(d.a.look().Reveal()) {
		t.Error("no way to show it", tt.Texts())
	}
	d.a.revealReview(d.a.reviews.dlg.key)
	if !slices.Equal(d.shown, []string{"2026-12-25.md"}) || d.read(t, "2026-12-25.md") != made {
		t.Error(d.shown)
	}
}

func TestTheNoticeComesOnceAndTheDayIsThatOfTheLastConfirm(t *testing.T) {
	d := atDesk(t)
	d.a.data.ReviewTold = false
	*d.at = time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local)
	d.a.addToday("sh600519")
	d.wait()
	if d.kind() != dialogNotice {
		t.Fatal(d.kind())
	}
	if _, err := os.Stat(d.root); err == nil {
		t.Fatal("written before the notice was read")
	}
	*d.at = d.at.Add(2 * time.Minute) // past midnight
	then := d.a.reviews.dlg.then
	d.a.closeReviewDialog()
	then()
	d.wait()
	if got := d.read(t, "2026-12-26.md"); !strings.HasPrefix(got, "# 2026-12-26 周六 复盘") {
		t.Error(got)
	}
	if !d.a.data.ReviewTold || !store.Open(d.a.data.Dir()).ReviewTold {
		t.Error("not kept")
	}
}

func TestTheLinesWrittenAreOfTheQuotesTimeAndTellNoAmount(t *testing.T) {
	d := atDesk(t)
	d.net.body = sinaLine("sh600519", "1531.49", "2026-12-25", "15:00:00") + sinaLine("sh000001", "3557.74", "2026-12-25", "15:00:00")
	got := make(chan struct{}, 8)
	d.a.quotes.Refresh([]string{"sh600519", "sh000001"}, func() { got <- struct{}{} })
	<-got
	hold(d.a, "sh600519", 4321, 1180)
	*d.at = time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local) // Saturday
	asked := d.net.n.Load()
	d.a.addToday("sh600519")
	d.wait()
	text := d.read(t, "2026-12-26.md")
	for _, want := range []string{"大盘：上证 3,557.74", "记录时：1531.49（12-25 15:00），涨跌 +0.31%；成本 1180.00，浮盈 +29.79%"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	for _, never := range []string{"4321", "4,321", "6,617", "6617", "1,518,", "1519"} {
		if strings.Contains(text, never) {
			t.Errorf("tells %q:\n%s", never, text)
		}
	}
	if d.net.n.Load() != asked {
		t.Error("asked the network anew")
	}

	// A day past is written with no price of now.
	d.a.newReview()
	dlg := d.a.reviews.dlg
	dlg.date.Set(time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local))
	d.a.writeReview()
	d.wait()
	past := d.read(t, "2026-12-20.md")
	if !strings.Contains(past, "补写于 2026-12-26") || strings.Contains(past, "记录时") || strings.Contains(past, "大盘") || !strings.Contains(past, "sh600519") {
		t.Error(past)
	}
	// Nor one yet to come.
	d.a.newReview()
	d.a.reviews.dlg.date.Set(d.at.AddDate(0, 0, 1))
	d.a.writeReview()
	d.wait()
	if d.kind() != dialogNew || !d.a.reviews.dlg.note.Peek() {
		t.Error("a day to come was taken", d.kind())
	}
}

func TestAUSSharesLineSaysItsOwnTimeAndNoPriceNoLine(t *testing.T) {
	l := look.Look{}
	at := time.Date(2026, 12, 24, 21, 0, 0, 0, time.UTC) // Friday morning in China
	q := quote.Quote{Code: "usr_aapl", Price: 345.67, PrevClose: 342.42, Percent: 0.95, Decimals: 2, Time: at}
	if got := l.Recorded(q, 0); got != "记录时：345.67（"+q.Stamp()+"），涨跌 +0.95%" || !strings.Contains(got, "12-25 05:00") {
		t.Error(got)
	}
	q.PrevClose = 0
	if got := l.Recorded(q, 0); got != "记录时：345.67（"+q.Stamp()+"）" {
		t.Error(got)
	}
	for name, spoil := range map[string]func(q *quote.Quote){
		"bad": func(q *quote.Quote) { q.Bad = true }, "empty": func(q *quote.Quote) { q.Empty = true },
		"no time": func(q *quote.Quote) { q.Time = time.Time{} }, "no price": func(q *quote.Quote) { q.Price = 0 },
	} {
		spoilt := q
		spoil(&spoilt)
		if l.Recorded(spoilt, 10) != "" || l.IndexLine([]quote.Quote{spoilt}) != "" {
			t.Error(name)
		}
	}
}

func TestTheVeilLeavesNothingAndLateAnswersStayOut(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	d.a.showReviews()
	d.wait()
	if len(d.a.reviews.list.Peek()) != 1 || d.a.reviews.doc.Peek().doc.Text != mine {
		t.Fatal(d.a.reviews.list.Peek(), d.a.reviews.doc.Peek())
	}
	d.a.reviews.query.Set("看看")
	d.a.searchReviews()
	d.a.refreshReviews()
	d.a.addToday("sh600519")
	d.a.toggleLook() // with all three on their way
	d.wait()
	r := &d.a.reviews
	if r.list.Peek() != nil || r.doc.Peek().key != "" || r.doc.Peek().doc.Text != "" || r.query.Peek() != "" ||
		r.hits.Peek() != nil || r.on.Peek() || d.kind() != -1 || r.used || len(d.opened) != 0 {
		t.Error("left behind", r.list.Peek(), r.doc.Peek().key, d.kind(), d.opened)
	}
	// Nothing asks for them while veiled.
	d.a.showReviews()
	d.a.newReview()
	d.a.addToday("sh600519")
	d.a.wantReviews()
	d.a.openCode("sh600519")
	tt := drawn(d.a)
	d.wait()
	tt.HoldModifiers(ui.Alt)
	tt.Advance(time.Second)
	for _, text := range tt.Texts() {
		if strings.Contains(text, "复盘") || strings.Contains(text, "我写的") {
			t.Error("shows", text)
		}
	}
	if err := tt.RightClick("贵州茅台股票基金"); err == nil {
		if slices.Contains(tt.Menu(), "加入今天的复盘") {
			t.Error("in the menu", tt.Menu())
		}
	}
	if r.used || d.read(t, "2026-12-25.md") != mine {
		t.Error("read or written while veiled")
	}
}

func TestSearchingAsksNoOne(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	d.a.showReviews()
	d.wait()
	asked := d.net.n.Load()
	d.a.reviews.query.Set("  看看 ")
	d.a.searchReviews()
	d.wait()
	if got := d.a.reviews.hits.Peek(); got["2026-12-25.md"] != "想法：先看看" {
		t.Error(got)
	}
	if d.net.n.Load() != asked || d.a.edit.query.Peek() != "" {
		t.Error("went past the files", d.net.n.Load()-asked, d.a.edit.query.Peek())
	}
}

func TestNoFileOfTheAppsIsTakenFromOrPutAmongTheReviews(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	target := filepath.Join(d.root, "2026-12-25.md")
	save, open := askSave, askOpen
	t.Cleanup(func() { askSave, askOpen = save, open })
	askSave = func(mygo.SaveDialogOptions) (string, error) { return target, nil }
	askOpen = func(mygo.OpenDialogOptions) ([]string, error) { return []string{target}, nil }
	said := func(where string, n say) {
		t.Helper()
		if n == nil || n(look.Look{}) != (look.Look{}).PathRefused() {
			t.Error(where, "not refused")
		}
	}
	d.a.exportBackup()
	d.wait()
	said("backup", d.a.edit.backupNote.Peek())
	d.a.exportLogs()
	d.wait()
	said("logs", d.a.edit.logNote.Peek())
	d.a.pickBackup()
	d.wait()
	said("restore", d.a.edit.restoreNote.Peek())
	d.a.pickImport()
	d.wait()
	said("import", d.a.edit.importNote.Peek())
	if d.read(t, "2026-12-25.md") != mine {
		t.Error("changed")
	}
}

func TestAStockTakenOffIsStillFoundAndCanComeBack(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", "## 宁德时代 sz300750\n\n想法：订单\n\n## 消费行业 161725\n")
	d.a.showReviews()
	d.wait()
	d.a.reviews.stock.Set("sz300750")
	d.a.settleReview()
	if got := d.keys(); len(got) != 1 {
		t.Fatal(got)
	}
	tt := drawn(d.a)
	d.wait()
	tt.Advance(time.Second)
	if !tt.HasText("已不在自选") {
		t.Fatal(tt.Texts())
	}
	d.a.bringBack("sz300750")
	d.a.bringBack("161725")
	if !slices.Contains(d.a.data.Stocks, "sz300750") || !slices.Contains(d.a.data.FundGroups[0].Codes, "161725") {
		t.Error(d.a.data.Stocks, d.a.data.FundGroups)
	}
}

func TestFiltersAddUpAndTheChoiceFollows(t *testing.T) {
	d := atDesk(t) // Friday 2026-12-25
	d.write(t, "2026-12-24.md", "## 腾讯 hk00700\n回购\n")
	d.write(t, "2026-12-21.md", "## 茅台 sh600519\n批价\n")
	d.write(t, "2026-12-02.md", "## 茅台 sh600519\n回购\n")
	d.write(t, "2026-10-01.md", "节前\n")
	d.write(t, "随手记.md", "回购\n")
	d.a.showReviews()
	d.wait()
	r := &d.a.reviews
	check := func(step string, sel string, want ...string) {
		t.Helper()
		d.wait()
		if got := d.keys(); !slices.Equal(got, want) || r.sel.Peek() != sel {
			t.Error(step, got, r.sel.Peek())
		}
	}
	check("all", "2026-12-24.md", "2026-12-24.md", "2026-12-21.md", "2026-12-02.md", "2026-10-01.md", "随手记.md")
	r.when.Set("week")
	d.a.settleReview()
	check("week", "2026-12-24.md", "2026-12-24.md", "2026-12-21.md")
	r.when.Set("month")
	r.stock.Set("sh600519")
	d.a.settleReview()
	check("month and stock", "2026-12-21.md", "2026-12-21.md", "2026-12-02.md")
	r.query.Set("回购")
	d.a.searchReviews()
	check("and search", "2026-12-02.md", "2026-12-02.md")
	d.a.showReview("随手记.md")
	d.wait()
	if r.when.Peek() != "all" || r.stock.Peek() != "" || r.sel.Peek() != "随手记.md" {
		t.Error("still hidden", r.when.Peek(), r.stock.Peek(), r.sel.Peek())
	}
	d.a.clearReviewFilters()
	r.when.Set("d90")
	d.a.settleReview()
	check("three months", "2026-12-24.md", "2026-12-24.md", "2026-12-21.md", "2026-12-02.md", "2026-10-01.md")
	r.when.Set("pick")
	d.a.pickRange()
	d.a.settleReview()
	check("thirty days", "2026-12-24.md", "2026-12-24.md", "2026-12-21.md", "2026-12-02.md")
	r.from.Set(d.at.AddDate(0, 0, 1))
	d.a.settleReview()
	check("reversed", "")
}

func TestANarrowWindowShowsOneOfTheTwo(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-24.md", "# 甲\n内容甲\n")
	d.a.showReviews()
	d.wait()
	wide := ui.NewTester(d.a.mainView, 980, 600)
	d.wait()
	wide.Advance(time.Second)
	if !wide.HasText("写复盘") || !wide.HasText("用编辑器打开") {
		t.Error("wide", wide.Texts())
	}
	narrow := ui.NewTester(d.a.mainView, 700, 600)
	d.wait()
	narrow.Advance(time.Second)
	if !narrow.HasText("写复盘") || narrow.HasText("用编辑器打开") {
		t.Fatal("list", narrow.Texts())
	}
	if err := narrow.Click("周四"); err != nil {
		t.Fatal(err)
	}
	d.wait()
	narrow.Advance(time.Second)
	if narrow.HasText("写复盘") || !narrow.HasText("用编辑器打开") {
		t.Fatal("text", narrow.Texts())
	}
	narrow.Key(0, ui.KeyEscape)
	narrow.Advance(time.Second)
	if !narrow.HasText("写复盘") {
		t.Error("back", narrow.Texts())
	}
}

func TestTheDialogsAndTheDetailAreDrawn(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-24.md", "## 茅台 sh600519\n批价没松\n")
	hold(d.a, "sh600519", 100, 1180)
	d.a.openCode("sh600519")
	tt := drawn(d.a)
	d.wait()
	tt.Advance(time.Second)
	for _, want := range []string{"复盘提到 1 次 ›", "加入今天的复盘", "复盘"} {
		if !tt.HasText(want) {
			t.Fatal("no", want, tt.Texts())
		}
	}
	if r := rect(t, tt, "复盘提到 1 次 ›"); r.W > 160 {
		t.Error("the count is as wide as the column", r)
	}
	d.a.newReview()
	d.wait()
	tt.Advance(time.Second)
	for _, want := range []string{"附上自选股（可不选）", "去写"} {
		if !tt.HasText(want) {
			t.Fatal("no", want, tt.Texts())
		}
	}
	if d.a.reviews.dlg.codes[0] != "sh600519" || !d.a.reviews.dlg.checks["sh600519"].Peek() {
		t.Error("what is held is not first and picked")
	}
	for _, show := range []func(){
		func() { d.a.addStocks("2026-12-24.md") },
		func() { d.a.askTrash("2026-12-24.md") },
		func() {
			d.a.showReviewDialog(&reviewDialog{kind: dialogConfirm, codes: []string{"sh600519"}, day: "2026-12-24"})
		},
	} {
		show()
		tt.Advance(time.Second)
		if d.kind() < 0 {
			t.Fatal("no dialog")
		}
		d.a.closeReviewDialog()
		tt.Advance(time.Second)
	}
	d.a.trashReview("2026-12-24.md")
	d.wait()
	if !slices.Equal(d.trashed, []string{"2026-12-24.md"}) || len(d.a.reviews.list.Peek()) != 0 {
		t.Error(d.trashed, d.a.reviews.list.Peek())
	}
}

func TestAChangeUnderTheDialogIsNotWrittenOver(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	d.a.addToday("sh600519")
	d.wait()
	d.write(t, "2026-12-25.md", mine+"又写了一句\n")
	d.a.addPicked()
	d.wait()
	if d.read(t, "2026-12-25.md") != mine+"又写了一句\n" || d.kind() != dialogMessage || len(d.opened) != 0 {
		t.Error(d.kind(), d.opened)
	}
}

func TestStartingAndTheQuotesReadNoReview(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	d.a.timer = time.AfterFunc(time.Hour, func() {})
	defer d.a.timer.Stop()
	d.a.update()
	d.a.tick()
	drawn(d.a)
	d.wait()
	if d.a.reviews.used || d.a.reviews.list.Peek() != nil {
		t.Error("read unasked")
	}
}

func TestTheDotsFallOnTheirDaysOnce(t *testing.T) {
	shown := []quote.Candle{{Day: "20261210"}, {Day: "20261211"}, {Day: "20261214"}}
	of := func(day, key string) review.Meta {
		return review.Meta{Key: key, Day: day, Stocks: []review.Stock{{Code: "sh600519"}}}
	}
	// As listed: the latest first.
	got := reviewDots([]review.Meta{
		of("2026-12-20", "after"), of("2026-12-13", "sunday"), of("2026-12-12", "saturday"),
		of("2026-12-11", "friday"), of("2026-12-09", "before"), of("", "none"),
		{Key: "other", Day: "2026-12-10"},
	}, "sh600519", shown)
	if len(got) != 2 || got[1].Key != "sunday" || got[2].Key != "after" {
		t.Error(got)
	}
}

func TestTheDailyChartHoldsALineForTheReview(t *testing.T) {
	a, _, wait := charting(t)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	root := filepath.Join(a.data.Dir(), "reviews")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	a.openCode("sh600519")
	a.edit.period.Set(daily)
	tt := ui.NewTester(a.mainView, 980, 1100)
	tt.Advance(time.Second)
	wait()
	tt.Advance(time.Second)
	days := a.candlesOf("sh600519", daily, quoteOf(a.prices.Peek(), "sh600519"), time.Now())
	if len(days) < 2 {
		t.Fatal("no chart")
	}
	below := rect(t, tt, "改别名")
	d := dayOf(days[len(days)-1]).Format(time.DateOnly)
	if err := os.WriteFile(filepath.Join(root, d+".md"), []byte("## 茅台 sh600519\n批价没松\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.refreshReviews()
	wait()
	tt.Advance(time.Second)
	a.edit.hover.Set(min(len(days), candlesShown) - 1)
	tt.Advance(time.Second)
	if !tt.HasText("这天的复盘：批价没松") {
		t.Fatal(tt.Texts())
	}
	if moved := rect(t, tt, "改别名"); moved != below {
		t.Error("moved", below, moved)
	}
	a.edit.hover.Set(-1) // the pointer left for the line
	tt.Advance(time.Second)
	if !tt.HasText("这天的复盘：批价没松") {
		t.Error("gone as the pointer left")
	}
}

func TestTheButtonsOfTheDialogsWrite(t *testing.T) {
	d := atDesk(t)
	d.a.data.ReviewTold = false
	d.a.openCode("sh600519")
	tt := drawn(d.a)
	d.wait()
	press := func(name string) {
		t.Helper()
		tt.Advance(time.Second)
		if err := tt.Click(name); err != nil {
			t.Fatal(name, err, tt.Texts())
		}
		d.wait()
	}
	press("加入今天的复盘")
	press("知道了，去写")
	if !slices.Equal(d.opened, []string{"2026-12-25.md"}) {
		t.Fatal("not made", d.opened, d.kind())
	}
	// Another stock goes in after being asked.
	d.a.openCode("hk00700")
	press("加入今天的复盘")
	press("加入")
	if got := d.read(t, "2026-12-25.md"); !strings.Contains(got, " sh600519\n") || !strings.Contains(got, " hk00700\n") || len(d.opened) != 2 {
		t.Error(d.opened, got)
	}
	tt.Advance(time.Second)
	if d.a.reviews.open.Peek() {
		t.Error("the dialog stays")
	}
}

// held is the next answer on its way, to be taken in when the test says.
func (d *desk) held(t *testing.T) func() {
	t.Helper()
	select {
	case f := <-d.posted:
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("nothing on its way")
		return nil
	}
}

func (d *desk) says() string {
	if d.kind() != dialogMessage {
		return ""
	}
	return d.a.reviews.dlg.says(look.Look{})
}

func TestATakenNameThatIsNoFileIsTriedTwiceAndSaid(t *testing.T) {
	for name, take := range map[string]func(t *testing.T, path string){
		"a directory": func(t *testing.T, path string) {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"a link": func(t *testing.T, path string) {
			other := filepath.Join(t.TempDir(), "other.md")
			if err := os.WriteFile(other, []byte("别处的\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, path); err != nil {
				t.Skip("no links here:", err)
			}
		},
	} {
		for way, ask := range map[string]func(d *desk){
			"added": func(d *desk) { d.a.addToday("sh600519") },
			"written": func(d *desk) {
				d.a.newReview()
				d.wait()
				d.a.writeReview()
			},
		} {
			for _, told := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s %s told=%v", name, way, told), func(t *testing.T) {
					d := atDesk(t)
					d.a.data.ReviewTold = told
					take(t, filepath.Join(d.root, "2026-12-25.md"))
					ask(d)
					d.wait()
					if !told {
						if d.kind() != dialogNotice {
							t.Fatal(d.kind())
						}
						then := d.a.reviews.dlg.then
						d.a.closeReviewDialog()
						then()
						d.wait()
					}
					if got := d.says(); got != (look.Look{}).ReviewUnreadableToday() {
						t.Error(d.kind(), got)
					}
					if len(d.opened) != 0 || len(d.posted) != 0 {
						t.Error("opened or still asking", d.opened, len(d.posted))
					}
				})
			}
		}
	}
}

func TestTheDayOfAnAdditionIsThatOfTheLookAtTheFiles(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-26.md", "## 腾讯 hk00700\n")
	*d.at = time.Date(2026, 12, 25, 23, 59, 59, 0, time.Local)
	d.a.addToday("sh600519")
	*d.at = d.at.Add(2 * time.Second) // midnight, with the list on its way
	d.wait()
	if d.kind() != dialogConfirm || d.a.reviews.dlg.day != "2026-12-26" {
		t.Error(d.kind())
	}
	if _, err := os.Stat(filepath.Join(d.root, "2026-12-25.md")); err == nil {
		t.Error("made yesterday's")
	}
}

func TestAfterTheNoticeTheDayIsLookedUpAgain(t *testing.T) {
	d := atDesk(t)
	d.a.data.ReviewTold = false
	*d.at = time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local)
	d.a.addToday("sh600519")
	d.wait()
	if d.kind() != dialogNotice {
		t.Fatal(d.kind())
	}
	*d.at = d.at.Add(2 * time.Minute)
	d.write(t, "2026-12-26.md", "## 腾讯 hk00700\n") // made while the notice was up
	then := d.a.reviews.dlg.then
	d.a.closeReviewDialog()
	then()
	d.wait()
	if d.kind() != dialogConfirm || d.a.reviews.dlg.day != "2026-12-26" || len(d.opened) != 0 {
		t.Error(d.kind(), d.opened)
	}
}

func TestAWindowClosedMidReadComesBackWithWhatWasAsked(t *testing.T) {
	for name, cut := range map[string]struct {
		steps []func(d *desk) // all answered but the last
		want  string
	}{
		"the first list": {[]func(d *desk){func(d *desk) { d.a.showReviews() }}, "后一篇\n"},
		"a text": {[]func(d *desk){
			func(d *desk) { d.a.showReviews() },
			func(d *desk) { d.a.showReview("2026-12-24.md") },
		}, "前一篇\n"},
	} {
		t.Run(name, func(t *testing.T) {
			d := atDesk(t)
			d.write(t, "2026-12-25.md", "后一篇\n")
			d.write(t, "2026-12-24.md", "前一篇\n")
			on := func(f func()) {
				done := make(chan struct{})
				mygo.RunOnMain(func() {
					defer close(done)
					f()
				})
				<-done
			}
			drain := func() {
				for {
					select {
					case f := <-d.posted:
						on(f)
					case <-time.After(200 * time.Millisecond):
						return
					}
				}
			}
			on(d.a.open)
			t.Cleanup(func() {
				on(func() {
					if d.a.window != nil {
						d.a.window.Close()
					}
				})
				drain()
			})
			for i, step := range cut.steps {
				if i > 0 {
					drain()
				}
				on(func() { step(d) })
			}
			on(func() { d.a.window.Close() })
			drain()
			on(func() {
				if d.a.window != nil {
					t.Error("still open")
				}
				if d.a.reviews.doc.Peek().loading {
					t.Error("left reading")
				}
				d.a.open()
			})
			drain()
			on(func() {
				r := &d.a.reviews
				if !r.loaded.Peek() || r.doc.Peek().loading || r.doc.Peek().doc.Text != cut.want {
					t.Error(r.loaded.Peek(), r.doc.Peek())
				}
			})
		})
	}
}

func TestAnOlderListLandingLateIsDropped(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-24.md", "甲\n")
	d.a.refreshReviews()
	old := d.held(t)
	d.write(t, "2026-12-23.md", "乙\n")
	var got int
	d.a.withReviews(func(list []review.Meta) { got = len(list) })
	d.held(t)()
	old()
	d.wait()
	if got != 2 || len(d.a.reviews.list.Peek()) != 2 || d.a.reviews.scanning {
		t.Error(got, len(d.a.reviews.list.Peek()), d.a.reviews.scanning)
	}
}

func TestAWriteDuringALookKeepsTheClickAndListsAnew(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-24.md", "甲\n")
	var got []int
	d.a.withReviews(func(list []review.Meta) { got = append(got, len(list)) })
	old := d.held(t)
	d.write(t, "2026-12-23.md", "乙\n")
	d.a.wrote()
	old()
	d.wait()
	if !slices.Equal(got, []int{2}) || len(d.a.reviews.list.Peek()) != 2 {
		t.Error(got, len(d.a.reviews.list.Peek()))
	}
}

func TestASearchThatFailsSaysSo(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	d.a.showReviews()
	d.wait()
	if err := os.RemoveAll(d.root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.a.reviews.query.Set("看看")
	d.a.searchReviews()
	d.wait()
	r := &d.a.reviews
	if r.unfound.Peek() == nil || r.hits.Peek() != nil {
		t.Fatal("taken for none found", r.hits.Peek())
	}
	tt := drawn(d.a)
	d.wait()
	tt.Advance(time.Second)
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "没能搜索：") {
		t.Error(tt.Texts())
	}
}

func TestOneChoiceReadsItsTextOnce(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", "后一篇\n")
	d.write(t, "2026-12-24.md", "前一篇\n")
	d.a.showReviews()
	d.wait()
	tt := ui.NewTester(d.a.mainView, 980, 600)
	d.wait()
	tt.Advance(time.Second)
	read := d.a.reviews.docGen
	if err := tt.Click("周四"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	d.wait()
	tt.Advance(time.Second)
	if n := d.a.reviews.docGen - read; n != 1 || d.a.reviews.doc.Peek().doc.Text != "前一篇\n" {
		t.Error("read", n, d.a.reviews.doc.Peek())
	}
}

func TestTheReviewsOnShowLeaveTheQuotesTheirPace(t *testing.T) {
	a, _, answers := ticking(t, "sh600519")
	trading := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC) // 10:00 in Shanghai
	a.now = func() time.Time { return trading }
	a.tick()
	take(answers)
	tt := ui.NewTester(a.mainView, 980, 600)
	tt.Advance(time.Second)
	listed := a.pace(a.now())
	a.showReviews()
	tt.Advance(time.Second)
	take(answers)
	if !a.reviewing() {
		t.Fatal("not on the reviews")
	}
	if got := a.pace(a.now()); listed != quote.Busy || got != listed {
		t.Error(listed, got)
	}
}

func TestAMoveThatFailsClaimsNothingOfTheFile(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-25.md", mine)
	remove := trashFile
	trashFile = func(path string) error {
		if err := remove(path); err != nil {
			t.Fatal(err)
		}
		return errors.New("gone for good")
	}
	d.a.trashReview("2026-12-25.md")
	d.wait()
	if got := d.says(); !strings.HasPrefix(got, "没能确认移到") || len(d.a.reviews.list.Peek()) != 0 {
		t.Error(got, d.a.reviews.list.Peek())
	}
}

func TestAnIndexWithNoCloseBeforeHasNoPercent(t *testing.T) {
	d := atDesk(t)
	d.net.body = strings.Replace(sinaLine("sh000001", "3557.74", "2026-12-25", "15:00:00"), "1526.75", "", 1)
	done := make(chan struct{}, 8)
	d.a.quotes.Refresh([]string{"sh000001"}, func() { done <- struct{}{} })
	<-done
	d.a.addToday("sh600519")
	d.wait()
	got := d.read(t, "2026-12-25.md")
	if !strings.Contains(got, "3,557.74（") || strings.Contains(strings.Split(got, "\n")[2], "%") {
		t.Error(got)
	}
}

func TestALateSearchLeavesTheReviewGoneTo(t *testing.T) {
	for name, before := range map[string]string{"nothing found yet": "", "an earlier search found it": "both"} {
		t.Run(name, func(t *testing.T) {
			d := atDesk(t)
			d.write(t, "2026-12-24.md", "both onlyhere\n")
			d.write(t, "2026-12-25.md", "both\n")
			d.a.showReviews()
			d.wait()
			r := &d.a.reviews
			if before != "" {
				r.query.Set(before)
				d.a.searchReviews()
				d.wait()
			}
			r.query.Set("onlyhere")
			d.a.searchReviews()
			d.held(t)() // the pause is over
			late := d.held(t)
			r.on.Set(false)
			d.a.showReview("2026-12-25.md")
			late()
			d.wait()
			if r.sel.Peek() != "2026-12-25.md" || r.doc.Peek().key != "2026-12-25.md" || r.query.Peek() != "" || r.hits.Peek() != nil {
				t.Error(r.sel.Peek(), r.doc.Peek().key, r.query.Peek(), r.hits.Peek())
			}
		})
	}
}

func TestANewReviewIsShownPastWhatWouldHideIt(t *testing.T) {
	for name, hide := range map[string]func(d *desk){
		"a date": func(d *desk) {
			d.a.reviews.when.Set("pick")
			d.a.pickRange()
			d.a.reviews.to.Set(d.at.AddDate(0, 0, -1))
		},
		"a stock": func(d *desk) { d.a.reviews.stock.Set("hk00700") },
		"a search": func(d *desk) {
			d.a.reviews.query.Set("回购")
			d.a.searchReviews()
			d.wait()
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := atDesk(t)
			d.write(t, "2026-12-24.md", "## 腾讯 hk00700\n回购\n")
			d.a.showReviews()
			d.wait()
			hide(d)
			d.a.settleReview()
			d.a.newReview()
			d.wait()
			d.a.writeReview()
			d.wait()
			r := &d.a.reviews
			if r.sel.Peek() != "2026-12-25.md" || r.doc.Peek().key != "2026-12-25.md" || !slices.Contains(d.keys(), "2026-12-25.md") {
				t.Error(r.sel.Peek(), r.doc.Peek().key, d.keys())
			}
		})
	}
}

func TestTheVeilForgetsTheDaysPicked(t *testing.T) {
	d := atDesk(t)
	d.a.showReviews()
	d.a.pickRange()
	r := &d.a.reviews
	r.from.Set(d.at.AddDate(-1, 0, 0))
	r.to.Set(d.at.AddDate(-1, 0, 0))
	d.a.toggleLook()
	d.a.toggleLook()
	d.a.pickRange()
	if !r.from.Peek().Equal(d.at.AddDate(0, 0, -29)) || !r.to.Peek().Equal(*d.at) {
		t.Error(r.from.Peek(), r.to.Peek())
	}
}

// inSight is whether the row of day shows in the list.
func inSight(tt *ui.Tester, day string) bool {
	return slices.ContainsFunc(tt.AccessAll(), func(n ui.AccessInfo) bool {
		return n.Role == ui.RoleListItem && strings.HasPrefix(n.Name, day) && n.Bounds.H > 0
	})
}

func TestTheListScrollsOnceToAReviewGoneTo(t *testing.T) {
	d := atDesk(t)
	day := func(i int) string { return d.at.AddDate(0, 0, -1-i).Format(time.DateOnly) }
	for i := range 100 {
		d.write(t, day(i)+".md", "一句\n")
	}
	d.a.showReviews()
	d.wait()
	tt := ui.NewTester(d.a.mainView, 980, 600)
	settle := func() {
		tt.Advance(time.Second)
		d.wait()
		tt.Advance(time.Second)
	}
	settle()
	if inSight(tt, day(50)) {
		t.Fatal("in sight before")
	}
	d.a.showReview(day(50) + ".md")
	settle()
	if !inSight(tt, day(50)) {
		t.Fatal("not scrolled to", tt.Texts())
	}
	away := func(step string, act func()) {
		t.Helper()
		act()
		settle()
		if inSight(tt, day(50)) {
			t.Error("pulled back by", step)
		}
	}
	// The user's own scrolling, back to the top.
	away("the wheel", func() {
		at, _ := tt.Find(day(50))
		tt.Scroll(ui.Point{X: at.X + 4, Y: at.Y + 4}, 0, -100000)
	})
	if !inSight(tt, day(0)) {
		t.Fatal("not at the top", tt.Texts())
	}
	away("a refresh", d.a.refreshReviews)
	away("focus", d.a.focused)

	// Made for a day far back, and listed only once it is read again.
	past := d.at.AddDate(0, 0, -200)
	d.a.newReview()
	d.wait()
	d.a.reviews.dlg.date.Set(past)
	d.a.writeReview()
	settle()
	settle()
	if !inSight(tt, past.Format(time.DateOnly)) {
		t.Error("the new one is not in sight", tt.Texts())
	}
}

func TestANarrowListShowsTheReviewGoneToOnTheWayBack(t *testing.T) {
	d := atDesk(t)
	day := func(i int) string { return d.at.AddDate(0, 0, -1-i).Format(time.DateOnly) }
	for i := range 100 {
		d.write(t, day(i)+".md", "一句\n")
	}
	d.a.showReviews()
	d.wait()
	tt := ui.NewTester(d.a.mainView, 700, 600)
	d.wait()
	d.a.showReview(day(50) + ".md")
	tt.Advance(time.Second)
	d.wait()
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if !inSight(tt, day(50)) {
		t.Error(tt.Texts())
	}
}

func TestAJumpNotYetListedIsDroppedByAnotherChoiceAndByTheVeil(t *testing.T) {
	d := atDesk(t)
	d.write(t, "2026-12-24.md", "一句\n")
	d.a.showReviews()
	d.wait()
	r := &d.a.reviews
	d.a.showReview("2026-01-01.md") // not listed, and no list to take it
	r.sel.Set("2026-12-24.md")
	d.a.chosen()
	if r.jump.Peek() != "" {
		t.Error("kept past another choice")
	}
	d.a.showReview("2026-01-01.md")
	d.a.toggleLook()
	if r.jump.Peek() != "" {
		t.Error("kept past the veil")
	}
}

func TestAJumpFromAPageNotYetBuiltScrollsTheList(t *testing.T) {
	d := atDesk(t)
	day := func(i int) string { return d.at.AddDate(0, 0, -1-i).Format(time.DateOnly) }
	for i := range 100 {
		d.write(t, day(i)+".md", "一句\n")
	}
	d.a.wantReviews() // as the daily chart does, for its dots
	d.wait()
	tt := ui.NewTester(d.a.mainView, 980, 600)
	tt.Advance(time.Second)
	d.a.showReview(day(16) + ".md")
	tt.Advance(time.Second)
	d.wait()
	tt.Advance(time.Second)
	if !inSight(tt, day(16)) {
		t.Error("not scrolled to", tt.Texts())
	}
}

func TestLeavingTheReviewsEndsAJumpStillToBeScrolledTo(t *testing.T) {
	// narrow is a small window that was gone to a review far down: the text is
	// on show, and the list that would scroll to it is not built.
	narrow := func(t *testing.T) (d *desk, tt *ui.Tester, far string, settle func()) {
		d = atDesk(t)
		day := func(i int) string { return d.at.AddDate(0, 0, -1-i).Format(time.DateOnly) }
		for i := range 100 {
			d.write(t, day(i)+".md", "一句\n")
		}
		d.a.wantReviews()
		d.wait()
		tt = ui.NewTester(d.a.mainView, 700, 600)
		settle = func() {
			tt.Advance(time.Second)
			d.wait()
			tt.Advance(time.Second)
		}
		settle()
		d.a.showReview(day(50) + ".md")
		settle()
		return d, tt, day(50), settle
	}
	t.Run("back to the list", func(t *testing.T) {
		_, tt, far, settle := narrow(t)
		tt.Key(0, ui.KeyEscape)
		settle()
		if !inSight(tt, far) {
			t.Error("not scrolled to", tt.Texts())
		}
	})
	t.Run("the side bar", func(t *testing.T) {
		d, tt, far, settle := narrow(t)
		d.a.pickFilter("all", false)
		settle()
		d.a.openCode("sh600519")
		settle()
		d.a.showReviews()
		settle()
		if inSight(tt, far) || !inSight(tt, d.at.AddDate(0, 0, -1).Format(time.DateOnly)) {
			t.Error("pulled to the old one", tt.Texts())
		}
	})
	t.Run("a notice clicked", func(t *testing.T) {
		d, _, _, _ := narrow(t)
		done := make(chan struct{})
		// The window it opens is closed before it can clear anything itself.
		mygo.RunOnMain(func() {
			defer close(done)
			d.a.reveal("sh600519")
			if d.a.reviews.on.Peek() || d.a.reviews.jump.Peek() != "" {
				t.Error("still on the way", d.a.reviews.jump.Peek())
			}
			d.a.window.Close()
		})
		<-done
	})
}
