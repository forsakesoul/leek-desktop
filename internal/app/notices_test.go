package app

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

// board answers for the announcements alone, and keeps whose were asked for.
type board struct {
	mu    sync.Mutex
	asked []string
	down  bool
	empty bool
	hold  map[string]chan struct{} // an answer waits for its channel to close
}

func (b *board) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.Contains(r.URL.Host, "np-anotice") {
		return nil, errors.New("no network")
	}
	code := r.URL.Query().Get("stock_list")
	b.mu.Lock()
	b.asked = append(b.asked, code)
	wait, down, empty := b.hold[code], b.down, b.empty
	b.mu.Unlock()
	if wait != nil {
		<-wait
	}
	if down {
		return nil, errors.New("no network")
	}
	var list []string
	// Of the clock of the tests, the 25th.
	for i, at := range []string{"2026-12-25 09:00:00:000", "2026-12-24 17:00:00:000", "2026-12-20 17:00:00:000"} {
		list = append(list, `{"art_code":"AN20261225000000000`+string(rune('1'+i))+`","display_time":"`+at+`","title_ch":"名:`+code+`的第`+string(rune('一'))+string(rune('0'+i))+`号公告","codes":[{"stock_code":"`+code+`","short_name":"名"}]}`)
	}
	if empty {
		list = nil
	}
	body := `{"data":{"list":[` + strings.Join(list, ",") + `]}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (b *board) requests() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.asked)
}

const (
	first  = "600519的第一0号公告"
	second = "600519的第一1号公告"
	spoken = first + "，今天，在浏览器中打开"
)

// posting is the plain window with a board to answer it. Answers are taken in
// as wait is called.
func posting(t *testing.T) (a *app, b *board, wait func(), now *time.Time) {
	a = newTestApp(t)
	b = &board{hold: map[string]chan struct{}{}}
	a.quotes = quote.New(&http.Client{Transport: b}, false, nil)
	at := time.Date(2026, 12, 25, 3, 30, 0, 0, time.UTC)
	a.now = func() time.Time { return at }
	answers := make(chan func(), 64)
	a.onMain = func(f func()) { answers <- f }
	a.shows = func() bool { return true }
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	a.closeDetail()
	wait = func() {
		for {
			select {
			case f := <-answers:
				f()
			case <-time.After(klinePause + 200*time.Millisecond):
				return
			}
		}
	}
	return a, b, wait, &at
}

func drawn(a *app) *ui.Tester {
	tt := ui.NewTester(a.mainView, wideW, 1100)
	tt.Advance(time.Second)
	return tt
}

func TestNoticesComeAfterThePauseUnderTheButtons(t *testing.T) {
	a, b, wait, now := posting(t)
	a.openCode("sh600519")
	tt := drawn(a)
	if !tt.HasText("公告") || !tt.HasText("正在读取…") || len(b.requests()) != 0 {
		t.Fatal("before the pause", tt.Texts(), b.requests())
	}
	button := rect(t, tt, "改别名")
	if head := rect(t, tt, "公告"); head.Y <= button.Y {
		t.Error("above the buttons", head, button)
	}
	wait()
	tt.Advance(time.Second)
	for _, want := range []string{first, "今天", "昨天", "12-20"} {
		if !tt.HasText(want) {
			t.Fatal("no", want, tt.Texts())
		}
	}
	if got := b.requests(); !slices.Equal(got, []string{"600519"}) {
		t.Fatal(got)
	}
	if moved := rect(t, tt, "改别名"); moved != button {
		t.Error("moved", button, moved)
	}
	// A new price makes none of them anew.
	id := rect(t, tt, spoken)
	a.tick()
	wait()
	if rect(t, tt, spoken) != id || len(b.requests()) != 1 {
		t.Error("asked again with the prices", b.requests())
	}

	// Reopened within half an hour nothing is asked; after it, once.
	for _, c := range []struct {
		later time.Duration
		asked int
	}{{29 * time.Minute, 1}, {2 * time.Minute, 2}} {
		*now = now.Add(c.later)
		a.closeDetail()
		a.openCode("sh600519")
		tt.Frame()
		wait()
		if got := len(b.requests()); got != c.asked {
			t.Errorf("after %v: %d requests", c.later, got)
		}
	}
}

func TestNoNoticesAndNoAnswer(t *testing.T) {
	a, b, wait, now := posting(t)
	b.empty = true
	a.openCode("sh600519")
	tt := drawn(a)
	button := rect(t, tt, "改别名")
	wait()
	tt.Advance(time.Second)
	if !tt.HasText("最近没有公告") || rect(t, tt, "改别名") != button {
		t.Fatal(tt.Texts())
	}

	b.down = true
	a.openCode("sz000001")
	tt.Frame()
	button = rect(t, tt, "改别名")
	wait()
	tt.Advance(time.Second)
	if !tt.HasText("暂时取不到") || rect(t, tt, "改别名") != button {
		t.Fatal(tt.Texts())
	}
	// Not again for five minutes, then once it is opened anew.
	b.down, b.empty = false, false
	for _, c := range []struct {
		later time.Duration
		asked int
	}{{4 * time.Minute, 2}, {2 * time.Minute, 3}} {
		*now = now.Add(c.later)
		a.closeDetail()
		a.openCode("sz000001")
		tt.Frame()
		wait()
		if got := len(b.requests()); got != c.asked {
			t.Errorf("after %v: %d requests", c.later, got)
		}
	}
	tt.Advance(time.Second)
	if !tt.HasText("000001的第一0号公告") {
		t.Fatal(tt.Texts())
	}
	// A later failure leaves the list there was.
	a.gotNotices("sz000001", a.edit.notices.era, nil, errors.New("down"))
	tt.Advance(time.Second)
	if !tt.HasText("000001的第一0号公告") || tt.HasText("暂时取不到") {
		t.Error("lost", tt.Texts())
	}
}

func TestAnAnswerLandsUnderItsOwnCode(t *testing.T) {
	a, b, wait, _ := posting(t)
	release := make(chan struct{})
	b.hold["600519"] = release
	a.openCode("sh600519")
	tt := drawn(a)
	wait()
	a.openCode("sz000001")
	tt.Frame()
	wait()
	if got := b.requests(); !slices.Equal(got, []string{"600519"}) {
		t.Fatal("more than one at a time", got)
	}
	close(release)
	wait()
	tt.Advance(time.Second)
	if tt.HasText("600519的") || !tt.HasText("000001的第一0号公告") {
		t.Error(tt.Texts())
	}
	if got := b.requests(); !slices.Equal(got, []string{"600519", "000001"}) {
		t.Error(got)
	}
}

func TestLeafingThroughAsksForTheLastAlone(t *testing.T) {
	a, b, wait, _ := posting(t)
	tt := drawn(a)
	for _, code := range []string{"sh600519", "sz000001", "sh600519", "sz000001"} {
		a.openCode(code)
		tt.Frame()
	}
	wait()
	if got := b.requests(); !slices.Equal(got, []string{"000001"}) {
		t.Error(got)
	}
}

// Nothing is asked for a window out of sight; back in sight, the refresh of the
// prices asks, once.
func TestNoticesWaitForTheWindow(t *testing.T) {
	a, b, wait, now := posting(t)
	shown := false
	a.shows = func() bool { return shown }
	a.openCode("sh600519")
	tt := drawn(a)
	wait()
	if got := b.requests(); len(got) != 0 {
		t.Fatal("asked while hidden", got)
	}
	shown = true
	for range 2 {
		a.fetchCandles()
		wait()
		*now = now.Add(time.Hour)
	}
	tt.Advance(time.Second)
	if got := b.requests(); len(got) != 1 || !tt.HasText(first) {
		t.Error(got, tt.Texts())
	}
}

func TestEachCodeHasItsOwnPause(t *testing.T) {
	a, _, _, _ := posting(t)
	answers := make(chan func(), 8)
	a.onMain = func(f func()) { answers <- f }
	a.wantNotices("sh600519")
	time.Sleep(klinePause * 2 / 3)
	a.wantNotices("sz000001")
	time.Sleep(klinePause * 2 / 3) // the first pause is over, the second is not
	for len(answers) > 0 {
		(<-answers)()
	}
	if a.edit.notices.ready {
		t.Error("asked for before it has stayed")
	}
}

func TestOnlyASharesGetTheBlock(t *testing.T) {
	a, b, wait, _ := posting(t)
	tt := drawn(a)
	for _, code := range []string{"hk00700", "usr_aapl", "sh000001", "nf_IF0", "hf_CL", "110022"} {
		a.edit.filter.Set("all")
		if code == "110022" {
			a.edit.filter.Set("g0")
		}
		a.openCode(code)
		tt.Advance(time.Second)
		wait()
		if detailCode(a.data.Data, a.edit.filter.Peek(), a.edit.opened.Peek()) != code {
			t.Fatal("not open", code)
		}
		if tt.HasText("公告") {
			t.Error(code, "has the block", tt.Texts())
		}
	}
	if got := b.requests(); len(got) != 0 {
		t.Error(got)
	}
}

func TestVeiledThereAreNoNoticesAndNoneAreAskedFor(t *testing.T) {
	defer func(mac bool) { look.Mac = mac }(look.Mac)
	look.Mac = true
	a, b, wait, _ := posting(t)
	a.openCode("sh600519")
	tt := drawn(a)
	wait()
	tt.Advance(time.Second)
	if !tt.HasText(first) {
		t.Fatal(tt.Texts())
	}
	none := func(step string, asked int) {
		t.Helper()
		tt.Advance(time.Second)
		wait()
		tt.Advance(time.Second)
		if tt.HasText("公告") || tt.HasText("正在读取") {
			t.Error(step, tt.Texts())
		}
		if got := len(b.requests()); got != asked {
			t.Error(step, "asked", b.requests())
		}
	}
	a.toggleLook()
	if a.edit.notices.got.Peek() != nil || a.edit.notices.code != "" {
		t.Error("kept", a.edit.notices.got.Peek(), a.edit.notices.code)
	}
	none("veiled", 1)
	a.openCode("sz000001")
	none("veiled, another", 1)
	tt.HoldModifiers(ui.Alt)
	if !tt.HasText("sz000001") {
		t.Fatal("Option does not unveil", tt.Texts())
	}
	none("Option over veiled", 1)
	tt.HoldModifiers(0)

	// Back on the one that was open behind the veil: it is asked for anew.
	a.toggleLook()
	tt.Advance(time.Second)
	wait()
	tt.Advance(time.Second)
	if !tt.HasText("000001的第一0号公告") || len(b.requests()) != 2 {
		t.Error("back to plain", b.requests(), tt.Texts())
	}
}

func TestANoticeOnItsWayAsTheVeilFallsIsDropped(t *testing.T) {
	a, b, wait, _ := posting(t)
	release := make(chan struct{})
	b.hold["600519"] = release
	a.openCode("sh600519")
	tt := drawn(a)
	wait()
	a.toggleLook()
	close(release)
	wait()
	tt.Advance(time.Second)
	if got := a.edit.notices.got.Peek(); got != nil {
		t.Error("kept behind the veil", got)
	}

	// Veiled and back before it arrives: it still belongs to before.
	b.mu.Lock()
	release = make(chan struct{})
	b.hold["000001"] = release
	b.mu.Unlock()
	a.toggleLook()
	a.openCode("sz000001")
	tt.Frame()
	wait()
	a.toggleLook()
	a.toggleLook()
	b.mu.Lock()
	b.down = true // the answer on its way was read before this
	b.mu.Unlock()
	a.gotNotices("sz000001", a.edit.notices.era-1, []quote.Notice{{Title: "旧的"}}, nil)
	if got := a.edit.notices.got.Peek(); got != nil {
		t.Error("taken in", got)
	}
	close(release)
}

func TestANoticeOpensInTheBrowser(t *testing.T) {
	a, _, wait, now := posting(t)
	a.openCode("sh600519")
	tt := drawn(a)
	wait()
	tt.Advance(time.Second)
	if _, ok := tt.AccessByRole(ui.RoleLink, spoken); !ok {
		t.Fatal("no link", tt.Texts())
	}
	// The second click of a double click on the row lands on nothing.
	a.edit.tapped, a.edit.tappedAt = "sh600519", *now
	press(t, tt, spoken)
	if got := tt.OpenedURLs(); len(got) != 0 {
		t.Fatal("opened by a double click", got)
	}
	*now = now.Add(doubleClick)
	press(t, tt, spoken)
	want := "https://pdf.dfcfw.com/pdf/H2_AN202612250000000001_1.pdf"
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{want}) {
		t.Fatal(got)
	}
	// From the keyboard: Tab to the second, and Enter.
	other := second + "，昨天，在浏览器中打开"
	for range 80 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused(other) {
			break
		}
	}
	if !tt.Focused(other) {
		t.Fatal("Tab does not reach it")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := tt.OpenedURLs(); len(got) != 2 || !strings.HasSuffix(got[1], "000002_1.pdf") {
		t.Error(got)
	}
}
