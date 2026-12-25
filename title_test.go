package main

import (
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
