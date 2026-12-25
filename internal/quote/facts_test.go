package quote

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// The sample is Tencent's answer of 2026-12-25 and 24, one of each kind.
func TestFacts(t *testing.T) {
	raw, err := os.ReadFile("testdata/facts_tx.gbk")
	if err != nil {
		t.Fatal(err)
	}
	body, err := simplifiedchinese.GBK.NewDecoder().String(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	values := vars(tencentVar, body)
	for code, want := range map[string]Facts{
		"sh600519": {Kind: StockFacts, Amount: 3166580645, Turnover: 0.17, PE: 23.30, Cap: 1914487e6},
		"sh900901": {Kind: StockFacts, Amount: 276114, Turnover: 0.19, PE: 21.21, Cap: 676e6},
		"sh688981": {Kind: StockFacts, Amount: 3960780633, Turnover: 1.73, PE: 115.85, Cap: 988969e6},
		"bj920047": {Kind: StockFacts, Amount: 21208422, Turnover: 1.20, PE: -42.52, Cap: 2671e6},
		"sh510300": {Kind: FundFacts, Amount: 3743613571, Turnover: 1.37, Cap: 271088e6},
		"sh000001": {Kind: AmountOnly, Amount: 556386297557},
		"hk00700":  {Kind: StockFacts, Amount: 3621857086.630, Turnover: 0.11, PE: 13.11, Cap: 3263510.37e6},
		"hk02800":  {Kind: FundFacts, Amount: 4941420662.100, Turnover: 3.83, Cap: 129364.57e6},
		"hkHSI":    {Kind: AmountOnly, Amount: 93402677650},
		"usr_aapl": {Kind: StockFacts, Amount: 4459499790, Turnover: 0.09, PE: 38.49, Cap: 5023339.352e6},
		"usr_rivn": {Kind: StockFacts, Amount: 230446650, Turnover: 1.19, PE: -5.79, Cap: 19460.578e6},
		"usr_spy":  {Kind: AmountOnly, Amount: 20699758792},
	} {
		got, ok := parseFacts(code, values[tencentCode(code)])
		near := func(a, b float64) bool { return a-b < 1 && b-a < 1 }
		if !ok || got.Kind != want.Kind || got.Turnover != want.Turnover || got.PE != want.PE ||
			!near(got.Amount, want.Amount) || !near(got.Cap, want.Cap) {
			t.Errorf("%s: %v %+v, want %+v", code, ok, got, want)
		}
	}
	for _, code := range []string{"usr_ixic", "nf_IF0", "hf_CL", "110022", "cc_btc"} {
		if got, ok := parseFacts(code, values["sh600519"]); ok || FactsKindOf(code) != NoFacts {
			t.Errorf("%s has facts: %+v", code, got)
		}
	}
	if _, ok := parseFacts("sh600519", "1~short"); ok {
		t.Error("a short answer read")
	}
}

func TestFactsAreAskedOfTencentAlone(t *testing.T) {
	raw, err := os.ReadFile("testdata/facts_tx.gbk")
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	s := New(&http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})}, false, nil)
	got, err := s.Facts("hk00700")
	if err != nil || got.PE != 13.11 || len(asked) != 1 || asked[0] != tencentURL+"r_hk00700" {
		t.Errorf("%v %+v %v", err, got, asked)
	}
	if _, err := s.Facts("cc_btc"); err == nil || len(asked) != 1 {
		t.Error("asked about a coin", asked)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
