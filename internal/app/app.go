// Package app is the application: its menu bar item, panels and windows.
package app

import (
	_ "embed"
	"flag"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/alert"
	"leek-desktop/internal/logs"
	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/review"
	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

const (
	panelWidth  = 344
	panelHeight = 470
	hideKey     = "Ctrl+Alt+H"
	lookKey     = "Ctrl+Alt+M"
	showKey     = "Ctrl+Alt+P"
	prevKey     = "Ctrl+Alt+,"
	nextKey     = "Ctrl+Alt+."
	ratesEvery  = time.Hour
	// How long a title picked by hand shows though its market is closed.
	titleFor = 10 * time.Second
	// How long a title says whose it is after a step to another.
	nameFor    = 2 * time.Second
	ratesRetry = 10 * time.Minute
	ratesFile  = "rates.json"
)

// trayIcon is black on transparent for macOS to tint, two pixels a point.
//
//go:embed tray.png
var trayIcon []byte

// Set by the smoke build, to run the app against a broken network.
var (
	transport = http.RoundTripper(netproxy.Transport())
	// A focusable panel closes at once unless the user opened it.
	focusable = true
	onReady   = func(*app) {}
	onNotify  = func(title, body string, err error) {}
	// Swapped by tests, which have no dialog of the system's.
	askSave = mygo.Dialog.Save
	// Swapped by tests, which take no key of the system's.
	registerKey = mygo.GlobalShortcut.Register
)

// say is a message still to be put into the words of a look.
type say func(look.Look) string

func saying(err error) say { return func(l look.Look) string { return l.Error(err) } }

// app is read and changed on the main thread only.
type app struct {
	quotes *quote.Store
	data   *store.Store

	// What the views show.
	saved   *ui.Signal[store.Data] // a copy of data's
	layout  *ui.Memo[store.Data]   // unnamed, changed only when it is
	undo    *ui.Signal[*undone]    // nil but after a restore
	dragged *ui.Signal[*dragUndo]  // nil but after a drag left the sorted list
	// keptScroll is where the list a drag was dropped on is scrolled, for the
	// one the write makes.
	keptScroll *ui.ScrollState
	prices     *ui.Signal[map[string]quote.Quote]
	market     *ui.Signal[map[string]quote.Quote] // of the indexes, apart from what is listed
	series     *ui.Signal[map[string]quote.Series]
	rates      *ui.Signal[quote.Rates]
	problem    *ui.Signal[say] // why changes are not on disk, nil if they are
	taken      *ui.Signal[say] // a shortcut that could not be had

	edit     editor
	sort     sorting // of the main window's list
	side     sorting // of the small and the floating panel
	by       *ui.Memo[int]
	later    func(time.Duration, func())
	listSeen func() bool // the main window is showing
	updating updating
	upd      *ui.Signal[updateView]

	tray      *mygo.Tray
	panel     *mygo.Window // nil while closed
	window    *mygo.Window // nil while closed
	float     *mygo.Window // nil while off the screen
	state     floatState
	over      *ui.Signal[bool]   // the pointer is on the floating panel
	floatTall int                // the height last given to the floating panel
	percent   *ui.Signal[string] // the opacity just set, "" later
	hovers    int                // to drop a lift that the pointer has left
	fades     int                // to write only the last of a drag
	timer     *time.Timer
	release   func() // of Power.KeepRunning, nil while idle
	// onMain runs a function on the main thread.
	onMain func(func())
	now    func() time.Time // the menu bar's clock
	titled time.Time        // until when it shows a closed market
	named  time.Time        // until when it begins with the name

	// Set by the hide shortcut, with what to bring back.
	hidden, restorePanel, restoreWindow, restoreFloat bool

	shortcuts []string        // registered
	stepKeys  [2]string       // those for the previous and next code, "" if not had
	fetching  map[string]bool // series being asked for
	minutes   minuteCache
	slot      chan struct{} // one request for a series at a time
	abbrTried map[string]bool

	reviews reviewsState
	account accounts
	sync    syncing
	screen  syncScreen
	// swapped counts the times the sync has changed the lists.
	swapped *ui.Signal[int]
	// rowHolds numbers the rows made, for rowHold.
	rowHolds int

	kline klines
	drawn *ui.Signal[int] // of the candles taken in
	shows func() bool     // there is a chart to ask for

	listOn   bool        // the main window has its list, not put away
	onScreen func() bool // there is a main window in sight
	// When each index was last asked for.
	indexAsked map[string]time.Time

	settingsPath string // VS Code's, to import from
	logDir       string // "" logs nowhere but to stderr
	picking      bool   // the system's file dialog is up
	unsaved      bool   // the data in memory is not the data on disk

	judge alert.Judge
	muted *ui.Signal[bool] // notifications do not get through

	ratesAsked    time.Time
	fetchingRates bool
}

func newApp(quotes *quote.Store, data *store.Store) *app {
	a := &app{
		quotes: quotes, data: data, edit: newEditor(), sort: newSorting(), side: newSorting(),
		saved:        ui.NewSignalFunc(data.Clone(), nil),
		undo:         ui.NewSignal[*undone](nil),
		dragged:      ui.NewSignal[*dragUndo](nil),
		prices:       ui.NewSignalFunc(map[string]quote.Quote{}, nil),
		market:       ui.NewSignalFunc(map[string]quote.Quote{}, nil),
		series:       ui.NewSignalFunc(map[string]quote.Series{}, nil),
		rates:        ui.NewSignalFunc(quote.Rates{}, nil),
		problem:      ui.NewSignalFunc(say(nil), nil),
		muted:        ui.NewSignal(false),
		over:         ui.NewSignal(false),
		percent:      ui.NewSignal(""),
		upd:          ui.NewSignal(updateView{}),
		taken:        ui.NewSignalFunc(say(nil), nil),
		onMain:       mygo.RunOnMain,
		now:          time.Now,
		settingsPath: vscode.DefaultPath(),
		drawn:        ui.NewSignal(0),
		indexAsked:   map[string]time.Time{},
		fetching:     map[string]bool{}, slot: make(chan struct{}, 1), abbrTried: map[string]bool{},
		reviews: newReviews(filepath.Join(data.Dir(), "reviews")),
		account: newAccounts(),
		sync:    newSyncing(),
		screen:  newSyncScreen(),
		swapped: ui.NewSignal(0),
	}
	if data.Broken != nil {
		a.problem.Set(saying(data.Broken))
	}
	a.later = func(d time.Duration, fn func()) {
		time.AfterFunc(d, func() { a.onMain(fn) })
	}
	a.by = ui.NewMemo(func() int { return direction(a.saved.Get().Sort) })
	a.layout = ui.NewMemoFunc(a.unnamed, func(x, y store.Data) bool { return reflect.DeepEqual(x, y) })
	a.prices.Set(a.latest())
	a.market.Set(a.indexQuotes())
	a.onScreen = func() bool { return a.window != nil && !a.hidden }
	a.listSeen = func() bool { return a.window != nil && a.window.IsVisible() }
	a.readMinutes()
	a.readCandles()
	a.shows = a.chartShown
	var rates quote.Rates
	if data.ReadCache(ratesFile, &rates) {
		a.rates.Set(rates)
	}
	return a
}

// look is the look chosen, as the menu bar and native menus show it.
func (a *app) look() look.Look { return look.Look{Veiled: !a.data.Plain} }

// unnamed is the data as the views lay themselves out by it: all but the names
// given while veiled, which are written one at a time as codes are added, and
// would remake what is under the pointer, losing the click. Whatever shows a
// name reads it from saved.
func (a *app) unnamed() store.Data {
	data := a.saved.Get()
	data.Aliases = nil
	data.Sort = "" // read through by, or the head is made anew with the window
	// Nothing shows these, and they change with a save or with the sync.
	data.Fresh, data.Link = false, ""
	return data
}

// viewLook is the look of a window: holding Option shows what is real for as
// long as the window has the keyboard. Elsewhere there is no such peek: the
// Alt of Alt+Tab would flash the real names.
func (a *app) viewLook(c *ui.Context) look.Look {
	data := a.layout.Get()
	peek := look.Mac && c.Modifiers()&ui.Alt != 0 && c.WindowActive().Get()
	return look.Look{Veiled: !data.Plain && !peek}
}

// latest is what is known of everything listed.
func (a *app) latest() map[string]quote.Quote {
	codes := a.data.Codes()
	out := make(map[string]quote.Quote, len(codes))
	for _, q := range a.quotes.Snapshot(codes) {
		out[q.Code] = q
	}
	return out
}

// quoteOf is the quote of code, or a blank one before the first answer.
func quoteOf(prices map[string]quote.Quote, code string) quote.Quote {
	if q, ok := prices[code]; ok {
		return q
	}
	return quote.Quote{Code: code, Name: code}
}

func (a *app) title() string {
	switch {
	case a.hidden:
		return ""
	case a.data.MenuBar == "":
		return look.AppName
	}
	q := a.quotes.Snapshot([]string{a.data.MenuBar})[0]
	if now := a.now(); a.data.QuietClosed && !now.Before(a.titled) && quote.Closed(q.Code, now, q.Time) {
		return "" // the icon alone
	}
	l := a.look()
	if !a.now().Before(a.named) {
		return l.Tray(q)
	}
	if q.Name == "" {
		q.Name = q.Code
	}
	return l.Title(q, a.data.Aliases[q.Code]) + " " + l.Tray(q)
}

// step puts the code before or after the one in the menu bar there, going
// around what the panels show.
func (a *app) step(by int) {
	codes := a.data.PanelCodes()
	if a.hidden || len(codes) == 0 {
		return
	}
	// With no panel to hold the order it is taken here, but not between one
	// press of the key and the next.
	if a.side.lists == 0 && a.now().Sub(a.side.touched) >= resortEvery {
		a.resortSide()
	}
	codes = project(codes, a.side.order.Peek(), a.data.Top, direction(a.data.Sort))
	i := slices.Index(codes, a.data.MenuBar)
	if i >= 0 {
		i = (i + by + len(codes)) % len(codes)
	}
	// Before pin, which has the orders looked at again.
	a.side.touched = a.now()
	a.named = a.now().Add(nameFor)
	time.AfterFunc(nameFor, func() { a.onMain(a.retitle) })
	a.pin(codes[max(0, i)])
}

// showTitle has the title show for a while though the market is closed, or
// picking another code would look like nothing.
func (a *app) showTitle() {
	a.titled = a.now().Add(titleFor)
	time.AfterFunc(titleFor, func() { a.onMain(a.retitle) })
}

func (a *app) retitle() {
	if a.tray == nil {
		return
	}
	a.tray.SetTitle(a.title())
	// Only macOS shows a title beside the icon.
	if !look.Mac {
		a.tray.SetToolTip(a.tip())
	}
}

// tip is what hovering over the icon says where there is no title.
func (a *app) tip() string {
	if t := a.title(); t != "" {
		return t
	}
	return look.AppName
}

// wake draws the open windows again.
func (a *app) wake() {
	a.fitFloat()
	for _, w := range []*mygo.Window{a.panel, a.window, a.float} {
		if w != nil {
			w.Update(func() {})
		}
	}
}

// update shows what the quote store has now.
func (a *app) update() {
	a.retitle()
	prices := a.latest()
	a.prices.Set(prices)
	a.market.Set(a.indexQuotes())
	a.settled()
	// The price polled anyway carries each series on, a point a minute.
	series := maps.Clone(a.series.Peek())
	for code, q := range prices {
		if next := series[code].Extend(q); len(next.Prices) > 0 {
			series[code] = next
		}
	}
	a.series.Set(series)
	a.fetchRates(time.Now())
	a.checkAlerts(a.quotes.Snapshot(a.data.Codes()))
	a.wake()
}

// ratesDue reports whether a holding needs rates and it is time to ask: once
// an hour, or sooner after a failure.
func (a *app) ratesDue(now time.Time) bool {
	if a.fetchingRates || now.Sub(a.ratesAsked) < ratesRetry || now.Sub(a.rates.Peek().Fetched) < ratesEvery {
		return false
	}
	for code := range a.data.Holdings {
		if c := a.prices.Peek()[code].Currency; c != "" && c != "CNY" {
			return true
		}
	}
	return false
}

func (a *app) fetchRates(now time.Time) {
	if a.timer == nil || !a.ratesDue(now) {
		return
	}
	a.fetchingRates, a.ratesAsked = true, now
	go func() {
		rates, err := a.quotes.Rates()
		a.onMain(func() { a.gotRates(rates, err) })
	}()
}

// gotRates takes in rates. A failure leaves the ones there were.
func (a *app) gotRates(rates quote.Rates, err error) {
	a.fetchingRates = false
	if err != nil {
		return
	}
	a.rates.Set(rates)
	if err := a.data.WriteCache(ratesFile, rates); err != nil {
		log.Print(err)
	}
	a.wake()
}

// pace is how long until the next fetch, going by what is listed alone.
func (a *app) pace(now time.Time) time.Duration {
	codes := a.data.Codes()
	if !a.quotes.Loaded(codes) {
		return quote.Busy
	}
	return quote.Interval(codes, now)
}

// tick fetches and sets the time of the next one.
func (a *app) tick() {
	// Also after a sleep, which timers do not count.
	a.syncSoon()
	if a.timer == nil {
		return // not running, as in most tests
	}
	codes := a.data.Codes()
	// The indexes in sight go along, and count for nothing else.
	asked := slices.Clone(codes)
	for _, code := range a.marketCodes() {
		a.indexAsked[code] = a.now()
		if !slices.Contains(codes, code) {
			asked = append(asked, code)
		}
	}
	a.quotes.Refresh(asked, func() { a.onMain(a.update) })
	d := a.pace(time.Now())
	// App Nap would stretch the 5 seconds, with no window in sight.
	if d == quote.Busy && a.release == nil {
		a.release = mygo.Power.KeepRunning("Refreshing")
	} else if d != quote.Busy && a.release != nil {
		a.release()
		a.release = nil
	}
	// With nothing answering, only this puts the title away at the close.
	a.retitle()
	a.fetchSeries()
	a.fetchCandles()
	a.checkDue(time.Now())
	a.checkAccount(time.Now())
	a.timer.Reset(d)
}

// restore goes back to the backup of a data file that cannot be taken.
func (a *app) restore() {
	a.syncReplacing()
	if err := a.data.Restore(); err != nil {
		a.edit.note.Set(saying(err))
		return
	}
	a.unsaved = false
	a.syncSaved()
	a.problem.Set(nil)
	a.saved.Set(a.data.Clone())
	a.undo.Set(nil)
	a.dragged.Set(nil)
	a.closeDetail()
	a.applyMode()
	a.applyLook()
	a.applyProtection()
	a.applyFloat()
	if a.look().Veiled {
		mygo.ClearNotifications()
	}
	if a.tray != nil {
		a.registerShortcuts()
	}
	a.update()
	a.resortAll()
	a.tick()
	a.backfill()
}

// backfill gives a name to what has none: a word at once, or for A shares and
// Hong Kong the abbreviation, looked up one at a time. A lookup that fails is
// tried again the next time the app runs.
func (a *app) backfill() {
	named := false
	var ask string
	for _, code := range a.data.Codes() {
		if a.data.Aliases[code] != "" {
			continue
		}
		if m := look.Market(code); m != "a" && m != "hk" {
			autoName(&a.data.Data, code, "")
			named = true
		} else if ask == "" && !a.abbrTried[code] {
			ask = code
		}
	}
	if named {
		a.write()
	}
	if ask == "" {
		return
	}
	a.abbrTried[ask] = true
	go func() {
		abbr, err := a.quotes.Abbr(ask)
		a.onMain(func() {
			if err == nil && a.data.Aliases[ask] == "" {
				autoName(&a.data.Data, ask, abbr)
				a.write()
			}
			a.backfill()
		})
	}()
}

// autoName stores the abbreviation as the name of code, or picks a word if
// there is none that will do.
func autoName(d *store.Data, code, abbr string) {
	if abbr != "" && d.SetAlias(code, look.Unique(code, abbr, d.Aliases)) == nil {
		return
	}
	_ = d.SetAlias(code, look.PickAlias(code, d.Aliases)) // a word is always in form
}

// togglePanel opens or closes the small panel under the icon.
func (a *app) togglePanel() {
	if a.panel != nil {
		a.panel.Close()
		return
	}
	a.side.inside = false
	a.resortSide()
	a.panel = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:      a.tray,
		Placement: mygo.PlacementBottom,
		Gap:       4,
		Width:     panelWidth,
		Height:    panelHeight,
		Focusable: focusable,
		Shadow:    true,
		Popover:   true,
		Content:   ui.View(a.panelView),
	})
	a.panel.SetContentProtection(!a.data.Unprotected)
	w := a.panel
	w.OnClosed(func() {
		if a.panel == w {
			a.panel, a.side.inside, a.side.pressed = nil, false, false
			a.edit.choosing.Set(false)
		}
	})
	a.fetchSeries()
}

