package quote

import (
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu     sync.Mutex
	asked  []string
	status map[string]int // by host
	body   func(url string) string
}

func (r *recorder) RoundTrip(q *http.Request) (*http.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, q.URL.String())
	status := r.status[q.URL.Host]
	if status == 0 {
		status = 200
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(r.body(q.URL.String())))}, nil
}

// took is what was asked since the last time, by host.
func (r *recorder) took() (hosts []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, url := range r.asked {
		hosts = append(hosts, strings.Split(url, "/")[2])
	}
	r.asked = nil
	slices.Sort(hosts)
	return hosts
}

func saved(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func polled(s *Store, codes ...string) {
	s.Refresh(codes, nil)
	s.wg.Wait()
}

func TestCoinsAreAFixedList(t *testing.T) {
	var codes []string
	for _, m := range Coins() {
		codes = append(codes, m.Code)
		if !Valid(m.Code) || !IsCoin(m.Code) || m.Name == "" || m.Abbr != "" || m.Fund {
			t.Errorf("%+v", m)
		}
		if !HasMinutes(m.Code) || HasCandles(m.Code) || Holdable(m.Code) || currency(m.Code) != "USD" || tencentCode(m.Code) != "" {
			t.Errorf("%s is not a price and a day's line alone", m.Code)
		}
	}
	if want := "cc_btc cc_eth cc_sol cc_bnb cc_xrp cc_ada cc_trx cc_avax cc_doge"; strings.Join(codes, " ") != want {
		t.Errorf("%v", codes)
	}
	if Valid("cc_ltc") || Valid("cc_BTC") || Valid("cc_") {
		t.Error("a coin off the list")
	}
	for query, want := range map[string]string{
		"btc": "cc_btc", "BT": "cc_btc", "cc_eth": "cc_eth", "比特": "cc_btc", "狗": "cc_doge", "yitaifang": "cc_eth",
		"ggb": "cc_doge", "b": "", "": "", "600519": "", "茅台": "", "币": "cc_btc cc_bnb cc_xrp cc_ada cc_avax cc_doge",
	} {
		var got []string
		for _, m := range FindCoins(query) {
			got = append(got, m.Code)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q finds %v, want %q", query, got, want)
		}
	}
	// Found with no network, and ahead of what the search knows.
	down := New(&http.Client{Transport: &recorder{status: map[string]int{"smartbox.gtimg.cn": 500}, body: func(string) string { return "" }}}, false, nil)
	if got, err := down.Find("比特"); err != nil || len(got) != 1 || got[0].Code != "cc_btc" {
		t.Errorf("%v %+v", err, got)
	}
}

// The answer of 2026-12-25, 18:34 in China.
func TestCoinQuotes(t *testing.T) {
	r := &recorder{body: func(string) string { return saved(t, "coins.txt") }}
	s := New(&http.Client{Transport: r}, false, nil)
	polled(s, "cc_btc", "cc_doge")
	q := s.Snapshot([]string{"cc_btc", "cc_doge"})
	btc, doge := q[0], q[1]
	if btc.Name != "比特币" || btc.Price != 50524.6 || btc.PrevClose != 49212.94 || btc.DayClose != btc.PrevClose ||
		btc.Open != 49212.94 || btc.High != 50617.77 || btc.Low != 49100 || btc.Currency != "USD" || btc.Source != Sina ||
		btc.Decimals != 2 || btc.Stamp() != "12-25 18:34" || btc.Percent < 2.66 || btc.Percent > 2.67 {
		t.Errorf("%+v", btc)
	}
	if doge.Price != 0.05117 || doge.Decimals != 5 {
		t.Errorf("%+v", doge)
	}
	if got := coinDecimals(0.811); got != 4 {
		t.Error(got)
	}
	if !s.Loaded([]string{"cc_btc"}) || !s.Known("cc_doge") {
		t.Error("not loaded")
	}
}

func TestCoinsHaveTheirOwnGroup(t *testing.T) {
	r := &recorder{body: func(url string) string {
		if strings.Contains(url, "btc_") {
			return saved(t, "coins.txt")
		}
		return `var hq_str_sh600519="x,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,1,2026-12-25,10:00:00,00";`
	}}
	clock := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC) // Saturday
	// Sina marked as down: the stocks go to Tencent, the coins do not.
	s := New(&http.Client{Transport: r}, true, nil)
	s.wg.Wait()
	s.now = func() time.Time { return clock }
	s.down, s.lastProbe = true, clock
	r.took()
	polled(s, "cc_btc")
	if got := r.took(); !slices.Equal(got, []string{"hq.sinajs.cn"}) || s.Snapshot([]string{"cc_btc"})[0].Price == 0 {
		t.Errorf("with Sina down: %v", got)
	}

	// Turned away, the coins wait, and nothing else is told.
	s = New(&http.Client{Transport: r}, false, nil)
	s.now = func() time.Time { return clock }
	r.status = map[string]int{"hq.sinajs.cn": 403}
	polled(s, "cc_btc")
	polled(s, "cc_btc")
	if got := r.took(); !slices.Equal(got, []string{"hq.sinajs.cn"}) || s.down {
		t.Errorf("refused: %v, down %v", got, s.down)
	}
	if !s.Loaded([]string{"cc_btc"}) {
		t.Error("coins that are turned away would keep the others hurried")
	}
	r.status = nil
	clock = clock.Add(blockedFor)
	polled(s, "cc_btc")
	if got := r.took(); len(got) != 1 {
		t.Errorf("after the wait: %v", got)
	}

	// Every half minute the coins alone, the rest as often as before.
	polled(s, "sh600519", "cc_btc")
	r.took()
	clock = clock.Add(Round)
	polled(s, "sh600519", "cc_btc")
	if got := r.took(); len(got) != 1 {
		t.Errorf("half a minute on: %v", got)
	}
	clock = clock.Add(Idle)
	polled(s, "sh600519", "cc_btc")
	if got := r.took(); len(got) != 2 {
		t.Errorf("five minutes on: %v", got)
	}
	clock = clock.Add(Round)
	polled(s, "sh600519", "sz000001", "cc_btc")
	if got := r.took(); len(got) != 2 {
		t.Errorf("a code added: %v", got)
	}
	clock = time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC) // Monday, open
	polled(s, "sh600519", "cc_btc")
	clock = clock.Add(Busy)
	r.took()
	polled(s, "sh600519", "cc_btc")
	if got := r.took(); len(got) != 2 {
		t.Errorf("while it trades: %v", got)
	}
}

