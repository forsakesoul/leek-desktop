package quote

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// sina.gb and tx.gbk are answers captured on 2026-12-25 at 11:35 in China.
type fake struct {
	mu               sync.Mutex
	sinaDown, txDown bool
	page             string        // what Sina answers instead of quotes
	txPage           bool          // and Tencent too
	hang             chan struct{} // holds Hong Kong's answer
	urls             []string
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	url := r.URL.String()
	f.mu.Lock()
	f.urls = append(f.urls, url)
	sina := r.URL.Host == "hq.sinajs.cn"
	down, page, hang := f.sinaDown && sina || f.txDown && !sina, f.page, f.hang
	replaced := page != "" && (sina || f.txPage)
	f.mu.Unlock()
	if hang != nil && strings.Contains(url, "r_hk") {
		<-hang
	}
	if down {
		return nil, errors.New("connection refused")
	}
	name := "testdata/tx.gbk"
	if sina {
		name = "testdata/sina.gb"
	}
	body, err := os.ReadFile(name)
	if replaced {
		body = []byte(page)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, err
}

func (f *fake) sinaRequests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, u := range f.urls {
		if strings.Contains(u, "sinajs") {
			n++
		}
	}
	return n
}

var all = []string{"sh600519", "sh000001", "sh510300", "bj920047", "hk00700", "usr_aapl", "nf_IF0", "nf_RB0", "hf_CL", "110022"}

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, shanghai)

func newStore(f *fake, now *time.Time) *Store {
	s := New(&http.Client{Transport: f}, false, nil)
	s.now = func() time.Time { return *now }
	return s
}

func refresh(s *Store, codes ...string) map[string]Quote {
	s.Refresh(codes, nil)
	s.wg.Wait()
	out := map[string]Quote{}
	for _, q := range s.Snapshot(codes) {
		out[q.Code] = q
	}
	return out
}

func TestEveryMarket(t *testing.T) {
	now := noon
	got := refresh(newStore(&fake{}, &now), all...)
	for code, price := range map[string]float64{
		"sh600519": 1531.44, "sh000001": 3568.5072, "sh510300": 3.99, "bj920047": 9.84,
		"usr_aapl": 345.67, "nf_IF0": 3844.4, "nf_RB0": 2971, "hf_CL": 80.62, "110022": 3.1067,
	} {
		q := got[code]
		if q.Price != price || q.Source != Sina || q.Name == "" || q.Time.IsZero() {
			t.Errorf("%s: %+v, want price %v from Sina", code, q, price)
		}
	}
	if q := got["hk00700"]; q.Price != 359 || q.PrevClose != 360.6 || q.Source != Tencent {
		t.Errorf("hk: %+v", q)
	}
	if q := got["nf_RB0"]; q.PrevClose != 2975 || q.Stamp() != "12-25 11:30" {
		t.Errorf("commodity future is measured against settlement: %+v", q)
	}
	if q := got["110022"]; q.Percent != 0.2487 || q.Nav != 3.099 || q.PrevNav != 3.115 {
		t.Errorf("fund: %+v", q)
	}
}

func TestSinaFailsOverToTencent(t *testing.T) {
	now := noon
	got := refresh(newStore(&fake{sinaDown: true}, &now), all...)
	for _, code := range []string{"sh600519", "sh000001", "sh510300", "bj920047", "hk00700", "usr_aapl", "hf_CL", "110022"} {
		if q := got[code]; q.Price <= 0 || q.Source != Tencent {
			t.Errorf("%s: %+v", code, q)
		}
	}
	if q := got["110022"]; q.Price != 3.099 || q.PrevNav != 3.115 {
		t.Errorf("fund falls back to the net value: %+v", q)
	}
	if q := got["nf_IF0"]; q.Price != 0 {
		t.Errorf("nf_ has no fallback: %+v", q)
	}
}

func TestUSSessions(t *testing.T) {
	f := make([]string, 36)
	f[1], f[21], f[26], f[35] = "101", "103", "100", "99"
	value := strings.Join(f, ",")
	for hour, want := range map[int][2]float64{8: {103, 99}, 12: {101, 100}, 17: {103, 101}, 22: {101, 100}} {
		q, _ := parseSina("usr_x", value, time.Date(2026, 12, 24, hour, 0, 0, 0, newYork))
		if q.Price != want[0] || q.PrevClose != want[1] {
			t.Errorf("%d:00 price %v against %v, want %v", hour, q.Price, q.PrevClose, want)
		}
	}
	f[21] = "0"
	q, _ := parseSina("usr_ixic", strings.Join(f, ","), time.Date(2026, 12, 24, 17, 0, 0, 0, newYork))
	if q.Percent != 1 {
		t.Errorf("an index after the close keeps the day's change: %+v", q)
	}
}