// open shows the main window. Closing it leaves the app in the menu bar.
func (a *app) open() {
	if a.hidden {
		a.toggleHidden()
	}
	if a.window == nil {
		// Elsewhere the window buttons would sit over the detail.
		bar := mygo.TitleBarDefault
		if look.Mac {
			bar = mygo.TitleBarHiddenInset
		}
		a.window = mygo.NewWindow(mygo.WindowOptions{
			Title:             look.AppName,
			Width:             980,
			Height:            600,
			MinWidth:          600,
			MinHeight:         540,
			TitleBarStyle:     bar,
			ContentProtection: !a.data.Unprotected,
			Content:           ui.View(a.mainView),
		})
		a.window.OnClosed(func() {
			a.window, a.sort.inside, a.listOn = nil, false, false
			a.sort.held, a.sort.pressed = false, false
			a.syncWindowClosed()
			a.dropReviews()
			a.closeDetail()
		})
		// Back from minimised, or from being hidden, by whatever way.
		a.window.OnShow(func() { a.retry(&a.sort); a.syncOpened() })
		a.window.OnRestore(func() { a.retry(&a.sort); a.syncOpened() })
		// They may have been written in the meantime.
		a.window.OnFocus(a.focused)
		a.edit.period.Set(live)
		a.resort() // the order stays over a closed window, taken anew
		a.wantMarket()
		if a.reviews.on.Peek() {
			a.refreshReviews() // closing cut short whatever was being read
		}
	} else {
		a.window.Restore()
		a.window.Show()
		a.window.Focus()
		a.retry(&a.sort)
		a.wantMarket()
	}
	mygo.App.Focus() // an app without a Dock icon stays behind otherwise
	a.fetchSeries()
	a.fetchCandles() // back in sight, it need not wait for the next quotes
	a.syncOpened()
}

