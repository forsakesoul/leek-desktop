package app

import (
	"log"
	"maps"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

const (
	noticesFresh = 30 * time.Minute
	noticesRetry = 5 * time.Minute
)

// noticed is what came of the last request for one code.
type noticed struct {
	list   []quote.Notice // the last that came
	came   bool           // one has
	failed bool           // the last request did
	at     time.Time
}

// noticesState is the announcements had of each code, in memory alone.
type noticesState struct {
	code  string                         // on show in the detail
	seq   int                            // of what is on show, to drop a pause overtaken
	ready bool                           // it has stayed there long enough to be asked for
	busy  bool                           // one request at a time
	era   int                            // moves as they are forgotten, to drop an answer on its way
	got   *ui.Signal[map[string]noticed] // replaced whole
}

func newNotices() noticesState {
	return noticesState{got: ui.NewSignalFunc(map[string]noticed(nil), nil)}
}

// wantNotices is told whose announcements the detail shows, "" for nobody's.
func (a *app) wantNotices(code string) {
	n := &a.edit.notices
	if !a.data.Plain || !quote.HasNotices(code) {
		code = ""
	}
	if code == n.code {
		return
	}
	n.code, n.ready = code, false
	n.seq++
	if code == "" {
		return
	}
	seq := n.seq
	time.AfterFunc(klinePause, func() {
		a.onMain(func() {
			if seq == a.edit.notices.seq {
				a.edit.notices.ready = true
				a.fetchNotices()
			}
		})
	})
}

// forgetNotices leaves no trace of them behind the veil, so that the plain
// look asks again.
func (a *app) forgetNotices() {
	a.wantNotices("")
	a.edit.notices.era++
	a.edit.notices.got.Set(nil)
}

// fetchNotices asks for those of the code on show, if none are fresh.
func (a *app) fetchNotices() {
	n := &a.edit.notices
	if n.busy || !n.ready || !a.data.Plain || !a.shows() {
		return
	}
	code, era := n.code, n.era
	had, asked := n.got.Peek()[code]
	keep := noticesFresh
	if had.failed {
		keep = noticesRetry
	}
	if asked && a.now().Sub(had.at) < keep {
		return
	}
	n.busy = true
	go func() {
		list, err := a.quotes.Notices(code)
		a.onMain(func() { a.gotNotices(code, era, list, err) })
	}()
}

// firstNotices is for a code whose pause ran out while nothing showed. The
// rest are asked for as a detail is opened, not along with the prices.
func (a *app) firstNotices() {
	if _, asked := a.edit.notices.got.Peek()[a.edit.notices.code]; !asked {
		a.fetchNotices()
	}
}

// gotNotices takes in an answer. A failure leaves what there was.
func (a *app) gotNotices(code string, era int, list []quote.Notice, err error) {
	n := &a.edit.notices
	n.busy = false
	if era == n.era && a.data.Plain {
		all := maps.Clone(n.got.Peek())
		if all == nil {
			all = map[string]noticed{}
		}
		was := all[code]
		if err != nil {
			log.Print("notices: ", err)
		} else {
			was.list, was.came = list, true
		}
		was.failed, was.at = err != nil, a.now()
		all[code] = was
		n.got.Set(all)
		a.wake()
	}
	a.fetchNotices()
}

// noticeBlock is the block as drawn.
type noticeBlock struct {
	rows  [3]struct{ title, day, url string }
	n     int
	state string // in place of the rows
}

// noticesOf is the end of the detail: it comes late, and nothing is below it
// to be pushed.
func (a *app) noticesOf(l look.Look, code string, width float32) {
	a.wantNotices(code)
	// By the look chosen: holding Option over the veiled one shows none.
	if !a.guided(l) || !quote.HasNotices(code) {
		return
	}
	c, words := ui.Current(), l.NoticeWords()
	ui.Column().Style(s.Shrink(0), s.Margin(10, 0, 0)).Children(func() {
		divider()
		ui.Text(words.Head).Style(muted, s.Padding(8, 0, 2))
		made := ui.NewMemo(func() noticeBlock {
			a.prices.Get() // for the day to turn
			got, had := a.edit.notices.got.Get()[code]
			switch {
			case !had:
				return noticeBlock{state: words.Reading}
			case !got.came:
				return noticeBlock{state: words.Failed}
			case len(got.list) == 0:
				return noticeBlock{state: words.None}
			}
			block := noticeBlock{n: min(len(got.list), 3)}
			for i, it := range got.list[:block.n] {
				block.rows[i] = struct{ title, day, url string }{it.Title, l.NoticeDay(it.At, a.now()), it.URL}
			}
			return block
		})
		ui.DynamicOn(made.Get, func(block noticeBlock) {
			if block.n == 0 {
				ui.Text(block.state).Style(muted, s.Padding(4, 0))
				return
			}
			lines := 1
			if width <= detailWidth {
				lines = 2
			}
			for i, row := range block.rows[:block.n] {
				// Out by its padding, so that the words line up with those above.
				ui.ButtonBase().Key("notice-"+strconv.Itoa(i)).Role(ui.RoleLink).Label(l.NoticeSpoken(row.title, row.day)).
					OnClick(a.calm(func() { c.OpenURL(row.url) })).
					Style(s.Gap(10), s.Align(s.Start), s.Padding(4, 6), s.Margin(0, -6), s.Radius(5), s.Cursor(s.CursorPointer), s.Hover(s.Background(colorSel), s.Underline(true))).
					Children(func() {
						ui.Text(row.title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12.5), s.LineHeight(1.36), s.MaxLines(lines)).TooltipTruncated()
						ui.Text(row.day).Style(muted, digits, s.FontSize(11.5), s.LineHeight(1.48), s.Shrink(0), s.SingleLine(true), s.Underline(false))
					})
			}
		})
	})
}
