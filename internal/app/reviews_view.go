// What the reviews look like: their page, their dialogs and the block of the
// detail.
package app

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/review"
)

// The kinds of dialog of the reviews.
const (
	dialogNotice = iota
	dialogNew
	dialogAdd     // picked from what is listed
	dialogConfirm // the codes are given
	dialogTrash
	dialogMessage
)

type reviewDialog struct {
	kind     int
	key      string
	version  string
	day      string
	codes    []string
	thenOpen bool
	then     func() // of the notice
	says     say    // of a message; with a key, the file may be shown

	date   *ui.Signal[time.Time]
	note   *ui.Signal[bool] // the date picked has yet to come
	filter *ui.Signal[string]
	checks map[string]*ui.Signal[bool]
	have   map[string]bool // in the review already
}

// picked is what is checked and not in the review yet.
func (d *reviewDialog) picked() []string {
	var out []string
	for _, code := range d.codes {
		if on := d.checks[code]; on != nil && on.Peek() && !d.have[code] {
			out = append(out, code)
		}
	}
	return out
}

func (a *app) showReviewDialog(d *reviewDialog) {
	r := &a.reviews
	r.dlg = d
	r.seq.Set(r.seq.Peek() + 1)
	r.open.Set(true)
	a.wake()
}

func (a *app) closeReviewDialog() {
	a.reviews.dlg = nil
	a.reviews.open.Set(false)
}

func (a *app) reviewDialogs(l look.Look) {
	r := &a.reviews
	ui.Dialog(r.open, func(panel ui.Element) {
		panel.Label(l.ReviewWords().Title).Style(s.Width(400), s.Gap(10))
		ui.DynamicOn(r.seq.Get, func(int) {
			d := r.dlg
			if d == nil || !a.layout.Peek().Plain {
				return
			}
			ui.Column().Style(s.Gap(10)).Children(func() { a.reviewDialogBody(l, d) })
		})
	})
}

func (a *app) reviewDialogBody(l look.Look, d *reviewDialog) {
	r := &a.reviews
	w := l.ReviewWords()
	title := func(text string) { ui.Text(text).Style(s.FontWeight(s.Semibold)) }
	buttons := func(children func()) {
		ui.Row().Style(s.Justify(s.End), s.Gap(8), s.Wrap(true)).Children(children)
	}
	cancel := func() { ui.Button(w.Cancel).OnClick(a.closeReviewDialog) }
	switch d.kind {
	case dialogNotice:
		title(w.NoticeTitle)
		if a.syncWords(l) {
			for _, line := range l.ReviewNotice() {
				ui.Text(line)
			}
		} else {
			ui.Text(w.NoticeBody)
		}
		ui.Text(w.NoticeApps).Style(muted)
		buttons(func() {
			cancel()
			ui.Button(w.NoticeGo).Key("review-told").OnClick(func() {
				then := d.then
				a.closeReviewDialog()
				then()
			})
		})
	case dialogNew:
		title(w.Write)
		ui.Row().Style(across).Children(func() {
			ui.Text(w.Date)
			ui.DateInput(d.date).Label(w.Date).OnChange(func() { d.note.Set(false) })
		})
		ui.Text(w.Attach).Style(muted)
		a.picks(l, d)
		ui.Dynamic(func() {
			day := d.date.Get().Format(time.DateOnly)
			_, found, several := ofDay(r.list.Get(), day)
			switch {
			case d.note.Get():
				ui.Text(w.Future).Style(muted)
			case found || several:
				ui.Text(w.Written).Style(muted)
			}
		})
		buttons(func() {
			cancel()
			ui.Button(w.Go).Key("review-write").OnClick(a.writeReview)
		})
	case dialogAdd:
		title(l.AddTitle(d.day))
		a.picks(l, d)
		ui.Text(w.AddNote).Style(muted)
		buttons(func() {
			cancel()
			ui.Button(w.Add).Key("review-add").OnClick(a.addPicked)
		})
	case dialogConfirm:
		title(l.AddTitle(d.day))
		for _, code := range d.codes {
			ui.Text(a.nameOf(code))
		}
		ui.Text(w.AddNote).Style(muted)
		buttons(func() {
			cancel()
			ui.Button(w.Add).Key("review-add").OnClick(a.addPicked)
		})
	case dialogTrash:
		title(w.TrashTitle)
		ui.Text(l.Trashed(d.key))
		ui.Text(w.TrashNote).Style(muted)
		buttons(func() {
			cancel()
			ui.Button(w.TrashGo).Key("review-trash-go").OnClick(func() { a.trashReview(d.key) })
		})
	case dialogMessage:
		ui.Text(d.says(l))
		buttons(func() {
			if d.key != "" {
				ui.Button(l.Reveal()).Key("review-reveal").OnClick(func() { a.revealReview(d.key) })
			}
			ui.Button(w.OK).Key("review-ok").OnClick(a.closeReviewDialog)
		})
	}
}