// focused is the main window taking the keyboard.
func (a *app) focused() {
	if a.reviews.used {
		a.refreshReviews()
	}
}

// reveal opens the window on code, under the filter chosen if it lists it.
func (a *app) reveal(code string) {
	a.open()
	// A notice may be clicked long after its code was taken off.
	if !slices.Contains(a.data.Codes(), code) {
		return
	}
	if !slices.Contains(shown(a.data.Data, filterOf(a.data.Data, a.edit.filter.Peek())), code) {
		a.edit.filter.Set("all")
		a.resort()
	}
	a.leaveReviews()
	a.openCode(code)
	a.wake()
}

// toggleHidden puts everything out of sight but a bare menu bar icon, or
// brings back what was there.
func (a *app) toggleHidden() {
	a.hidden = !a.hidden
	if a.hidden {
		mygo.ClearNotifications()
		a.restorePanel = a.panel != nil
		a.restoreWindow = a.window != nil && a.window.IsVisible()
		a.restoreFloat = a.float != nil
		a.state.Hidden, a.state.Shown = true, a.restoreFloat
		a.closeFloat()
		if a.panel != nil {
			a.panel.Close()
		}
		switch {
		case a.window == nil:
		case a.picking:
			// A hidden window keeps its file dialog, which then never comes
			// back and blocks the next one: closing the window ends it.
			a.window.Close()
		default:
			a.window.Hide()
		}
	} else {
		a.state.Hidden = false
		if a.restoreFloat && a.data.Pinned {
			a.showFloat()
		}
		if a.restoreWindow {
			a.open()
		}
		if a.restorePanel && a.panel == nil && !a.data.Pinned {
			a.togglePanel()
		}
	}
	a.keepFloat()
	a.retitle()
}

