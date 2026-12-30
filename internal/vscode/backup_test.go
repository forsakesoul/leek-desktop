package vscode

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"leek-desktop/internal/store"
)

func TestABackupIsReadBackAsItWas(t *testing.T) {
	d := store.Data{
		Version: 4, Stocks: []string{"sh600519", "hk00700", "cc_btc"}, FundGroups: []store.Group{{Name: "默认", Codes: []string{"110022"}}},
		MenuBar: "hk00700", Aliases: map[string]string{"sh600519": "one"}, Panel: []string{"110022"},
		Holdings: map[string]store.Holding{"sh600519": {Quantity: 100, Cost: 1480}},
		Alerts:   store.Alerts{Rules: map[string][]store.Rule{"sh600519": {{Target: 1600}, {Change: true, Below: true, Target: -3}}}},
	}
	at := time.Date(2026, 12, 20, 21, 36, 0, 0, time.UTC)
	b, err := d.Export(at)
	if err != nil {
		t.Fatal(err)
	}
	// Edited on Windows it gains a mark and other line ends.
	for _, file := range []string{string(b), "\ufeff" + strings.ReplaceAll(string(b), "\n", "\r\n")} {
		got, err := ParseBackup([]byte(file))
		if err != nil || !reflect.DeepEqual(got.Data.Stocks, d.Stocks) || !reflect.DeepEqual(got.Data.FundGroups, d.FundGroups) ||
			got.Data.MenuBar != d.MenuBar || !reflect.DeepEqual(got.Data.Aliases, d.Aliases) || !reflect.DeepEqual(got.Data.Holdings, d.Holdings) ||
			!reflect.DeepEqual(got.Data.Alerts, d.Alerts) || !reflect.DeepEqual(got.Data.Panel, d.Panel) ||
			!got.SavedAt.Equal(at) || got.Skipped != nil || got.BadRules != 0 {
			t.Errorf("%v %+v", err, got)
		}
	}
	// A copy of the data file does not say when.
	got, err := ParseBackup([]byte(`{"version":1,"stocks":[],"fundGroups":[],"theme":"paper"}`))
	if err != nil || !got.SavedAt.IsZero() || got.Data.Theme != "" {
		t.Error(err, got)
	}
}

func TestWhatIsNoBackupIsRefusedWhole(t *testing.T) {
	many := `"sh600000"` + strings.Repeat(`,"sh600000"`, 1000)
	for name, c := range map[string]struct {
		file string
		err  error
	}{
		"not JSON":       {"{", ErrNotBackup},
		"settings":       {`{"leek-fund.stocks":["sh600519"]}`, ErrNotBackup},
		"no version":     {`{"stocks":[],"fundGroups":[]}`, ErrNotBackup},
		"no stocks":      {`{"version":4,"fundGroups":[]}`, ErrNotBackup},
		"no groups":      {`{"version":4,"stocks":[]}`, ErrNotBackup},
		"another shape":  {`{"version":4,"stocks":{},"fundGroups":[]}`, ErrNotBackup},
		"newer":          {`{"version":5,"stocks":{},"fundGroups":[]}`, store.ErrNewer},
		"too large":      {`{"version":4,"stocks":[],"fundGroups":[],"x":"` + strings.Repeat("x", 1<<20) + `"}`, ErrNotBackup},
		"too many codes": {`{"version":4,"stocks":[` + many + `],"fundGroups":[]}`, ErrNotBackup},
	} {
		if _, err := ParseBackup([]byte(c.file)); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWhatCannotBeTakenIsSkipped(t *testing.T) {
	got, err := ParseBackup([]byte(`{"version":4,
		"stocks":["sh600519","sh600519","nonsense","110022","nf_IF0"],
		"fundGroups":[{"name":" ","codes":["110022","110022","sh600519","123"]},{"name":"a","codes":["000001"]},{"name":"a","codes":["000002"]}],
		"menuBar":"sz000001",
		"aliases":{"sh600519":"NOT FINE","nf_IF0":"ok","sz000001":"gone"},
		"holdings":{"sh600519":{"quantity":0,"cost":1},"110022":{"quantity":1,"cost":-1},"nf_IF0":{"quantity":1,"cost":1},"sz000001":{"quantity":1,"cost":1}},
		"alerts":{"rules":{"sh600519":[{"target":0},{"target":-1},{"change":true,"target":0},{"target":5},{"target":5}],"sz000001":[{"target":5}]}},
		"panel":["sz000001","110022","110022"]}`))
	if err != nil {
		t.Fatal(err)
	}
	d := got.Data
	if strings.Join(d.Stocks, " ") != "sh600519 nf_IF0" || len(d.FundGroups) != 2 || d.FundGroups[0].Name != "分组 1" ||
		strings.Join(d.FundGroups[0].Codes, " ") != "110022" || strings.Join(d.FundGroups[1].Codes, " ") != "000001 000002" {
		t.Errorf("lists %+v %+v", d.Stocks, d.FundGroups)
	}
	if d.Holdings != nil && len(d.Holdings) > 0 || len(d.Alerts.Rules) != 1 || len(d.Alerts.Rules["sh600519"]) != 1 ||
		len(d.Aliases) != 1 || d.Aliases["nf_IF0"] != "ok" || strings.Join(d.Panel, " ") != "110022" {
		t.Errorf("%+v", d)
	}
	reasons := map[Reason]int{}
	for _, s := range got.Skipped {
		reasons[s.Reason]++
	}
	want := map[Reason]int{Repeated: 2, Unrecognized: 4, NoQuantity: 1, NoCost: 1, NotHoldable: 1, NotListed: 1}
	if !reflect.DeepEqual(reasons, want) || got.BadRules != 5 {
		t.Errorf("%v, %d rules: %v", reasons, got.BadRules, got.Skipped)
	}
	var to store.Data
	to.SetLists(d)
	if to.MenuBar != "sh600519" {
		t.Error("the menu bar is on", to.MenuBar)
	}
}

func TestABackupKeepsWhatIsOnTopOnce(t *testing.T) {
	b, err := ParseBackup([]byte(`{"version":4,"stocks":["sh600519"],"fundGroups":[],"top":["sh600519","sh600519","hk00700"]}`))
	if err != nil || !slices.Equal(b.Data.Top, []string{"sh600519"}) {
		t.Errorf("%v %v", b.Data.Top, err)
	}
}

func TestAnImportTakesOffTheTopWhatItUnlists(t *testing.T) {
	d := store.Data{Stocks: []string{"sh600519", "hk00700"}, Top: []string{"sh600519", "hk00700"}}
	Plan{HasStocks: true, Stocks: []string{"sh600519"}}.Apply(&d, false)
	if !slices.Equal(d.Top, []string{"sh600519"}) {
		t.Errorf("%v", d.Top)
	}
}