// picks is the boxes of what may be attached, with a filter of this machine's.
func (a *app) picks(l look.Look, d *reviewDialog) {
	w := l.ReviewWords()
	ui.SearchField(d.filter).Placeholder(w.Filter).Label(w.Filter).Key("review-picks")
	ui.ScrollView().Label(w.Attach).Style(s.MaxHeight(260), s.Shrink(0)).Children(func() {
		ui.Dynamic(func() {
			typed := strings.ToLower(strings.TrimSpace(d.filter.Get()))
			ui.Column().Style(s.Gap(2)).Children(func() {
				for _, code := range d.codes {
					name := a.nameOf(code)
					if typed != "" && !strings.Contains(strings.ToLower(name+" "+code), typed) {
						continue
					}
					label := name
					if _, held := a.data.Holdings[code]; held {
						label += " · " + w.Held
					}
					ui.Checkbox(d.checks[code], label).Key("pick-" + code).Disabled(d.have[code])
				}
			})
		})
	})
}

// reviewPage is the list of reviews beside the one chosen, or in a narrow
// window one of the two.
func (a *app) reviewPage(c *ui.Context, l look.Look) {
	r := &a.reviews
	size := c.Size()
	shape := ui.NewMemo(func() [2]bool { // wide, reading
		return [2]bool{size.Get().Width >= wideEnough, r.reading.Get()}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		switch {
		case r.query.Peek() != "":
			r.query.Set("")
			a.searchReviews()
		case size.Peek().Width < wideEnough && r.reading.Peek():
			r.reading.Set(false)
		}
	})
	// The one the arrows come to is read.
	ui.Watch(r.sel.Get, func(string, string) { a.chosen() })
	ui.DynamicOn(shape.Get, func(v [2]bool) {
		wide, reading := v[0], v[1]
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			if wide || !reading {
				a.reviewList(c, l, wide)
			}
			if wide {
				ui.Box().Style(s.Width(1), s.Background(colorLine), s.Shrink(0))
			}
			if wide || reading {
				a.reviewReader(c, l, wide)
			}
		})
	})
}

