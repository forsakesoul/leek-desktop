package quote

import (
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type answer func(url string) string

func (a answer) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(a(r.URL.String())))}, nil
}

func searching(t *testing.T, file, fund string) *Store {
	t.Helper()
	body, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return New(&http.Client{Transport: answer(func(url string) string {
		if strings.HasPrefix(url, searchURL) {
			return string(body)
		}
		return fund
	})}, false, nil)
}

func brief(matches []Match) (out []string) {
	for _, m := range matches {
		kind := "stock"
		switch {
		case m.OTC():
			kind = "otc"
		case m.Fund:
			kind = "listed"
		}
		out = append(out, m.Code+" "+kind)
	}
	return out
}

// Answers as they came from the search on 2026-12-25.
func TestFundsAreFoundByName(t *testing.T) {
	lof := searching(t, "search_lof.txt", "")
	got, err := lof.Find("招商中证白酒")
	if want := []string{"sz161725 listed", "161725 otc", "012414 otc", "032137 otc"}; err != nil || !slices.Equal(brief(got), want) {
		t.Errorf("%v %v", err, brief(got))
	}
	if got[0].Name != got[1].Name || got[1].Abbr != "zszzbjzsa" {
		t.Errorf("the two sides of a LOF: %+v", got[:2])
	}
	// What is added as a stock stays as it was: no fund off the exchange.
	old, err := lof.Search("招商中证白酒")
	if err != nil || !slices.Equal(brief(old), []string{"sz161725 listed"}) {
		t.Errorf("%v %v", err, brief(old))
	}
	got, err = searching(t, "search_fund.txt", "").Find("易方达消费行业")
	if err != nil || !slices.Equal(brief(got), []string{"110022 otc", "030458 otc"}) {
		t.Errorf("%v %v", err, brief(got))
	}
	// Listed by both rows of the search and by the LOF itself.
	twice := New(&http.Client{Transport: roundTrip(`v_hint="sz~161725~x~x~LOF^jj~161725~x~x~KJ"`)}, false, nil)
	if got, err = twice.Find("x"); err != nil || !slices.Equal(brief(got), []string{"sz161725 listed", "161725 otc"}) {
		t.Errorf("%v %v", err, brief(got))
	}
}

func TestTheSixDigitsTypedAreListedOnce(t *testing.T) {
	fund := `var hq_str_fu_110022="易方达消费,14:00:00,3.3,3.2,0,0,1,2026-12-25";` + "\n" + `var hq_str_f_110022="易方达消费,3.2,3.2,3.1,2026-12-25";`
	got, err := searching(t, "search_fund.txt", fund).Find("110022")
	if err != nil || !slices.Equal(brief(got), []string{"110022 otc", "030458 otc"}) {
		t.Errorf("%v %v", err, brief(got))
	}
	// The search may not know a fund that has a quote, or not answer at all.
	for _, file := range []string{"search_lof.txt", "kline_a.json"} {
		got, err = searching(t, file, fund).Find("110022")
		if err != nil || !slices.Contains(brief(got), "110022 otc") {
			t.Errorf("%s: %v %v", file, err, brief(got))
		}
	}
}

func TestNeitherStocksNorFundsCrowdTheOtherOut(t *testing.T) {
	var rows []string
	for i := range 10 {
		rows = append(rows, "sh~60000"+string(rune('0'+i))+"~x~x~GP-A")
	}
	for i := range 10 {
		rows = append(rows, "jj~00000"+string(rune('0'+i))+"~x~x~KJ")
	}
	s := New(&http.Client{Transport: roundTrip(`v_hint="` + strings.Join(rows, "^") + `"`)}, false, nil)
	got, err := s.Find("x")
	if err != nil || len(got) != 2*found || got[found-1].Fund || !got[found].OTC() {
		t.Errorf("%v %v", err, brief(got))
	}
}

func TestClosed(t *testing.T) {
	at := func(value string, zone *time.Location) time.Time {
		if value == "" {
			return time.Time{}
		}
		v, err := time.ParseInLocation("2006-01-02 15:04", value, zone)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// 2026-12-25 is a Friday.
	for _, c := range []struct {
		code      string
		now, last string
		zone      *time.Location
		closed    bool
	}{
		{"sh600519", "2026-12-25 08:59", "2026-12-24 15:00", shanghai, true},
		{"sh600519", "2026-12-25 09:39", "2026-12-24 15:00", shanghai, false}, // too soon to tell
		{"sh600519", "2026-12-25 09:40", "2026-12-24 15:00", shanghai, true},  // a holiday
		{"sh600519", "2026-12-25 09:40", "2026-12-25 09:39", shanghai, false},
		{"sh600519", "2026-12-25 12:00", "2026-12-25 11:30", shanghai, false}, // lunch
		{"sh600519", "2026-12-25 15:05", "2026-12-25 15:00", shanghai, false},
		{"sh600519", "2026-12-25 15:06", "2026-12-25 15:00", shanghai, true},
		{"sh600519", "2026-12-26 10:00", "2026-12-25 15:00", shanghai, true}, // Saturday
		{"sh600519", "2026-12-25 10:00", "", shanghai, false},
		{"hk00700", "2026-12-25 12:30", "2026-12-25 12:00", hongkong, false},
		{"hk00700", "2026-12-25 10:00", "2026-12-24 12:00", hongkong, true},
		{"110022", "2026-12-25 14:00", "2026-12-24 00:00", shanghai, false}, // no estimate today
		{"110022", "2026-12-25 16:00", "2026-12-25 15:00", shanghai, true},
		{"usr_aapl", "2026-12-24 07:00", "2026-12-23 16:00", newYork, false}, // before the open
		{"usr_aapl", "2026-12-24 09:40", "2026-12-23 16:00", newYork, true},
		{"usr_aapl", "2026-07-02 09:40", "2026-07-02 09:35", newYork, false}, // summer time
		{"usr_aapl", "2026-12-24 20:30", "2026-12-24 16:00", newYork, true},
		{"nf_AU0", "2026-12-25 22:00", "2026-12-25 15:00", shanghai, false},
		{"nf_AU0", "2026-12-26 01:00", "2026-12-25 23:59", shanghai, false}, // Friday night's
		{"nf_AU0", "2026-12-25 18:00", "2026-12-25 15:00", shanghai, true},
		{"hf_CL", "2026-12-25 03:00", "2026-12-24 23:00", shanghai, false},
	} {
		// The same instant, told in China, as quotes and the clock are.
		now, last := at(c.now, c.zone).In(shanghai), at(c.last, c.zone)
		if got := Closed(c.code, now, last); got != c.closed {
			t.Errorf("%s at %s, last %s: closed %v", c.code, c.now, c.last, got)
		}
	}
}

func TestACoinGoesFirstOnlyWhenNamedInFull(t *testing.T) {
	stocks := `v_hint="sh~600519~bite stock~btgf~GP-A"`
	s := New(&http.Client{Transport: answer(func(string) string { return stocks })}, false, nil)
	for query, first := range map[string]bool{"btc": true, "BTC": true, "比特币": true, "bitebi": true, "bit": false, "比特": false} {
		got, err := s.Find(query)
		if err != nil || len(got) != 2 {
			t.Fatal(query, err, got)
		}
		if (got[0].Code == "cc_btc") != first {
			t.Error(query, got)
		}
	}
}