func (a *app) toggleLook() {
	// Whoever switches has found out how.
	a.save(func(d *store.Data) error { d.Plain, d.Hint = !d.Plain, false; return nil })
	a.applyLook()
	if a.look().Veiled {
		mygo.ClearNotifications()
	}
}

// applyLook puts what is not drawn by the views into the look: the menus
// and fields of the system follow the app's language.
func (a *app) applyLook() {
	if !a.data.Plain {
		a.forgetNotices()
		a.forgetReviews()
		a.cancelSignIn()
	}
	if a.look().Veiled {
		a.closeSyncScreen()
	}
	// A field filled in while not veiled would stay readable.
	a.edit.naming.Set(false)
	// Nor what was typed or picked there.
	if a.look().Veiled {
		a.clearSearch()
		a.clearBought()
		a.edit.holdingWay.Set(0)
		a.edit.note.Set(nil)
		a.edit.importing.Set(false)
		a.edit.plan.Set(nil)
		a.edit.restoring.Set(false)
		a.edit.backup.Set(nil)
		a.edit.settings.Set(false)
	}
	a.edit.holding.Set(false)
	a.edit.ruling.Set(false)
	if a.tray == nil {
		return
	}
	if a.look().Veiled {
		mygo.App.SetLocale("en")
	} else {
		mygo.App.SetLocale("zh-CN")
	}
	a.retitle()
}