func TestMoneyFundAndAuction(t *testing.T) {
	q, ok := parseSinaFund("000198", "", "天弘余额宝货币,0.2038,0.74,,2026-12-24,6451.36")
	if !ok || q.Price != 0 || q.Nav != 0 {
		t.Errorf("money fund: %+v", q)
	}
	row := "x,0,10,0,0,0,9.9,0,0,0" + strings.Repeat(",0", 20) + ",2026-12-25,09:20:00"
	if q, _ := parseSina("sh600000", row, noon); q.Price != 9.9 || q.Percent > -0.9 || q.Percent < -1.1 {
		t.Errorf("auction takes the bid: %+v", q)
	}
	row = strings.Replace(row, "9.9", "0", 1)
	if q, _ := parseSina("sh600000", row, noon); q.Price != 10 || q.Percent != 0 {
		t.Errorf("auction without a bid takes the close: %+v", q)
	}
}

func TestBlockPageAndKeptValues(t *testing.T) {
	now := noon
	f := &fake{}
	s := newStore(f, &now)
	refresh(s, all...)
	f.page = "<html>login</html>"
	refresh(s, all...)
	if !s.down {
		t.Error("a 200 page without quotes counts as a failure")
	}
	f.txDown = true
	got := refresh(s, all...)
	for _, code := range all {
		if got[code].Price <= 0 {
			t.Errorf("%s was cleared by a failure", code)
		}
	}
}

func TestProbeRecoveryAndBackoff(t *testing.T) {
	now := noon
	f := &fake{sinaDown: true}
	var saved []bool
	s := newStore(f, &now)
	s.onDown = func(d bool) { saved = append(saved, d) }
	probesAfter := func(d time.Duration) int {
		now = now.Add(d)
		before := f.sinaRequests()
		refresh(s, "sh600519")
		return f.sinaRequests() - before
	}
	for _, want := range []time.Duration{1, 2, 4, 8, 10, 10} {
		f.sinaDown = true
		refresh(s, "sh600519", "110022") // fail, or already failed
		wait := want * time.Minute
		if probesAfter(wait-time.Second) != 0 || probesAfter(time.Second) != 1 {
			t.Fatalf("no probe at exactly %v", wait)
		}
		f.sinaDown = false
		if probesAfter(wait) != 1 || s.down {
			t.Fatalf("not recovered after %v", wait)
		}
	}
	now = now.Add(stableAfter)
	f.sinaDown = true
	refresh(s, "sh600519")
	if s.interval != minProbe {
		t.Errorf("interval %v after a stable spell", s.interval)
	}
	if len(saved) < 3 || !saved[0] || saved[1] {
		t.Errorf("saved %v", saved)
	}
}

func TestHangingSourceHoldsUpNoOther(t *testing.T) {
	now := noon
	f := &fake{hang: make(chan struct{})}
	s := newStore(f, &now)
	done := make(chan struct{}, 8)
	codes := []string{"sh600519", "hk00700"}
	s.Refresh(codes, func() { done <- struct{}{} })
	<-done
	s.Refresh(codes, func() { done <- struct{}{} })
	<-done
	got := s.Snapshot(codes)
	if got[0].Price == 0 || got[1].Price != 0 {
		t.Errorf("%+v", got)
	}
	close(f.hang)
	s.wg.Wait()
	if s.Snapshot(codes)[1].Price == 0 {
		t.Error("Hong Kong never arrived")
	}
	hk := 0
	for _, u := range f.urls {
		if strings.Contains(u, "r_hk") {
			hk++
		}
	}
	if hk != 1 {
		t.Errorf("%d requests piled up on the hanging source", hk)
	}
}

func TestRequests(t *testing.T) {
	now := noon
	f := &fake{}
	refresh(newStore(f, &now), "usr_brk.b")
	if !strings.HasSuffix(f.urls[0], "list=usr_brk$b") {
		t.Errorf("url %q", f.urls[0])
	}
	if tencentCode("usr_brk.b") != "usBRK.B" || tencentCode("hkhsi") != "r_hkHSI" {
		t.Error("tencent codes")
	}
}

