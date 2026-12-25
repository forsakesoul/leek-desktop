package look

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"leek-desktop/internal/quote"
)

func TestCoinsAreAMarket(t *testing.T) {
	plain, veiled := Look{}, Look{Veiled: true}
	if Markets[len(Markets)-1] != "crypto" || Markets[len(Markets)-2] != "futures" || Market("cc_btc") != "crypto" ||
		plain.MarketName("crypto") != "加密货币" || veiled.MarketName("crypto") != "mesh" ||
		plain.Words().Stocks != "市场" || veiled.Words().Stocks != "Clusters" {
		t.Error("the sidebar")
	}
	telling := regexp.MustCompile(`(?i)btc|eth|sol|bnb|xrp|ada|trx|avax|doge|coin|币`)
	aliases := map[string]string{}
	var names []string
	for _, m := range quote.Coins() {
		for _, name := range []string{Alias(m.Code, ""), veiled.Found(m)} {
			if !strings.HasPrefix(name, "mesh/") || telling.MatchString(name) || !slices.Contains(services, name[5:]) {
				t.Errorf("%s reads %q", m.Code, name)
			}
		}
		aliases[m.Code] = PickAlias(m.Code, aliases)
		names = append(names, aliases[m.Code])
		if got := plain.Found(m); got != m.Name+"  "+plain.Ticker(m.Code) {
			t.Error(got)
		}
	}
	slices.Sort(names)
	if len(slices.Compact(names)) != len(quote.Coins()) {
		t.Error("two coins under one name:", aliases)
	}
}

func TestLongLatenciesReadInSeconds(t *testing.T) {
	for v, want := range map[float64]string{98432.1: "98.43 s", 10000: "10.00 s", 9999.99: "9,999.99 ms", 1531.44: "1,531.44 ms"} {
		veiled := Look{Veiled: true}
		if a, b := veiled.Value(v, 2), veiled.Figure(v, 2); a != want || b != want {
			t.Errorf("%v reads %q and %q, want %q", v, a, b, want)
		}
	}
	if got := (Look{}).Value(98432.1, 2); got != "98,432.10" {
		t.Error(got)
	}
}

func TestAVeiledChangeIsAPercentageAlone(t *testing.T) {
	q := quote.Quote{Code: "sh600519", Price: 1531.44, PrevClose: 1526.75, Percent: 0.31, Decimals: 2}
	if r := (Look{Veiled: true}).Row(q, ""); r.Delta != r.Change {
		t.Error(r.Delta)
	}
	if r := (Look{}).Row(q, ""); r.Delta != "▲ +4.69  +0.31%" {
		t.Error(r.Delta)
	}
}