func (a *app) applyProtection() {
	for _, w := range []*mygo.Window{a.panel, a.window, a.float} {
		if w != nil {
			w.SetContentProtection(!a.data.Unprotected)
		}
	}
}

func keyOr(key, fallback string) string {
	if key == "" {
		return fallback
	}
	return key
}

// registerShortcuts takes the global shortcuts anew.
func (a *app) registerShortcuts() {
	for _, key := range a.shortcuts {
		mygo.GlobalShortcut.Unregister(key)
	}
	a.shortcuts, a.stepKeys = nil, [2]string{}
	a.taken.Set(nil)
	// The keys chosen by hand, and those of the three there have long been.
	chosen := []string{
		keyOr(a.data.HideKey, hideKey), keyOr(a.data.LookKey, lookKey), keyOr(a.data.ShowKey, showKey),
		a.data.PrevKey, a.data.NextKey,
	}
	for _, s := range []struct {
		key, fallback string
		fn            func()
	}{
		// Of two set alike the first wins: a key chosen before there was a
		// panel has to go on hiding.
		{a.data.HideKey, hideKey, a.toggleHidden},
		{a.data.LookKey, lookKey, func() { a.toggleLook(); a.wake() }},
		{a.data.ShowKey, showKey, a.summon},
		{a.data.PrevKey, prevKey, func() { a.step(-1) }},
		{a.data.NextKey, nextKey, func() { a.step(1) }},
	} {
		// Of a default the user never asked for, nothing is said if the
		// key is taken, by another of the app's or by another program.
		unasked := s.key == "" && (s.fallback == prevKey || s.fallback == nextKey)
		if unasked && slices.Contains(chosen, s.fallback) {
			continue
		}
		key := keyOr(s.key, s.fallback)
		if err := registerKey(key, s.fn); err != nil {
			log.Print(err)
			if !unasked {
				a.taken.Set(func(l look.Look) string { return l.Taken(key) })
			}
			continue
		}
		a.shortcuts = append(a.shortcuts, key)
		switch s.fallback {
		case prevKey:
			a.stepKeys[0] = key
		case nextKey:
			a.stepKeys[1] = key
		}
	}
}

