package app

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/store"
)

func (a *app) panelView() {
	c := ui.Current()
	a.useTheme(c)
	c.Root().Style(s.Background(s.Transparent))
	a.side.lists++
	ui.OnCleanup(func() { a.side.lists-- })
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background))
	root.OnHover(func(in bool) {
		a.side.inside = in
		if !in {
			a.retry(&a.side)
		}
	})
	ui.Watch(a.edit.choosing.Get, func(choosing, _ bool) {
		if !choosing {
			a.retry(&a.side)
		}
	})
	root.Children(func() {
		ui.Dynamic(func() {
			l, data := a.viewLook(c), a.layout.Get()
			a.swapped.Get() // the rows are of these lists
			w := l.Words()
			choosing := a.edit.choosing.Get()
			all, picked := data.Codes(), data.PanelCodes()
			// Choosing, every code is listed to be ticked or not.
			codes := picked
			if choosing {
				codes = all
			}
			// Veiled the head is a count of services, and there are no sums.
			title, count := w.Categories, l.Count(len(all))
			if l.Veiled {
				title, count = w.All, strconv.Itoa(len(all))
			}
			switch {
			case choosing:
				count = l.Picked(len(picked), len(all))
			case len(picked) < len(all):
				count = strconv.Itoa(len(picked)) + " / " + strconv.Itoa(len(all))
			}
			ui.Row().Style(across, s.Gap(8), s.Padding(14, 16, 10)).Children(func() {
				ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				ui.Text(count).Style(muted, digits)
				ui.Spacer()
				if choosing {
					ui.Button(w.ShowAll).Key("show-all").OnClick(func() {
						a.save(func(d *store.Data) error { d.Panel = nil; return nil })
					}).Style(small)
					return
				}
				choose := ui.ButtonBase().Key("choose").Style(s.Padding(2, 6), s.Radius(5), s.Hover(s.Background(colorSel)))
				choose.Children(func() { ui.Text(w.Choose).Style(muted) })
				choose.OnClick(func() { a.edit.choosing.Set(true) })
				pinButton("pin-panel", w.KeepOnTop, false, func() { a.setPinned(true, false) })
			})
			a.hint(l)
			a.problemBanner(l)
			if !choosing && !l.Veiled && len(data.Holdings) > 0 {
				ui.Dynamic(func() {
					today, _, notes := l.Totals(a.summary())
					ui.Row().Style(across, s.Gap(10), s.Padding(0, 16, 8)).Children(func() {
						ui.Text(today).Style(digits, s.FontWeight(s.Semibold))
						ui.Text(notes).Style(muted)
					})
				})
			}
			// Veiled the trend gives the name room for the longest word.
			trend := float32(62)
			if l.Veiled {
				trend = 46
			}
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				order := func() []string { return a.beside(codes, data.Top, a.by.Get()) }
				ui.For(order, func(code string) string { return code }, func(code string) {
					divider()
					// The row is apart from what moves with the quotes: a click on
					// a row made anew between press and release is lost.
					row := ui.ButtonBase().Key("row-"+code).Style(across, s.Gap(8), s.Width(s.Fill), s.Padding(8, 16), s.Shrink(0), s.Hover(s.Background(colorSel)))
					in := slices.Contains(picked, code)
					if choosing {
						row.Role(ui.RoleCheckBox).Checked(in).OnClick(a.current(func() { a.pick(code) }))
					} else {
						row.OnClick(func() { a.reveal(code) })
					}
					press := a.rowHold(&a.side.pressed, &a.side.presser)
					row.OnPress(func(down bool) {
						a.side.touched = a.now()
						press(down)
					})
					row.Children(func() {
						if choosing {
							tick(in)
						}
						ui.Dynamic(func() {
							r := l.Row(quoteOf(a.prices.Get(), code), a.saved.Get().Aliases[code])
							ui.Row().Style(across, s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
									name := ui.Text(r.Name).Style(oneRow, s.FontWeight(s.Medium))
									if choosing && !in {
										name.Style(s.TextColor(s.Palette.TextMuted))
									}
									ui.Text(r.Sub).Style(oneRow, muted)
								})
								if !choosing {
									spark(a.series.Get()[code], r.Line, trend)
								}
								ui.Text(r.Price).Style(digits, s.Width(84), s.TextAlign(s.End), s.NoWrap(true))
								if !choosing {
									ui.Text(r.Change).Style(digits, s.Width(58), s.TextAlign(s.End), s.TextColor(toned(r.Tone)))
								}
							})
						})
					})
				})
			})
			divider()
			ui.Row().Style(across, s.Padding(10, 16)).Children(func() {
				if choosing {
					ui.Text(w.PanelNote).Style(muted)
					ui.Spacer()
					ui.Button(w.Done).Key("chosen").OnClick(func() { a.edit.choosing.Set(false) }).Style(small)
					return
				}
				a.status(l, false)
				ui.Spacer()
				ui.Button(w.Dashboard).Key("open").OnClick(a.open).Style(small)
				ui.Button(w.Quit).Key("quit").OnClick(mygo.App.Quit).Style(small)
			})
		})
	})
}

// tick is the box of a row being chosen.
func tick(on bool) {
	box := ui.Box().Style(s.Width(14), s.Height(14), s.Radius(3), s.Shrink(0), s.BorderWidth(1.5), s.BorderColor(s.Palette.TextMuted))
	if on {
		box.Style(s.Background(colorAccent), s.BorderColor(colorAccent))
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if on {
			c := p.Theme().AccentText
			// A path: Painter.Line draws only level and upright ones.
			mark := new(ui.Path).MoveTo(r.X+3, r.Y+7).LineTo(r.X+6, r.Y+10).LineTo(r.X+11, r.Y+4)
			p.StrokePath(mark, 1.8, c)
		}
	})
}

// pick puts code in the panels or takes it out. The last one stays, and all of
// them picked is none: what is added later then shows too.
func (a *app) pick(code string) {
	a.save(func(d *store.Data) error {
		picked := d.PanelCodes()
		switch i := slices.Index(picked, code); {
		case i < 0:
			picked = append(picked, code)
		case len(picked) == 1:
			return nil
		default:
			picked = slices.Delete(picked, i, i+1)
		}
		if len(picked) == len(d.Codes()) {
			picked = nil
		}
		d.Panel = picked
		return nil
	})
}
