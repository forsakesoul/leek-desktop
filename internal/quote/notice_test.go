package quote

import (
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func answering(art, at, title, stock string) string {
	return `{"data":{"list":[{"art_code":"` + art + `","display_time":"` + at + `","title_ch":"` + title + `","codes":[{"stock_code":"` + stock + `","short_name":"贵州茅台"}]}]}}`
}

func TestParseNotices(t *testing.T) {
	now := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)
	b, err := os.ReadFile("testdata/notices_600519.json") // as answered
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseNotices(string(b), "sh600519", now)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, n := range got {
		titles = append(titles, n.Title)
	}
	if want := []string{"2026年中期权益分派实施公告", "第五届董事会2026年度第八次会议决议公告", "2026年中期利润分配方案公告"}; !slices.Equal(titles, want) {
		t.Fatalf("%q", titles)
	}
	if got[0].URL != "https://pdf.dfcfw.com/pdf/H2_AN202612111832628858_1.pdf" {
		t.Error(got[0].URL)
	}
	// display_time is Beijing's.
	if want := time.Date(2026, 12, 11, 9, 5, 2, 0, time.UTC); !got[0].At.Equal(want) {
		t.Error(got[0].At)
	}

	const art, at = "AN202612241234567890", "2026-12-24 17:05:02:333"
	for _, c := range []struct{ name, body, want string }{
		{"plain", answering(art, at, "贵州茅台:公告", "600519"), "公告"},
		{"wide colon", answering(art, at, "贵州茅台：公告", "600519"), "公告"},
		{"said twice", answering(art, at, "贵州茅台:贵州茅台公告", "600519"), "公告"},
		{"the full name", answering(art, at, "贵州茅台:贵州茅台股份有限公司章程", "600519"), "贵州茅台股份有限公司章程"},
		{"the longer name", answering(art, at, "贵州茅台:贵州茅台酒股份有限公司章程", "600519"), "贵州茅台酒股份有限公司章程"},
		{"another full name", strings.Replace(answering(art, at, "宁德时代:宁德时代新能源科技股份有限公司章程", "600519"), `"short_name":"贵州茅台"`, `"short_name":"宁德时代"`, 1), "宁德时代新能源科技股份有限公司章程"},
		{"no name", answering(art, at, "关于分红的公告", "600519"), "关于分红的公告"},
		{"marks", answering(art, at, `贵州茅台:\u202e公\u0007告\u2066全\n文\u200f\u061c\u200b`, "600519"), "公告全 文"},
		{"long", answering(art, at, strings.Repeat("长", 130), "600519"), strings.Repeat("长", 100)},
		{"nothing left", answering(art, at, "贵州茅台:", "600519"), ""},
		{"another share", answering(art, at, "公告", "000001"), ""},
		{"a path for a code", answering("AN202612241234567890/../x", at, "公告", "600519"), ""},
		{"a short code", answering("AN123", at, "公告", "600519"), ""},
		{"an address for a code", answering("https://example.com", at, "公告", "600519"), ""},
		{"no time", answering(art, "soon", "公告", "600519"), ""},
		{"old", answering(art, "2026-11-20 17:00:00:000", "公告", "600519"), ""},
		{"empty", `{"data":{"list":[]}}`, ""},
	} {
		got, err := parseNotices(c.body, "sh600519", now)
		title := ""
		if len(got) == 1 {
			title = got[0].Title
		}
		if err != nil || title != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, title, err, c.want)
		}
	}
	for _, body := range []string{"<html>403</html>", "", `{"success":0,"data":null}`, `{}`} {
		if _, err := parseNotices(body, "sh600519", now); err == nil {
			t.Errorf("%q read", body)
		}
	}
}

func TestOnlyASharesHaveNotices(t *testing.T) {
	for _, code := range []string{"sh600519", "sh688981", "sz000001", "sz300750", "bj920047", "bj830799"} {
		if !HasNotices(code) {
			t.Error("none for", code)
		}
	}
	for _, code := range []string{"", "sh000001", "sz399001", "bj899050", "sh510300", "sz159915", "sh900901", "sz200002", "sh110000", "sz123000", "hk00700", "hkHSI", "usr_aapl", "110022", "nf_IF0", "hf_CL", "btc"} {
		if HasNotices(code) {
			t.Error("some for", code)
		}
	}
}

type trip func(*http.Request) (*http.Response, error)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNoticesAskForTheShareAloneAndNameItInNoError(t *testing.T) {
	var asked []string
	status, down := 200, false
	s := New(&http.Client{Transport: trip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		if r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
			t.Error("headers", r.Header)
		}
		if down {
			return nil, errors.New("no network")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"data":{"list":[]}}`))}, nil
	})}, false, nil)
	if _, err := s.Notices("sh600519"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Notices("hk00700"); err != nil || len(asked) != 1 {
		t.Fatal(asked, err)
	}
	want := "https://np-anotice-stock.eastmoney.com/api/security/ann?sr=-1&page_size=3&page_index=1&client_source=web&f_node=0&s_node=0&ann_type=A&stock_list=600519"
	if asked[0] != want {
		t.Error(asked[0])
	}
	for _, c := range []struct {
		status int
		down   bool
	}{{403, false}, {429, false}, {200, true}} {
		status, down = c.status, c.down
		before := len(asked)
		_, err := s.Notices("sh600519")
		if err == nil || strings.Contains(err.Error(), "600519") || strings.Contains(err.Error(), "eastmoney") {
			t.Errorf("%+v: %v", c, err)
		}
		if len(asked) != before+1 {
			t.Errorf("%+v: asked %d times", c, len(asked)-before)
		}
	}
}