func (a *app) menu() *mygo.Menu {
	w := a.look().Words()
	item := func(label string, fn func()) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) { fn() }}
	}
	keyed := func(label, key string, fn func()) *mygo.MenuItem {
		m := item(label, fn)
		m.Accelerator = key
		return m
	}
	items := []*mygo.MenuItem{
		item(w.Dashboard, a.open),
		item(w.OpenPanel, a.summon),
		keyed(w.ToggleLook, keyOr(a.data.LookKey, lookKey), func() { a.toggleLook(); a.wake() }),
		keyed(w.HideAll, keyOr(a.data.HideKey, hideKey), a.toggleHidden),
		mygo.Separator(),
		keyed(w.PrevCode, a.stepKeys[0], func() { a.step(-1) }),
		keyed(w.NextCode, a.stepKeys[1], func() { a.step(1) }),
		mygo.Separator(),
	}
	// Only with something to do about an update.
	if label, fn := a.updateAction(a.look()); label != "" && !a.hidden {
		line := item(label, fn)
		if fn == nil {
			line = &mygo.MenuItem{Label: label, Disabled: true}
		}
		items = append(items, line)
	}
	return mygo.NewMenu(append(items, item(w.Quit, mygo.App.Quit)))
}

func (a *app) ready() {
	var err error
	a.tray, err = mygo.NewTray(mygo.TrayOptions{
		Icon:            trayIcon,
		IconIsTemplate:  true,
		ToolTip:         look.AppName,
		MonospacedTitle: true,
	})
	if err != nil {
		log.Fatal("tray: ", err)
	}
	if runtime.GOOS == "linux" {
		a.tray.SetMenu(a.menu()) // AppIndicator tells nothing of clicks
	} else {
		a.tray.OnClick(a.summon)
		a.tray.OnRightClick(func() {
			if a.panel != nil {
				a.panel.Close()
			}
			// Only for this popup, so that clicks keep toggling the panel.
			a.tray.SetMenu(a.menu())
			defer a.tray.SetMenu(nil)
			a.tray.PopUpMenu()
		})
	}
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.quit()
		a.tray.Destroy()
	})
	mygo.Power.OnResume(func() { a.onMain(a.tick) })
	mygo.Screen.OnDisplaysChanged(func() { a.onMain(a.replaceFloat) })
	a.timer = time.AfterFunc(time.Hour, func() { a.onMain(a.tick) })
	a.applyMode()
	a.applyLook()
	a.startFloat()
	a.registerShortcuts()
	a.update()
	a.startUpdates()
	a.startAccount()
	a.tick()
	a.backfill()
}