func (a *app) reviewList(c *ui.Context, l look.Look, wide bool) {
	r := &a.reviews
	w := l.ReviewWords()
	column := ui.Column().Style(s.MinHeight(0), s.Shrink(0))
	if wide {
		column.Style(s.Width(listWidth))
	} else {
		column.Style(s.Grow(1), s.MinWidth(0))
	}
	column.Children(func() {
		ui.Row().Style(across, s.Gap(6), s.Padding(14, 12, 8)).DragWindow().Children(func() {
			search := ui.SearchField(r.query).Placeholder(w.Search).OnChange(a.searchReviews)
			search.Label(w.Search).Key("review-search").Style(s.Grow(1), s.MinWidth(0))
			if r.seek {
				r.seek = false
				search.Focus()
			}
			ui.Shortcut(ui.Cmd, ui.KeyF, func() { search.Focus() })
			ui.Button(w.Write).Key("review-new").OnClick(a.newReview).Style(small, s.Shrink(0))
		})
		ui.Row().Style(across, s.Gap(6), s.Padding(0, 12, 8)).Children(func() {
			ui.SelectNamed(r.when, []string{"all", "week", "month", "d90", "pick"}, l.Range).Label(w.Date).Style(s.Grow(1), s.MinWidth(0)).OnChange(func() {
				if r.when.Peek() == "pick" {
					a.pickRange()
				}
				a.settleReview()
			})
			// Every code any review names, the latest name of each.
			names := ui.NewMemoFunc(func() map[string]string {
				out := map[string]string{}
				for _, m := range r.list.Get() {
					for _, st := range m.Stocks {
						if _, had := out[st.Code]; !had {
							out[st.Code] = st.Name
						}
					}
				}
				return out
			}, nil)
			options := func() []string {
				out := []string{""}
				for _, m := range r.list.Get() {
					for _, st := range m.Stocks {
						if !slices.Contains(out, st.Code) {
							out = append(out, st.Code)
						}
					}
				}
				return out
			}
			ui.SelectNamed(r.stock, options, func(code string) string {
				if code == "" {
					return w.AllStocks
				}
				data := a.saved.Get()
				return l.Stocked(names.Get()[code], slices.Contains(data.Codes(), code))
			}).Label(w.AllStocks).Style(s.Grow(1), s.MinWidth(0)).OnChange(a.settleReview)
			iconButton("review-refresh", w.Refresh, "↻", a.refreshReviews)
		})
		ui.DynamicOn(func() bool { return r.when.Get() == "pick" }, func(picking bool) {
			if !picking {
				return
			}
			ui.Row().Style(across, s.Gap(6), s.Padding(0, 12, 8)).Children(func() {
				ui.DateInput(r.from).Label(w.From).Style(s.Grow(1), s.MinWidth(0)).OnChange(a.settleReview)
				ui.DateInput(r.to).Label(w.To).Style(s.Grow(1), s.MinWidth(0)).OnChange(a.settleReview)
			})
		})
		ui.Dynamic(func() {
			if !a.filtered() {
				return
			}
			ui.Row().Style(across, s.Justify(s.SpaceBetween), s.Padding(0, 18, 6)).Children(func() {
				ui.Text(l.Reviews(len(a.shownReviews()))).Style(muted)
				ui.Button(w.Clear).Key("review-clear").OnClick(a.clearReviewFilters).Style(small)
			})
		})
		ui.Dynamic(func() {
			from, to, dated := a.reviewRange()
			var empty string
			switch {
			case r.unfound.Get() != nil:
				empty = l.ReviewNotSearched(r.unfound.Get()(l))
			case r.failed.Get() != nil:
				empty = r.failed.Get()(l)
			case !r.loaded.Get():
				empty = w.Reading
			case len(a.shownReviews()) > 0:
				return
			case dated && from > to:
				empty = w.Reversed
			case a.filtered():
				empty = w.NoMatch
			default:
				if a.syncWords(l) {
					a.noReview(l)
					return
				}
				empty = w.Empty
			}
			ui.Text(empty).Style(muted, s.Padding(18))
		})
		a.reviewRows(l, wide)
	})
}

// reviewRow is one row of the list.
type reviewRow struct {
	day, week, file, line, names, query string
}

func (a *app) reviewRowOf(l look.Look, key string) reviewRow {
	r := &a.reviews
	list := r.list.Get()
	i := slices.IndexFunc(list, func(m review.Meta) bool { return m.Key == key })
	if i < 0 {
		return reviewRow{}
	}
	m := list[i]
	w := l.ReviewWords()
	row := reviewRow{day: m.Day, week: l.Weekday(m.Day)}
	switch {
	case m.Day == "":
		row.day, row.file = w.Unfiled, m.Key
	case slices.ContainsFunc(list, func(o review.Meta) bool { return o.Day == m.Day && o.Key != m.Key }):
		row.file = m.Key
	}
	var names []string
	for _, st := range m.Stocks {
		names = append(names, st.Name)
	}
	row.names = strings.Join(names, "、")
	switch hits := r.hits.Get(); {
	case m.Problem != nil:
		row.line = w.Unreadable + "：" + l.ReviewError(m.Problem)
	case hits != nil:
		row.query = strings.TrimSpace(r.query.Peek())
		row.line = around(hits[key], row.query)
	case m.Gist != "":
		row.line = m.Gist
	default:
		row.line = w.NoBlank
	}
	return row
}

