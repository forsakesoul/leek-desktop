package look

import (
	"errors"
	"testing"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

func TestAliasesAndWords(t *testing.T) {
	for _, c := range [][3]string{
		{"sh600519", "gzmt", "core/gzmt"}, {"sz000001", "payh", "core/payh"}, {"hk00700", "TXKG", "edge/txkg"},
		{"usr_aapl", "Fruit", "us/fruit"}, {"nf_IF0", "if300", "queue/if300"}, {"110022", "110022", "batch/110022"},
	} {
		if got := Alias(c[0], c[1]); got != c[2] {
			t.Errorf("%s: %q", c[0], got)
		}
	}
	q := quote.Quote{Code: "sh600519", Name: "贵州茅台", Price: 1531.44, PrevClose: 1526.75, Percent: 0.307, Decimals: 2, Source: quote.Sina}
	if r := (Look{}).Row(q, "gzmt"); r.Name != "贵州茅台" || r.Price != "1,531.44" || r.Change != "+0.31%" || r.Tone != Up || r.Delta != "▲ +4.69  +0.31%" {
		t.Errorf("%+v", r)
	}
	q.Percent, q.Price = -0.5, 1519
	if r := (Look{true}).Row(q, "gzmt"); r.Name != "core/gzmt" || r.Price != "1,519.00 ms" || r.Change != "−0.50%" || r.Tone != Plain || r.Line != Accent || r.Sub != "primary" {
		t.Errorf("%+v", r)
	}
	if got := (Look{true}).Tray(q); got != "↓ \u20070.50 K/s" {
		t.Errorf("tray %q", got)
	}
	if a, b := (Look{true}).Tray(q), (Look{true}).Tray(quote.Quote{}); len([]rune(a)) != len([]rune(b)) {
		t.Errorf("%q and %q differ in width", a, b)
	}
	if got := (Look{true}).Error(errors.New("Get https://x/sh600519: refused")); got != "request failed" {
		t.Errorf("%q", got)
	}
	if got := (Look{true}).Error(store.ErrDuplicate); got != "already listed" {
		t.Errorf("%q", got)
	}
}