// quit keeps what is only in memory.
func (a *app) quit() {
	a.closeSyncDelete()
	a.stopSync()
	a.flush()
	a.keepMinutes()
	a.keepFloat()
	// Last, as it may wait.
	a.closeAccount()
}

// The events that ask for the window, apart so that tests can send them.
var (
	// onActivate hears the icon of a running app opened again on macOS, from
	// Finder or the Launchpad. Clicks in the app, on the menu bar icon and
	// global shortcuts do not count.
	onActivate          = func(fn func()) { mygo.App.OnActivate(func(bool) { fn() }) } // the floating panel counts as a visible window
	onSecondInstance    = func(fn func()) { mygo.App.OnSecondInstance(func([]string, string) { fn() }) }
	onNotificationClick = func(fn func(id string)) { mygo.App.OnNotificationClick(fn) }
)

// launch is what brings the window up.
type launch struct {
	app     *app   // nil until ready
	clicked string // the notification clicked before that
}

func listen() *launch {
	l := &launch{}
	reopen := func() {
		if l.app != nil {
			l.app.open()
		}
	}
	onActivate(reopen)
	onSecondInstance(reopen)
	// A click may be what launched the app, and comes before it is ready.
	onNotificationClick(func(id string) {
		if l.app == nil {
			l.clicked = id
			return
		}
		l.app.showNotified(id)
	})
	return l
}