// around cuts line to begin a little before what was searched for.
func around(line, query string) string {
	low := []rune(strings.ToLower(line))
	text := []rune(line)
	i := strings.Index(string(low), strings.ToLower(query))
	if i < 0 || len(low) != len(text) {
		return line
	}
	if at := len([]rune(string(low)[:i])) - 14; at > 0 {
		return "…" + string(text[at:])
	}
	return line
}

func (a *app) reviewRows(l look.Look, wide bool) {
	r := &a.reviews
	w := l.ReviewWords()
	keys := ui.NewMemoFunc(func() []string {
		var out []string
		for _, m := range a.shownReviews() {
			out = append(out, m.Key)
		}
		return out
	}, slices.Equal[[]string])
	list := ui.List(keys.Get, func(key string) string { return key }, func(key string, row ui.ListRow) {
		row.Element().Style(s.Hover(s.Background(colorSel))).OnClick(func() {
			r.sel.Set(key)
			r.reading.Set(true)
		})
		made := ui.NewMemo(func() reviewRow { return a.reviewRowOf(l, key) })
		ui.DynamicOn(made.Get, func(it reviewRow) {
			ui.Column().Style(s.Padding(8, 18), s.Gap(2)).Children(func() {
				ui.Row().Style(across, s.Gap(8)).Children(func() {
					ui.Text(it.day).Style(digits, s.FontWeight(s.Medium), s.Grow(1))
					ui.Text(it.week).Style(muted)
				})
				if it.file != "" {
					ui.Text(it.file).Style(muted, oneRow)
				}
				line := ui.Text(it.line).Style(muted, s.FontSize(12), s.MaxLines(2))
				if it.query != "" {
					line.HighlightText(&ui.TextHighlight{Terms: func() []string { return []string{strings.TrimSpace(r.query.Get())} }, Color: s.Palette.Selection})
				}
				if it.names != "" {
					ui.Text(it.names).Style(muted, oneRow)
				}
			})
		})
	}).SelectionColor(colorSel).Select(r.sel).OnActivate(func(string) { r.reading.Set(true) })
	list.Label(w.Title).Style(s.Grow(1), s.MinHeight(0))
	// Once, after a jump: nothing else moves the list from where it was left.
	ui.Watch(func() int {
		if key := r.jump.Get(); key != "" && key == r.sel.Get() {
			return slices.Index(keys.Get(), key)
		}
		return -1
	}, func(i, _ int) {
		if i >= 0 {
			list.ScrollTo(i, s.Center)
			r.jump.Set("")
		}
	})
}

