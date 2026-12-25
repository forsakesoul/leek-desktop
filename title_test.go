package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
)

func TestTheIconAloneWhileClosed(t *testing.T) {
	a := newTestApp(t)
	open := time.Date(2026, 12, 25, 2, 0, 0, 0, time.UTC) // Friday 10:00 in Shanghai
	shut := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	now := shut
	a.now = func() time.Time { return now }
	if a.title() == "" {
		t.Error("off by default")
	}
	a.data.QuietClosed = true
	if got := a.title(); got != "" {
		t.Errorf("closed: %q", got)
	}
	now = open
	if a.title() == "" {
		t.Error("nothing while open")
	}
	// Picked by hand, it shows for a while.
	now = shut
	a.pin("sh000001")
	now = shut.Add(titleFor - time.Second)
	if a.title() == "" {
		t.Error("nothing just picked")
	}
	now = shut.Add(titleFor)
	if got := a.title(); got != "" {
		t.Errorf("after a while: %q", got)
	}
}

func TestIconOnlyIsSetAtOnce(t *testing.T) {
	defer func(mac bool) { look.Mac = mac }(look.Mac)
	look.Mac = true
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 900)
	a.openSettings()
	tt.Advance(time.Second)
	if err := tt.Click("Icon only when idle"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	if kept := store.Open(a.data.Dir()); !kept.QuietClosed {
		t.Error("not kept")
	}
}

func TestStepsThroughWhatThePanelsShow(t *testing.T) {
	a := newTestApp(t)
	now := time.Date(2026, 12, 25, 2, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	a.data.Panel = []string{"sh600519", "hk00700", "hf_CL"}
	for _, want := range []string{"hk00700", "hf_CL", "sh600519"} {
		if a.step(1); a.data.MenuBar != want {
			t.Fatalf("next: %s, not %s", a.data.MenuBar, want)
		}
	}
	if a.step(-1); a.data.MenuBar != "hf_CL" {
		t.Errorf("previous: %s", a.data.MenuBar)
	}
	// One not shown goes to the first.
	a.data.MenuBar = "usr_aapl"
	if a.step(-1); a.data.MenuBar != "sh600519" {
		t.Errorf("from one not shown: %s", a.data.MenuBar)
	}
	// Veiled, the name is the alias, and only for a moment.
	alias := look.Alias("sh600519", a.data.Aliases["sh600519"])
	if got := a.title(); !strings.HasPrefix(got, alias+" ") || revealing(got) {
		t.Errorf("after a step: %q", got)
	}
	now = now.Add(nameFor)
	if got := a.title(); strings.Contains(got, alias) {
		t.Errorf("later: %q", got)
	}
	a.hidden = true
	if a.step(1); a.data.MenuBar != "sh600519" {
		t.Error("stepped while hidden")
	}
}

func TestTheDefaultKeysOfAStepGiveWay(t *testing.T) {
	defer func(was func(string, func()) error) { registerKey = was }(registerKey)
	var had []string
	registerKey = func(key string, _ func()) error {
		if slices.Contains(had, key) {
			return errors.New("taken")
		}
		had = append(had, key)
		return nil
	}
	for _, k := range []string{prevKey, nextKey} {
		if parsed, err := ui.ParseKeyShortcut(k); err != nil || parsed.Accelerator() != k {
			t.Errorf("%s is written %q, %v", k, parsed.Accelerator(), err)
		}
	}
	a := newTestApp(t)
	taken := func() bool { return a.taken.Peek() != nil }
	a.registerShortcuts()
	if len(had) != 5 || taken() {
		t.Fatalf("by default: %q", had)
	}
	// The user's own key, for something else: nothing is said.
	for _, set := range []func(){
		func() { a.data.ShowKey = prevKey },
		func() { a.data.ShowKey, a.data.NextKey = "", prevKey },
	} {
		had, a.shortcuts = nil, nil
		set()
		a.registerShortcuts()
		if len(had) != 4 || taken() {
			t.Errorf("%q, told %v", had, taken())
		}
	}
	// A default kept in the settings is not one chosen.
	a.data.NextKey = ""
	a.openSettings()
	a.applySettings()
	if a.data.PrevKey != "" || a.data.NextKey != "" {
		t.Errorf("stored %q %q", a.data.PrevKey, a.data.NextKey)
	}
}
