package quote

import "testing"

func TestRatesAndHoldable(t *testing.T) {
	row := func(name, buy, cash, sell string) string {
		return "<tr data-currency='" + name + "'>\n <td>" + name + "</td>\n <td>" + buy + "</td>\n <td>" + cash + "</td>\n <td>" + sell +
			"</td>\n <td>999</td>\n <td>888</td>\n <td class=\"pjrq\">2026/12/25 12:13:50</td>\n <td>12:13:50</td>\n</tr>"
	}
	r, err := parseRates(row("美元", "667.35", "667.35", "670.16") + row("港币", "85.10", "85.10", "85.48"))
	if err != nil || r.Yuan("USD") != 6.7016 || r.Yuan("HKD") != 0.8548 || r.Yuan("CNY") != 1 || r.Yuan("JPY") != 0 || r.At != "2026/12/25 12:13:50" {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := parseRates("<html>login</html>"); err == nil {
		t.Error("took a page without rates")
	}
	for code, want := range map[string]bool{
		"sh600519": true, "sz000001": true, "hk00700": true, "usr_aapl": true, "110022": true, "sh510300": true,
		"sh000001": false, "sz399001": false, "bj899050": false, "hkHSI": false, "usr_ixic": false, "nf_IF0": false, "hf_CL": false,
	} {
		if Holdable(code) != want {
			t.Errorf("%s holdable: %v", code, !want)
		}
	}
}