func TestCoinsNeverClose(t *testing.T) {
	saturday := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	monday := time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		codes []string
		at    time.Time
		want  time.Duration
	}{
		{[]string{"cc_btc"}, saturday, Round},
		{[]string{"cc_btc"}, monday, Round},
		{[]string{"sh600519", "cc_btc"}, saturday, Round},
		{[]string{"cc_btc", "sh600519"}, monday, Busy},
		{[]string{"sh600519"}, saturday, Idle},
	} {
		if got := Interval(c.codes, c.at); got != c.want {
			t.Errorf("%v at %v: %v", c.codes, c.at, got)
		}
	}
	if Closed("cc_btc", saturday, time.Time{}) {
		t.Error("closed")
	}
}

func TestCoinLine(t *testing.T) {
	at := func(hhmmss string) time.Time {
		v, err := time.ParseInLocation(time.DateTime, "2026-12-25 "+hhmmss, shanghai)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	bar := func(d, c string) string { return `{"d":"2026-12-25 ` + d + `","c":"` + c + `"}` }
	body := `{"result":{"data":[` + strings.Join([]string{bar("07:55:00", "9"), bar("08:00:00", "10"), bar("08:05:00", "11"), bar("08:10:00", "12")}, ",") + `]}}`
	r := &recorder{body: func(string) string { return body }}
	s := New(&http.Client{Transport: r}, false, nil)
	got, err := s.Minute("cc_doge")
	if err != nil || got.Date != "20261225" || got.Prev != 10 || !slices.Equal(got.Times, []string{"0805", "0810"}) || !slices.Equal(got.Prices, []float64{11, 12}) {
		t.Errorf("%v %+v", err, got)
	}
	if url := r.asked[0]; !strings.HasPrefix(url, coinURL) || !strings.HasSuffix(url, "btcdogeusdt") {
		t.Error(url)
	}
	q := func(when string, price float64) Quote {
		return Quote{Code: "cc_doge", Price: price, DayClose: 10.5, Time: at(when)}
	}
	// Within the bar in hand, then the next; an older one is left out.
	got = got.Extend(q("08:07:00", 13)).Extend(q("08:10:00", 14)).Extend(q("08:10:01", 15)).Extend(q("08:14:00", 16)).Extend(q("08:03:00", 99))
	if !slices.Equal(got.Times, []string{"0805", "0810", "0815"}) || !slices.Equal(got.Prices, []float64{11, 14, 16}) || got.Prev != 10.5 {
		t.Errorf("%+v", got)
	}
	// Over midnight in China the day goes on; at eight it ends.
	next := func(day, when string) Quote {
		v, _ := time.ParseInLocation(time.DateTime, "2026-12-"+day+" "+when, shanghai)
		return Quote{Code: "cc_doge", Price: 20, DayClose: 10.5, Time: v}
	}
	got = got.Extend(next("26", "00:01:00")).Extend(next("26", "08:00:00"))
	if got.Date != "20261225" || !slices.Equal(got.Times[3:], []string{"0005", "0800"}) {
		t.Errorf("%+v", got)
	}
	if got = got.Extend(next("26", "08:00:01")); got.Date != "20261226" || !slices.Equal(got.Times, []string{"0805"}) {
		t.Errorf("%+v", got)
	}

	// Turned away here, the Tencent series are still asked for, and the
	// quotes too.
	r.status, r.asked = map[string]int{"quotes.sina.cn": 456}, nil
	if _, err := s.Minute("cc_doge"); err != ErrBlocked {
		t.Error(err)
	}
	if _, err := s.Minute("cc_btc"); err != ErrHeld {
		t.Error(err)
	}
	if _, err := s.Minute("sh600519"); err == ErrHeld {
		t.Error("held with the coins")
	}
	polled(s, "cc_btc")
	if got := r.took(); !slices.Equal(got, []string{"hq.sinajs.cn", "quotes.sina.cn", "web.ifzq.gtimg.cn"}) {
		t.Errorf("%v", got)
	}
}