func TestInterval(t *testing.T) {
	at := func(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, shanghai) }
	for _, c := range []struct {
		code string
		at   time.Time
		want time.Duration
	}{
		{"sh600519", at(24, 10, 0), Busy},
		{"sh600519", at(24, 15, 5), Busy},
		{"sh600519", at(24, 15, 6), Idle},
		{"sh600519", at(26, 10, 0), Idle}, // Saturday
		{"hk00700", at(25, 10, 0), Busy},  // holidays are not known
		{"nf_RB0", at(24, 23, 0), Busy},
		{"nf_AU0", at(26, 1, 0), Busy}, // Friday's night session
		{"nf_AU0", at(28, 1, 0), Idle}, // Monday has none before it
		{"hf_CL", at(26, 6, 0), Busy},
		{"nf_RB0", at(28, 10, 30), Busy}, // Monday by day
		{"hf_CL", at(28, 10, 30), Busy},
		{"nf_RB0", at(26, 10, 30), Idle}, // Saturday by day
		{"hf_CL", at(26, 10, 30), Idle},
		{"hf_CL", at(24, 8, 0), Idle},
		{"usr_aapl", at(24, 23, 0), Busy},
	} {
		if got := Interval([]string{c.code}, c.at); got != c.want {
			t.Errorf("%s at %v: %v", c.code, c.at, got)
		}
	}
}

// refusing answers as Sina does when a list has nf_NO1, or always.
type refusing struct {
	*fake
	always bool
}

func (r refusing) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := r.fake.RoundTrip(req)
	if err == nil && req.URL.Host == "hq.sinajs.cn" && (r.always || strings.Contains(req.URL.String(), "nf_NO1")) {
		res.Body = io.NopCloser(strings.NewReader(`var hq_str_sys_auth="FAILED";`))
	}
	return res, err
}

func TestFailedAsksOneByOne(t *testing.T) {
	f := &fake{}
	s := New(&http.Client{Transport: refusing{fake: f}}, false, nil)
	codes := []string{"sh600519", "nf_NO1", "nf_IF0", "bad,code"}
	s.now = func() time.Time { return noon }
	got := refresh(s, codes...)
	if s.down || got["sh600519"].Source != Sina || got["nf_IF0"].Source != Sina || !got["nf_NO1"].Bad || !got["bad,code"].Bad || got["sh600519"].Bad {
		t.Fatalf("down %v, %+v", s.down, got)
	}
	f.urls = nil
	refresh(s, codes...)
	if len(f.urls) != 1 || strings.Contains(f.urls[0], "NO1") || strings.Contains(f.urls[0], "bad") {
		t.Errorf("the next round asks for %q", f.urls)
	}
	s.now = func() time.Time { return noon.Add(refusedFor) }
	f.urls = nil
	refresh(s, codes...)
	if !slices.ContainsFunc(f.urls, func(u string) bool { return strings.Contains(u, "NO1") }) {
		t.Errorf("a refused code is never tried again: %q", f.urls)
	}

	s = New(&http.Client{Transport: refusing{fake: &fake{}, always: true}}, false, nil)
	got = refresh(s, "sh600519", "nf_IF0")
	if !s.down || got["sh600519"].Source != Tencent || got["nf_IF0"].Bad {
		t.Errorf("a source refusing everything is down: %+v", got)
	}
}

func TestTimeZones(t *testing.T) {
	now := noon
	sina := refresh(newStore(&fake{}, &now), "usr_aapl", "hk00700")
	tencent := refresh(newStore(&fake{sinaDown: true}, &now), "usr_aapl")
	// 09:08 in China against 13:00 the day before in New York, 02:00 in China.
	if a, b := sina["usr_aapl"].Stamp(), tencent["usr_aapl"].Stamp(); a != "12-25 09:08" || b != "12-25 02:00" {
		t.Errorf("Sina %q, Tencent %q", a, b)
	}
	if q := sina["hk00700"]; q.Currency != "HKD" || q.Time.Location() != hongkong {
		t.Errorf("%+v", q)
	}
	if q := tencent["usr_aapl"]; q.Currency != "USD" || q.Time.Location() != newYork {
		t.Errorf("%+v", q)
	}
}

