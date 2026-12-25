package main

import (
	"errors"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// bodies are what would tell a code of the test app apart.
var bodies = regexp.MustCompile(`(?i)600519|000001|00700|aapl|\bif0\b|\bcl\b|110022`)

func TestNoCodeShowsWhileVeiled(t *testing.T) {
	for name, named := range map[string]bool{"waiting for names": false, "named": true} {
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			a.data.Aliases = nil
			if named {
				a.backfill() // words at once; what is looked up is posted nowhere
				if a.data.Aliases["110022"] == "" || a.data.Aliases["sh600519"] != "" {
					t.Fatalf("aliases %v", a.data.Aliases)
				}
			}
			a.saved.Set(a.data.Clone())
			check := func(where string, texts []string) {
				t.Helper()
				for _, text := range texts {
					if bodies.MatchString(text) {
						t.Errorf("%s shows %q", where, text)
					}
				}
			}
			main := ui.NewTester(a.mainView, 980, 700)
			panel := ui.NewTester(a.panelView, panelWidth, panelHeight)
			float := ui.NewTester(a.floatView, floatWidth, float32(floatHeight(len(a.data.Codes()))))
			for _, code := range a.data.Codes() {
				a.edit.selected.Set(code)
				main.Frame()
				check("main window at "+code, main.Texts())
				title, body := a.look().Notice(quote.Quote{Code: code}, a.data.Aliases[code], store.Rule{Target: 1})
				check("notification", []string{title, body})
			}
			panel.Frame()
			check("panel", panel.Texts())
			float.Frame()
			check("floating panel", float.Texts())
		})
	}
}

func TestStoredNamesStay(t *testing.T) {
	a := newTestApp(t)
	for _, code := range a.data.Stocks {
		a.abbrTried[code] = true
	}
	a.data.Aliases["110022"] = "110022" // typed by hand
	a.backfill()
	was := maps.Clone(a.data.Aliases)
	if was["110022"] != "110022" || was["sh600519"] != "gzmt" || was["usr_aapl"] != "assets" {
		t.Fatalf("aliases %v", was)
	}
	a.change(func(d *store.Data) error { d.RemoveStock("usr_aapl"); return nil })
	a.change(func(d *store.Data) error { return d.AddStock("usr_nvda") })
	a.change(func(d *store.Data) error { return d.AddStock("usr_aapl") })
	was["usr_nvda"] = "media"
	if !maps.Equal(a.data.Aliases, was) {
		t.Errorf("after removing and adding: %v, want %v", a.data.Aliases, was)
	}
	if kept := store.Open(a.data.Dir()); !maps.Equal(kept.Aliases, was) || kept.Version != 4 {
		t.Errorf("kept version %d, %v", kept.Version, kept.Aliases)
	}
}

type down struct{}

func (down) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("no network") }

func TestAFailedLookupNamesNothing(t *testing.T) {
	a := newTestApp(t)
	a.quotes = quote.New(&http.Client{Transport: down{}}, false, nil)
	posted := make(chan func())
	a.onMain = func(f func()) { posted <- f }
	a.backfill()
	for range 2 {
		(<-posted)()
	}
	if got := a.data.Aliases["sz000001"] + a.data.Aliases["sh000001"]; got != "" {
		t.Errorf("stored %q", got)
	}
}

// Saving an empty name brings the abbreviation back without a restart.
func TestClearingANameRestoresIt(t *testing.T) {
	a := newTestApp(t)
	a.quotes = quote.New(&http.Client{Transport: answer(`v_hint="sh~600519~x~gzmt~GP-A"`)}, false, nil)
	posted := make(chan func(), 8)
	a.onMain = func(f func()) { posted <- f }
	for _, code := range a.data.Stocks {
		a.abbrTried[code] = true
	}
	a.rename("sh600519")
	a.edit.named("")
	(<-posted)()
	if got := a.data.Aliases["sh600519"]; got != "gzmt" {
		t.Errorf("restored %q", got)
	}
	a.rename("usr_aapl")
	a.edit.named("")
	if got := a.data.Aliases["usr_aapl"]; got != "assets" {
		t.Errorf("a word again: %q", got)
	}
}

// An abbreviation filled in by itself does not repeat one there is.
func TestAutomaticNamesDoNotRepeat(t *testing.T) {
	a := newTestApp(t)
	a.add(quote.Match{Code: "sz300519", Abbr: "gzmt"})
	if got := a.data.Aliases["sz300519"]; got != "gzmt-2" {
		t.Errorf("added: %q", got)
	}
	autoName(&a.data.Data, "sz000002", "gzmt")
	autoName(&a.data.Data, "sz000004", "no good")
	if a.data.Aliases["sz000002"] != "gzmt-3" || strings.ContainsAny(a.data.Aliases["sz000004"], " 0") || a.data.Aliases["sz000004"] == "" {
		t.Errorf("filled in: %v", a.data.Aliases)
	}
}
