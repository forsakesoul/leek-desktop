package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

// market answers with one A share at the price set.
type market struct{ price atomic.Value }

func (m *market) RoundTrip(*http.Request) (*http.Response, error) {
	f := make([]string, 33)
	for i := range f {
		f[i] = "0"
	}
	f[0], f[1], f[2], f[3], f[4], f[5], f[30], f[31] = "n", "10", "10", m.price.Load().(string), m.price.Load().(string), "10", "2026-12-25", "10:00:00"
	body := `var hq_str_sh600000="` + strings.Join(f, ",") + `";`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// lists is a backup of code, with rules it crosses at 11.5.
func lists(code string) *vscode.Backup {
	return &vscode.Backup{Data: store.Data{
		Stocks: []string{code}, FundGroups: []store.Group{},
		Alerts: store.Alerts{Rules: map[string][]store.Rule{code: {{Target: 11}, {Change: true, Target: 5}}}},
	}}
}

// A code back on the list after a while is seen afresh: its old price is
// nothing to have moved from, neither on a restore nor on its undo.
func TestARestoreSetsNoAlertOff(t *testing.T) {
	defer func(was func(string, string, error)) { onNotify = was }(onNotify)
	told := make(chan string, 8)
	onNotify = func(_, body string, _ error) { told <- body }
	for _, way := range []string{"restore", "undo"} {
		feed := &market{}
		feed.price.Store("10")
		data := store.Open(t.TempDir())
		data.Stocks, data.FundGroups = []string{"sh600000"}, nil
		a := newApp(quote.New(&http.Client{Transport: feed}, false, nil), data)
		a.onMain = func(func()) {}
		round := func() {
			done := make(chan struct{}, 4)
			a.quotes.Refresh(a.data.Codes(), func() { done <- struct{}{} })
			<-done
			a.update()
		}
		a.write()
		round()
		if way == "restore" {
			a.change(func(d *store.Data) error { d.RemoveStock("sh600000"); return nil })
			a.edit.backup.Set(lists("sh600000"))
		} else {
			// The undo brings back what the restore took away.
			a.change(func(d *store.Data) error { d.Alerts = lists("sh600000").Data.Alerts; return nil })
			a.edit.backup.Set(lists("sz000001"))
		}
		a.applyRestore()
		feed.price.Store("11.5")
		if way == "undo" {
			a.undoRestore()
		}
		if !slices.Equal(a.data.Stocks, []string{"sh600000"}) {
			t.Fatal(way, a.data.Stocks)
		}
		a.update() // as before an answer
		round()
		select {
		case body := <-told:
			t.Errorf("%s: told %q", way, body)
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func TestUndoLastsUntilTheNextEdit(t *testing.T) {
	a := newTestApp(t)
	a.write()
	was := a.data.Data.Lists()
	restore := func() {
		t.Helper()
		a.edit.backup.Set(lists("sh600000"))
		a.applyRestore()
		if a.undo.Peek() == nil || !slices.Equal(a.data.Codes(), []string{"sh600000"}) || a.data.Plain {
			t.Fatal("not restored", a.data.Codes())
		}
	}
	restore()
	// Settings, the chart, the menu bar and names are no edit of the lists.
	for _, edit := range []func(*store.Data){
		func(d *store.Data) { d.Theme = "paper" }, func(d *store.Data) { d.NoChart = true },
		func(d *store.Data) { d.Alerts.Off = true }, func(d *store.Data) { d.MenuBar = "" },
		func(d *store.Data) { d.SetAlias("sh600000", "other") },
	} {
		a.save(func(d *store.Data) error { edit(d); return nil })
		if a.undo.Peek() == nil {
			t.Fatal("gone with", a.data.Data)
		}
	}
	a.undoRestore()
	if got := a.data.Data.Lists(); !slices.Equal(got.Stocks, was.Stocks) || got.MenuBar != was.MenuBar || got.Aliases["hk00700"] != "txkg" ||
		len(got.FundGroups) != 2 || a.undo.Peek() != nil || a.data.Theme != "paper" || !a.data.Alerts.Off || !a.data.NoChart {
		t.Errorf("undone to %+v", a.data.Data)
	}
	for name, edit := range map[string]func(*store.Data) error{
		"stock":   func(d *store.Data) error { return d.AddStock("sz000001") },
		"group":   func(d *store.Data) error { return d.AddGroup("g") },
		"holding": func(d *store.Data) error { d.SetHolding("sh600000", store.Holding{Quantity: 1, Cost: 1}); return nil },
		"rule":    func(d *store.Data) error { return d.AddRule("sh600000", store.Rule{Target: 99}) },
		"panel":   func(d *store.Data) error { d.Panel = []string{"sh600000"}; return nil },
	} {
		restore()
		a.change(edit)
		if a.undo.Peek() != nil {
			t.Error("still there after a", name)
		}
	}
	restore()
	a.edit.plan.Set(&vscode.Plan{HasStocks: true, Stocks: []string{"sz000001"}})
	a.applyImport()
	kept, _ := filepath.Glob(filepath.Join(a.data.Dir(), "data.json.before-import-*"))
	if a.undo.Peek() != nil || len(kept) != 1 {
		t.Error("after an import", kept)
	}
}

func TestAFailedWriteChangesNothing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("a folder cannot be made read only")
	}
	a := newTestApp(t)
	a.write()
	a.edit.backup.Set(lists("sh600000"))
	a.applyRestore()
	os.Chmod(a.data.Dir(), 0o500)
	defer os.Chmod(a.data.Dir(), 0o700)
	a.undoRestore()
	if a.undo.Peek() == nil || a.edit.undoNote.Peek() == nil || !slices.Equal(a.data.Codes(), []string{"sh600000"}) {
		t.Error("the undo is lost", a.data.Codes())
	}
	a.undo.Set(nil)
	a.edit.restoring.Set(true)
	a.edit.backup.Set(lists("sz000001"))
	a.applyRestore()
	if !a.edit.restoring.Peek() || a.edit.restoreNote.Peek() == nil || a.undo.Peek() != nil || !slices.Equal(a.data.Codes(), []string{"sh600000"}) {
		t.Error("half restored", a.data.Codes())
	}
}

func TestNothingIsBackedUpOfAFileThatCannotBeTaken(t *testing.T) {
	a := newTestApp(t)
	a.data.Broken = store.ErrDamaged
	defer func(was func(mygo.SaveDialogOptions) (string, error)) { askSave = was }(askSave)
	defer func(was func(mygo.OpenDialogOptions) ([]string, error)) { askOpen = was }(askOpen)
	askSave = func(mygo.SaveDialogOptions) (string, error) { t.Error("asked where to save"); return "", nil }
	askOpen = func(mygo.OpenDialogOptions) ([]string, error) { t.Error("asked for a file"); return nil, nil }
	for _, do := range []func(){a.exportBackup, a.openRestore} {
		a.edit.note.Set(nil)
		do()
		if a.picking || a.edit.note.Peek() == nil {
			t.Error("not said")
		}
	}
}

// From the settings to the file and back, by the buttons.
func TestBackUpAndRestoreByTheButtons(t *testing.T) {
	a := newTestApp(t)
	a.data.Plain = true
	a.data.SetHolding("sh600519", store.Holding{Quantity: 100, Cost: 1480})
	a.write()
	a.now = func() time.Time { return time.Date(2026, 12, 20, 21, 36, 0, 0, time.Local) }
	posted := make(chan func(), 64)
	a.onMain = func(f func()) { posted <- f }
	// Names looked up answer here too.
	run := func(done func() bool) {
		for !done() {
			(<-posted)()
		}
	}
	file := filepath.Join(t.TempDir(), "b.json")
	defer func(was func(mygo.SaveDialogOptions) (string, error)) { askSave = was }(askSave)
	defer func(was func(mygo.OpenDialogOptions) ([]string, error)) { askOpen = was }(askOpen)
	askSave = func(o mygo.SaveDialogOptions) (string, error) {
		if o.DefaultPath != "probelet-config-20261220.json" {
			t.Error("offered as", o.DefaultPath)
		}
		return file, nil
	}
	askOpen = func(mygo.OpenDialogOptions) ([]string, error) { return []string{file}, nil }
	tt := ui.NewTester(a.mainView, wideW, 1600)
	click := func(name string) {
		t.Helper()
		press(t, tt, name)
		tt.Advance(time.Second)
	}
	has := func(wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !tt.HasText(want) {
				t.Errorf("no %q in %q", want, tt.Texts())
			}
		}
	}
	a.openSettings()
	has("数据", "备份里有自选、持仓和提醒，别发给别人")
	click("导出备份…")
	run(func() bool { return !a.picking })
	a.edit.settings.Set(false)
	a.change(func(d *store.Data) error { d.RemoveStock("hk00700"); d.RemoveStock("usr_aapl"); return nil })
	a.openSettings()
	click("恢复备份…")
	run(func() bool { return !a.picking })
	tt.Advance(time.Second)
	has("恢复备份", "12-20 21:36 导出", "现在", "恢复后", "自选", "基金分组", "持仓", "提醒", "现有的持仓和提醒会整体换成备份里的。", "主题、快捷键和伪装状态不变。")
	if tt.HasText("恢复后会移除") {
		t.Error("nothing is taken away")
	}
	click("恢复")
	has("已恢复 12-20 21:36 的备份，再改动自选、持仓或提醒就不能撤回")
	if !slices.Contains(a.data.Stocks, "hk00700") {
		t.Fatal(a.data.Stocks)
	}
	click("撤回")
	if slices.Contains(a.data.Stocks, "hk00700") || tt.HasText("已恢复") {
		t.Error("not undone", a.data.Stocks)
	}

	// What a restore would take away is named, and counted only while veiled.
	a.change(func(d *store.Data) error { return d.AddStock("sz300750") })
	a.loadBackup(file)
	tt.Advance(time.Second)
	has("备份里没有sz300750，恢复后会移除。")
	a.data.Plain = false
	a.applyLook()
	tt.Advance(time.Second)
	if a.edit.restoring.Peek() || a.edit.backup.Peek() != nil {
		t.Error("the preview stays under the veil")
	}
	a.write()
	a.loadBackup(file) // as a dialog answered late
	tt.Advance(time.Second)
	has("Restore config", "Saved Dec 20, 21:36", "Now", "After", "1 of yours is not in the file and will be removed.")
	noneRevealing(t, "the veiled preview", tt.Texts())
	click("Restore")
	has("Config restored. Undo until the next edit.")
	noneRevealing(t, "the veiled banner", tt.Texts())
}

// What was said of the lists as they were goes with them.
func TestARestoreStartsTheWindowOver(t *testing.T) {
	a := newTestApp(t) // with the detail of sh600519 open
	a.write()
	a.edit.filter.Set("g0")
	a.abbrTried["gone"] = true
	a.edit.backup.Set(lists("sh600519"))
	a.applyRestore()
	if a.edit.filter.Peek() != "all" || a.edit.opened.Peek() != "" || a.abbrTried["gone"] {
		t.Error(a.edit.filter.Peek(), a.edit.opened.Peek(), a.abbrTried)
	}
	// The data file's own backup is another way back, with nothing to undo.
	if a.undo.Peek() == nil {
		t.Fatal("no undo")
	}
	a.write() // .bak now lists the same, so only going back to it takes the undo
	a.restore()
	if a.undo.Peek() != nil {
		t.Error("an undo of what is no longer there")
	}
}

func TestAnUnnamedCodeIsListedByItsCode(t *testing.T) {
	a := newTestApp(t)
	a.data.Stocks, a.data.FundGroups = []string{"sh600519"}, nil
	a.prices.Set(map[string]quote.Quote{"sh600519": {Code: "sh600519"}})
	if got := a.removed(a.look(), store.Data{}); !slices.Equal(got, []string{"sh600519"}) {
		t.Errorf("%q", got)
	}
}

// A name as long as the system allows has no room for one beside it, which
// is how this tells that none was made.
func TestAnExportMakesNoSecondFile(t *testing.T) {
	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), strings.Repeat("a", 250)+".json")
	defer func(was func(mygo.SaveDialogOptions) (string, error)) { askSave = was }(askSave)
	askSave = func(mygo.SaveDialogOptions) (string, error) { return path, nil }
	done := make(chan func(), 1)
	a.onMain = func(fn func()) { done <- fn }
	a.exportBackup()
	(<-done)()
	if _, err := os.Stat(path); err != nil || a.edit.backupNote.Peek() != nil {
		t.Fatal("not written", err)
	}
}
