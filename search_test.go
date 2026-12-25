package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/quote"
)

func TestFundsFoundByName(t *testing.T) {
	a := newTestApp(t)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	tt := ui.NewTester(a.mainView, 980, 700)
	found := []quote.Match{
		{Code: "sz161725", Name: "招商中证白酒LOF", Fund: true},
		{Code: "161725", Name: "招商中证白酒指数", Fund: true},
		{Code: "110011", Name: "易方达中小盘", Fund: true},
	}
	show := func() {
		a.edit.matches.Set(found)
		tt.Advance(time.Second)
	}
	show()
	for _, want := range []string{"招商中证白酒LOF  sz161725  场内", "招商中证白酒指数  161725  场外", "易方达中小盘  110011"} {
		if !tt.HasExactText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	// Off the exchange it goes into the group picked, on it among the stocks.
	if err := tt.Click("加入 盈亏观察"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	added := func() []string {
		var out []string
		for _, g := range a.data.FundGroups {
			out = append(out, g.Codes...)
		}
		return out
	}
	if got := added(); !slices.Contains(got, "161725") && !slices.Contains(got, "110011") {
		t.Errorf("funds %q", got)
	}
	// Enter takes the first.
	show()
	a.addFirst("all")
	if !slices.Contains(a.data.Stocks, "sz161725") {
		t.Errorf("stocks %q", a.data.Stocks)
	}
	found = found[2:]
	show()
	a.addFirst("g1")
	if !slices.Contains(a.data.FundGroups[1].Codes, "110011") {
		t.Errorf("groups %v", a.data.FundGroups)
	}
}

func TestEnterInTheSearchAddsTheFirst(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 700)
	if err := tt.Focus("Add service…"); err != nil {
		t.Fatal(err)
	}
	a.edit.matches.Set([]quote.Match{{Code: "sz000858", Name: "五粮液"}})
	tt.Advance(time.Second)
	tt.Key(0, ui.KeyEnter)
	if !slices.Contains(a.data.Stocks, "sz000858") {
		t.Errorf("stocks %q", a.data.Stocks)
	}
}