func TestDayClose(t *testing.T) {
	f := make([]string, 36)
	f[1], f[21], f[26], f[35] = "101", "103", "100", "99"
	for hour, want := range map[int]float64{8: 99, 12: 100, 17: 100, 22: 100} {
		q, _ := parseSina("usr_x", strings.Join(f, ","), time.Date(2026, 12, 24, hour, 0, 0, 0, newYork))
		if q.DayClose != want {
			t.Errorf("%d:00 day close %v, want %v", hour, q.DayClose, want)
		}
	}
	f[35] = "0"
	if q, _ := parseSina("usr_x", strings.Join(f, ","), time.Date(2026, 12, 24, 8, 0, 0, 0, newYork)); q.DayClose != 100 {
		t.Errorf("no late close: %v", q.DayClose)
	}
}

func TestRawPercentAndBidlessFuture(t *testing.T) {
	if q := build("sh600000", "x", "1", "1.0000", "1.00004", "1", "1"); q.Percent < 0.0039 {
		t.Errorf("percent is rounded away: %v", q.Percent)
	}
	row := "80,,0,0,81,79,02:00:00,79,79,0,0,0,2026-12-25,x,0"
	if q, _ := parseSina("hf_X", row, noon); q.Price != 80 {
		t.Errorf("no bid and ask replaced the price with %v", q.Price)
	}
}

func TestNavNeverGoesBack(t *testing.T) {
	s := New(nil, false, nil)
	s.merge(map[string]Quote{"110022": {Price: 3.2, Nav: 3.2, NavDate: "2026-12-25"}})
	s.merge(map[string]Quote{"110022": {Price: 3.1, Nav: 3.1, NavDate: "2026-12-24"}})
	if q := s.quotes["110022"]; q.Price != 3.2 || q.NavDate != "2026-12-25" {
		t.Errorf("older net value taken: %+v", q)
	}
	s.merge(map[string]Quote{"110022": {Price: 3.3, Nav: 3.1, NavDate: "2026-12-24", Estimated: true}})
	if q := s.quotes["110022"]; q.Price != 3.3 || q.Nav != 3.2 || q.NavDate != "2026-12-25" {
		t.Errorf("an estimate keeps the newer net value: %+v", q)
	}
}

