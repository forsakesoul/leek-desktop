package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestTheLogsAreExported(t *testing.T) {
	defer func(was func(mygo.SaveDialogOptions) (string, error)) { askSave = was }(askSave)
	out := filepath.Join(t.TempDir(), "out.txt")
	var answer struct {
		path string
		err  error
	}
	askSave = func(o mygo.SaveDialogOptions) (string, error) {
		if o.DefaultPath != "probelet-logs.txt" {
			t.Error("offered as", o.DefaultPath)
		}
		return answer.path, answer.err
	}

	a := newTestApp(t)
	a.logDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(a.logDir, "app.log"), []byte("asked for sh600519\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	posted := make(chan func(), 1)
	a.onMain = func(f func()) { posted <- f }
	tt := ui.NewTester(a.mainView, 980, 900)
	a.openSettings()
	tt.Advance(time.Second)
	export := func(path string, err error) {
		t.Helper()
		answer.path, answer.err = path, err
		at, _ := tt.Find("Theme")
		tt.Scroll(ui.Point{X: at.X, Y: at.Y}, 0, 2000)
		tt.Advance(time.Second)
		if err := tt.Click("Export logs"); err != nil {
			t.Fatal(err, tt.Texts())
		}
		done := <-posted
		// Written before the main thread hears of it.
		if _, e := os.Stat(path); path != "" && e != nil {
			t.Error(e)
		}
		done()
		tt.Advance(time.Second)
	}
	export("", nil) // cancelled
	if _, err := os.Stat(out); err == nil || a.picking {
		t.Error("written though cancelled")
	}
	export(out, nil)
	text, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(text), "asked for <code>") {
		t.Errorf("exported %q, %v", text, err)
	}
	export("", errors.New("no /Users/someone"))
	if !tt.HasText("could not write that file") {
		t.Errorf("told %q", tt.Texts())
	}
	noneRevealing(t, "settings", tt.Texts())
}
