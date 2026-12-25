package app

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/egoist/mygo"
)

// heard is what listen registered, for a test to send.
type heard struct {
	activate, second func()
	click            func(id string)
}

func listening(t *testing.T) (*launch, *heard) {
	h := &heard{}
	was1, was2, was3 := onActivate, onSecondInstance, onNotificationClick
	onActivate = func(fn func()) { h.activate = fn }
	onSecondInstance = func(fn func()) { h.second = fn }
	onNotificationClick = func(fn func(string)) { h.click = fn }
	t.Cleanup(func() { onActivate, onSecondInstance, onNotificationClick = was1, was2, was3 })
	return listen(), h
}

func shownWindow(a *app) bool { return a.window != nil && a.window.IsVisible() }

func TestWhatAStartShows(t *testing.T) {
	for name, c := range map[string]struct {
		atLogin, hidden, broken bool
		window, stillHidden     bool
	}{
		"by hand":                     {window: true},
		"by hand after hiding all":    {hidden: true, window: true},
		"at login":                    {atLogin: true},
		"at login after hiding all":   {atLogin: true, hidden: true, stillHidden: true},
		"at login with a broken file": {atLogin: true, broken: true, window: true},
	} {
		t.Run(name, func(t *testing.T) {
			l, _ := listening(t)
			a, on, _ := running(t, func() *app {
				a := newTestApp(t)
				if c.hidden {
					if err := a.data.WriteCache(floatFile, floatState{Hidden: true}); err != nil {
						t.Error(err)
					}
				}
				if c.broken {
					a.data.Broken = os.ErrInvalid
				}
				return a
			})
			on(func() { l.ready(a, c.atLogin) })
			on(func() {
				if shownWindow(a) != c.window || a.hidden != c.stillHidden {
					t.Errorf("window %v, hidden %v", shownWindow(a), a.hidden)
				}
			})
		})
	}
}

// Opening the icon again brings the window, whatever else is up.
func TestTheIconOpenedAgain(t *testing.T) {
	l, h := listening(t)
	a, on, _ := running(t, func() *app { return newTestApp(t) })
	h.activate() // before the app is ready: nothing to open yet
	on(func() { l.ready(a, true) })
	for name, send := range map[string]func(){"activated": h.activate, "second instance": h.second} {
		on(func() {
			a.setPinned(true, false) // a window that is not the main one
			send()
			if !shownWindow(a) {
				t.Errorf("%s: no window", name)
			}
			a.window.Close()
		})
		on(func() {
			a.setPinned(false, false)
			a.toggleHidden()
			send()
			if !shownWindow(a) || a.hidden {
				t.Errorf("%s from hidden: window %v, hidden %v", name, shownWindow(a), a.hidden)
			}
			a.window.Close()
		})
		on(func() {})
	}
	// What is done on the icon of the menu bar or with a shortcut is not that.
	on(func() {
		a.summon()
		a.summon()
		a.setPinned(true, false)
		a.summon()
		a.toggleHidden()
		a.summon()
		if a.window != nil {
			t.Error("the main window came up unasked")
		}
	})
}

// A click on a notification that launched the app opens one window, on what it
// was about.
func TestLaunchedByANotification(t *testing.T) {
	l, h := listening(t)
	h.click("hk00700/falsefalse400")
	a, on, _ := running(t, func() *app { return newTestApp(t) })
	on(func() { l.ready(a, false) })
	on(func() {
		if !shownWindow(a) || a.edit.selected.Peek() != "hk00700" {
			t.Errorf("selected %q", a.edit.selected.Peek())
		}
		var first *mygo.Window = a.window
		h.activate() // the system may send both
		if a.window != first || a.edit.selected.Peek() != "hk00700" {
			t.Error("a second action")
		}
	})
}

// Without it the Dock shows an icon until the app is running.
func TestTheBundleKeepsOutOfTheDock(t *testing.T) {
	b, err := os.ReadFile("../../mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		MacOS struct {
			InfoPlist struct{ LSUIElement bool }
		}
	}
	if err := json.Unmarshal(b, &config); err != nil || !config.MacOS.InfoPlist.LSUIElement {
		t.Error("no LSUIElement", err)
	}
}