// ready opens the window of an app that was started by hand, which also ends
// everything being hidden. One started at login shows only its icon, unless
// there is a problem to tell of.
func (l *launch) ready(a *app, atLogin bool) {
	l.app = a
	switch {
	case l.clicked != "":
		a.showNotified(l.clicked)
	case !atLogin || a.data.Broken != nil:
		a.open()
	}
}

// dataNamed is what -data names, "" for none.
func dataNamed(args []string) string {
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("data", "", "")
	// The system may add arguments of its own, which are no concern.
	_ = flags.Parse(args)
	return *dir
}

// dataDir is what -data names, or else a directory of the user's settings.
func dataDir(args []string) (string, error) {
	if dir := dataNamed(args); dir != "" {
		return dir, nil
	}
	config, err := os.UserConfigDir()
	return filepath.Join(config, "pulse"), err
}

// claim takes the lock that keeps a second copy from overwriting the data,
// and names the app. The lock and the updater's note of a version put back go
// by the name, so both stay under the one older versions have.
func claim() bool {
	mygo.App.SetName(look.DiskName)
	if !mygo.App.RequestSingleInstanceLock() {
		return false
	}
	config, err := os.UserConfigDir()
	if err != nil {
		log.Print(err)
		return true // the old name stays, and so do the paths
	}
	mygo.App.SetPath(mygo.PathUserData, filepath.Join(config, look.DiskName))
	mygo.App.SetName(look.AppName)
	return true
}

// Run runs the app until it quits.
func Run() {
	if !claim() {
		return
	}
	logDir, err := mygo.App.Path(mygo.PathLogs)
	if err == nil {
		// The file says when itself. It goes first: it never fails, and
		// Windows may have no stderr.
		log.SetFlags(0)
		log.SetOutput(io.MultiWriter(logs.New(logDir), os.Stderr))
	} else {
		log.Print(err)
	}
	dir, err := dataDir(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	// The menu bar outlives every window.
	mygo.App.OnWindowAllClosed(func() {})
	l := listen()
	mygo.App.WhenReady(func() {
		data := store.Open(dir)
		client := &http.Client{Transport: transport}
		a := newApp(quote.New(client, data.SinaDown(), data.SetSinaDown), data)
		a.logDir = logDir
		if root, err := reviewsRoot(os.Args[1:], dir, runtime.GOOS, os.UserCacheDir); err == nil {
			a.reviews.lib = review.New(root, quote.Valid)
		} else {
			// Nowhere to keep them: none is kept beside data that may roam.
			log.Print("reviews: no local folder")
			a.reviews.lib = review.New("", quote.Valid)
		}
		a.ready()
		onReady(a)
		l.ready(a, mygo.App.WasOpenedAtLogin())
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