func TestSearchAndFutures(t *testing.T) {
	s := New(&http.Client{Transport: roundTrip(`v_hint="us~brk.b.n~\u4f2f\u514b~bkxe~GP^hk~00700~\u817e\u8baf~TXKG~GP^jj~007000~x~x~KJ"`)}, false, nil)
	got, err := s.Search("x")
	want := []Match{{"usr_brk.b", "伯克", "bkxe", false}, {"hk00700", "腾讯", "txkg", false}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %+v", err, got)
	}
	if abbr, err := s.Abbr("hk00700"); abbr != "txkg" || err != nil {
		t.Errorf("abbr %q %v", abbr, err)
	}
	for in, want := range map[string]string{"IF0": "nf_IF0", "cnf_rb0": "nf_RB0", "hf_cl": "hf_CL", "nf_IF0": "nf_IF0", "sh600519": "", "110022": "", "茅台": ""} {
		if got := Futures(in); got != want {
			t.Errorf("Futures(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMinutes(t *testing.T) {
	body := `{"code":0,"data":{"sh600519":{"data":{"data":["0930 1518.75 1 1","0931 1527.61 2 2","bad"]},"qt":{"sh600519":["1","x","600519","1531.44","1526.75"],"market":["y"]}}}}`
	s := New(&http.Client{Transport: roundTrip(body)}, false, nil)
	got, err := s.Minute("sh600519")
	if err != nil || got.Prev != 1526.75 || !slices.Equal(got.Prices, []float64{1518.75, 1527.61}) || got.Times[0] != "0930" {
		t.Errorf("%v %+v", err, got)
	}
	for _, code := range []string{"nf_IF0", "110022", "usr_aapl"} {
		if _, err := s.Minute(code); err == nil {
			t.Errorf("%s has a series", code)
		}
	}
	closed := New(&http.Client{Transport: roundTrip(`{"data":{"usAAPL":{"data":{"data":["1300 345.67 1"]},"qt":{"usAAPL":["1","x","x","345","342"]}}}}`)}, false, nil)
	if _, err := closed.Minute("usr_aapl"); err != ErrNoSeries {
		t.Errorf("one point is no series: %v", err)
	}
}

type roundTrip string

func (body roundTrip) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

func TestFundWithoutAnEstimate(t *testing.T) {
	q, ok := parseSinaFund("217022", "", "招商产业债券A,1.8688,2.1,1.8600,2026-12-24,1")
	if !ok || q.Price != 1.8688 || q.Estimated || q.Percent < 0.47 || q.Percent > 0.48 {
		t.Errorf("%+v", q)
	}
}

func TestEmptyAnswer(t *testing.T) {
	now := noon
	f := &fake{page: `var hq_str_nf_ZZ9="";var hq_str_fu_999999="";var hq_str_f_999999="";`}
	s := newStore(f, &now)
	got := refresh(s, "nf_ZZ9", "999999")
	if !got["nf_ZZ9"].Empty || !got["999999"].Empty || !s.Loaded([]string{"nf_ZZ9", "999999"}) || s.Known("nf_ZZ9") {
		t.Fatalf("%+v", got)
	}
	f.page = ""
	if got := refresh(s, "nf_RB0"); got["nf_RB0"].Price <= 0 || !s.Known("nf_RB0") {
		t.Fatalf("%+v", got)
	}
	f.page = `var hq_str_nf_RB0="";`
	if got := refresh(s, "nf_RB0"); got["nf_RB0"].Price <= 0 || got["nf_RB0"].Empty {
		t.Errorf("an empty answer took the price: %+v", got)
	}
}

func TestBothDownIsNotSina(t *testing.T) {
	now := noon
	f := &fake{sinaDown: true, txDown: true}
	s := newStore(f, &now)
	refresh(s, "sh600519")
	if s.down {
		t.Error("Sina was blamed for the network")
	}
}

func TestHongKongCurrency(t *testing.T) {
	f := make([]string, 78)
	f[3], f[4], f[75] = "100", "99", "CNY"
	f[20] = "USD" // a name or note elsewhere is not the currency
	if q, _ := parseTencent("hk80700", strings.Join(f, "~")); q.Currency != "CNY" {
		t.Errorf("%q", q.Currency)
	}
	f[75] = ""
	if q, _ := parseTencent("hk00700", strings.Join(f, "~")); q.Currency != "HKD" {
		t.Errorf("%q", q.Currency)
	}
}

type status struct {
	code int
	body string
	n    *int
}

func (s status) RoundTrip(*http.Request) (*http.Response, error) {
	*s.n++
	return &http.Response{StatusCode: s.code, Body: io.NopCloser(strings.NewReader(s.body))}, nil
}

// A login page answers 200 to both sources.
func TestLoginPageIsNotSina(t *testing.T) {
	now := noon
	f := &fake{page: "<html>login</html>", txPage: true}
	s := newStore(f, &now)
	refresh(s, all...)
	if s.down {
		t.Error("recorded Sina as down")
	}
}

func TestBlockedSeriesAreLeftAlone(t *testing.T) {
	for _, c := range []status{{code: 501}, {code: 403}, {code: 429}, {code: 200, body: "<html>blocked</html>"}} {
		c.n = new(int)
		s := New(&http.Client{Transport: c}, false, nil)
		now := noon
		s.now = func() time.Time { return now }
		for _, code := range []string{"sh600519", "sh000001", "hk00700"} {
			if _, err := s.Minute(code); err != ErrBlocked && err != ErrHeld {
				t.Fatalf("%d: %v", c.code, err)
			}
		}
		now = now.Add(blockedFor - time.Second)
		s.Minute("sh600519")
		if *c.n != 1 {
			t.Errorf("%d: %d requests while blocked", c.code, *c.n)
		}
		now = now.Add(time.Second)
		s.Minute("sh600519")
		if *c.n != 2 {
			t.Errorf("%d: not tried again", c.code)
		}
	}
}

func TestSeriesGrowsFromQuotes(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 24, h, m, 30, 0, shanghai) }
	q := func(t time.Time, price float64) Quote {
		return Quote{Code: "sh600519", Price: price, DayClose: 10, Time: t}
	}
	var s Series
	s = s.Extend(q(at(9, 30), 10))
	old := s.Extend(q(at(9, 31), 11))
	s = old.Extend(q(at(9, 31), 12)).Extend(q(at(9, 30), 9))
	if !slices.Equal(s.Prices, []float64{10, 12}) || old.Prices[1] != 11 || s.Prev != 10 {
		t.Errorf("%+v %+v", s, old)
	}
	if next := s.Extend(q(at(9, 30).AddDate(0, 0, 1), 13)); len(next.Prices) != 1 || next.Date != "20261225" {
		t.Errorf("%+v", next)
	}
	us := Quote{Code: "usr_aapl", Price: 1, Time: at(22, 30)}
	if got := (Series{}).Extend(us); got.Times[0] != "0930" {
		t.Errorf("US minutes are in New York: %+v", got)
	}
}
