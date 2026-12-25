package vscode

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"leek-desktop/internal/store"
)

// Every file here is made up.
const release324 = `{
  // a comment with "quotes"
  "editor.fontSize": 13, "http.proxy": "http://127.0.0.1:1", /* block
  comment */
  "leek-fund.stocks": ["sh600000", "nf_IF0", "IH0", "cnf_AU0", "usr_aapl", "sh000001", "sh600000", "bogus", "hk00001",],
  "leek-fund.funds": [["000001", "000002"], ["000001"]],
  "leek-fund.fundGroups": ["甲 // not a comment"],
  "leek-fund.stockPrice": {
    "sh600000": {"amount": 100, "unitPrice": 10.5},
    "hk00001": {"amount": "2,000", "unitPrice": "40", "isSellOut": false},
    "usr_aapl": {"amount": 0, "unitPrice": 0},
    "sh000001": {"amount": 1, "unitPrice": 1},
    "nf_IF0": {"amount": 1, "unitPrice": 1},
    "sz000009": {"amount": 1, "unitPrice": 1},
    "sh600001": {"amount": 5, "unitPrice": 1, "isSellOut": true},
  },
  "leek-fund.fundAmount": {
    "000001": {"shares": "1000.5", "unitPrice": "1.2", "amount": 1300, "price": "1.3"},
    "000002": {"amount": "260", "price": "1.3", "unitPrice": 1},
    "000003": {"amount": 100, "price": "1"},
  },
  "leek-fund.stocksRemind": {"sh600000": {"price": ["11"], "percent": []}, "hk00001": {"price": [], "percent": []}},
  "leek-fund.stockRemindSwitch": 1,
  "leek-fund.statusBarStock": ["hk00001"],
}`

func TestParse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(release324), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sh600000", "nf_IF0", "nf_IH0", "nf_AU0", "usr_aapl", "sh000001", "hk00001"}; !slices.Equal(p.Stocks, want) {
		t.Errorf("stocks %v", p.Stocks)
	}
	if len(p.Groups) != 2 || p.Groups[0].Name != "甲 // not a comment" || p.Groups[1].Name != "分组 2" || p.Funds() != 2 {
		t.Errorf("groups %+v", p.Groups)
	}
	if p.AlertCount() != 1 || p.Newer || p.Alerts.Off || p.MenuBar != "hk00001" {
		t.Errorf("alerts %+v", p.Alerts)
	}
	p.Unlisted(store.Data{})
	want := map[Skip]bool{
		{"bogus", Unrecognized}: true, {"sh600000", Repeated}: true, {"sh000001", NotHoldable}: true, {"nf_IF0", NotHoldable}: true,
		{"sh600001", SoldOut}: true, {"sz000009", NotListed}: true, {"000003", NoCost}: true,
	}
	for _, s := range p.Skipped {
		if !want[s] {
			t.Errorf("skipped %+v", s)
		}
		delete(want, s)
	}
	if len(want) > 0 {
		t.Errorf("not reported: %v", want)
	}
	d := store.Data{Stocks: []string{"sh600519"}, Holdings: map[string]store.Holding{"sh600519": {Quantity: 1, Cost: 1}}}
	p.Apply(&d, true)
	held := map[string]store.Holding{
		"sh600000": {Quantity: 100, Cost: 10.5}, "hk00001": {Quantity: 2000, Cost: 40},
		"000001": {Quantity: 1000.5, Cost: 1.2}, "000002": {Quantity: 200, Cost: 1},
	}
	if len(d.Holdings) != len(held) || d.MenuBar != "hk00001" {
		t.Errorf("holdings %v", d.Holdings)
	}
	for c, h := range held {
		if d.Holdings[c] != h {
			t.Errorf("%s: %v", c, d.Holdings[c])
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != release324 {
		t.Error("the settings file changed")
	}
}

func TestAlertSwitch(t *testing.T) {
	const rules = `"leek-fund.stocksRemind": {"sh600000": {"price": ["1"]}}`
	for keys, want := range map[string]struct{ has, off bool }{
		rules: {true, false}, rules + `, "leek-fund.stockRemindSwitch": 1`: {true, false},
		rules + `, "leek-fund.stockRemindSwitch": 0`: {true, true}, rules + `, "leek-fund.stockRemindSwitch": false`: {true, true},
		`"leek-fund.stockRemindSwitch": 0, "leek-fund.stocks": []`: {},
	} {
		p, err := Parse([]byte("{" + keys + "}"))
		if err != nil || p.HasAlerts != want.has || p.Alerts.Off != want.off {
			t.Errorf("%s: %+v %v", keys, p.Alerts, err)
		}
	}
}

func TestOldAndNewerLayouts(t *testing.T) {
	// Nested stocks, funds as numbers in one flat list, and keys missing.
	p, err := Parse([]byte(`{"leek-fund.stocks": [["sh600000"], ["sz000001", ["hk00001"]]], "leek-fund.funds": [1, "110022", 2.5]}`))
	if err != nil || !slices.Equal(p.Stocks, []string{"sh600000", "sz000001", "hk00001"}) {
		t.Fatal(p.Stocks, err)
	}
	if len(p.Groups) != 1 || !slices.Equal(p.Groups[0].Codes, []string{"000001", "110022"}) || len(p.Skipped) != 1 {
		t.Errorf("%+v %v", p.Groups, p.Skipped)
	}
	d := store.Data{Stocks: []string{"sh600519"}, Alerts: store.Alerts{Off: true}, Holdings: map[string]store.Holding{"110022": {Quantity: 1, Cost: 1}}}
	p.Apply(&d, true)
	if !d.Alerts.Off || len(d.Holdings) != 1 || p.HasFundHeld || p.HasAlerts {
		t.Errorf("a missing key replaced something: %+v", d)
	}

	p, err = Parse([]byte(`{"leek-fund.holdingsLedger": {}, "leek-fund.stocks": ["sh600000"]}`))
	if err != nil || !p.Newer || p.HasFunds {
		t.Errorf("%+v %v", p, err)
	}

	for body, want := range map[string]error{`{"leek-fund.stocks": [`: ErrSyntax, "": ErrSyntax, `{"editor.tabSize": 2}`: ErrNothing} {
		if _, err := Parse([]byte(body)); !errors.Is(err, want) {
			t.Errorf("%q: %v", body, err)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none")); !errors.Is(err, ErrRead) {
		t.Error(err)
	}
}