func (a *app) reviewReader(c *ui.Context, l look.Look, wide bool) {
	r := &a.reviews
	w := l.ReviewWords()
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		if !wide {
			// The field to search in is with the list.
			ui.Shortcut(ui.Cmd, ui.KeyF, func() {
				r.seek = true
				r.reading.Set(false)
			})
			ui.Row().Style(s.Padding(14, 18, 0)).DragWindow().Children(func() {
				iconButton("review-back", w.Back, "‹ "+w.Back, func() { r.reading.Set(false) })
			})
		}
		ui.Dynamic(func() {
			on := r.doc.Get()
			switch {
			case on.key == "":
				ui.Text(w.PickOne).Style(muted, s.Padding(28, 18))
				return
			case on.loading:
				ui.Text(w.Reading).Style(muted, s.Padding(28, 18))
				return
			}
			day := on.doc.Day
			if on.err != nil {
				day = ""
				if i := slices.IndexFunc(r.list.Get(), func(m review.Meta) bool { return m.Key == on.key }); i >= 0 {
					day = r.list.Get()[i].Day
				}
			}
			ui.Column().Style(s.Padding(16, 22, 12), s.Gap(8), s.Shrink(0)).DragWindow().Children(func() {
				ui.Row().Style(across, s.Gap(8), s.Wrap(true)).Children(func() {
					name := day
					if name == "" {
						name = on.key
					}
					ui.Text(name).Style(digits, s.FontSize(15), s.FontWeight(s.Semibold))
					ui.Text(l.Weekday(day)).Style(muted)
				})
				ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
					key := on.key
					ui.Button(w.OpenEditor).Key("review-edit").OnClick(func() { a.openReview(key) }).Style(small)
					ui.Button(w.AddStocks).Key("review-addstocks").Disabled(on.err != nil).OnClick(func() { a.addStocks(key) }).Style(small)
					ui.Button(l.Reveal()).Key("review-show").OnClick(func() { a.revealReview(key) }).Style(small)
					ui.Button(w.Trash).Key("review-trash").OnClick(func() { a.askTrash(key) }).Style(small)
				})
				a.reviewChips(l, on.doc.Stocks)
			})
			divider()
			if on.err != nil {
				ui.Text(w.Unreadable+"："+l.ReviewError(on.err)).Style(muted, s.Padding(18, 22))
				return
			}
			// As it is in the file: nothing of it is rendered or followed.
			ui.ScrollView().Label(w.Title).Key("review-text-"+on.key).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Text(on.doc.Text).Style(s.Padding(18, 22, 28), s.LineHeight(1.75)).Selectable()
			})
		})
	})
}

// reviewChips is the instruments of a review.
func (a *app) reviewChips(l look.Look, stocks []review.Stock) {
	if len(stocks) == 0 {
		return
	}
	w := l.ReviewWords()
	ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
		ui.Dynamic(func() {
			data := a.saved.Get()
			codes := data.Codes()
			for _, st := range stocks {
				if slices.Contains(codes, st.Code) {
					ui.Button(st.Name).Key("chip-" + st.Code).OnClick(func() { a.reveal(st.Code) }).Style(small)
					continue
				}
				ui.Row().Style(across, s.Gap(6), s.Padding(2, 9), s.Radius(6), s.Background(colorSel)).Children(func() {
					ui.Text(st.Name).Style(s.FontSize(12))
					ui.Text(w.Gone).Style(muted)
					ui.Button(w.Restore).Key("back-" + st.Code).OnClick(func() { a.bringBack(st.Code) }).Style(small)
				})
			}
		})
	})
}

// reviewsOf is what the detail says of the reviews of code, under the holding.
func (a *app) reviewsOf(l look.Look, code string) {
	if l.Veiled || !a.layout.Get().Plain || !quote.Valid(code) {
		return
	}
	a.wantReviews()
	w := l.ReviewWords()
	divider()
	ui.Column().Style(s.Padding(10, 0), s.Gap(6), s.Shrink(0)).Children(func() {
		ui.Row().Style(across, s.Gap(8), s.Wrap(true)).Children(func() {
			// The count moves as they are read; the buttons stay.
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Justify(s.Center)).Children(func() {
				ui.Dynamic(func() {
					n := 0
					for _, m := range a.reviews.list.Get() {
						if mentions(m, code) {
							n++
						}
					}
					switch {
					case !a.reviews.loaded.Get():
						ui.Text(w.Reading).Style(muted)
					case n == 0:
						ui.Text(w.NoneYet).Style(muted)
					default:
						// In a row of its own, or it is as wide as the column.
						ui.Row().Children(func() {
							ui.Button(l.Mentions(n)).Key("mentions").OnClick(a.calm(func() { a.showReviewsOf(code) })).Style(small)
						})
					}
				})
			})
			ui.Button(w.Today).Key("review-today").OnClick(a.calm(func() { a.addToday(code) })).Style(small)
		})
	})
}
