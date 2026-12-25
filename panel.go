package main

import (
	"strconv"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) panelView() {
	c := ui.Current()
	a.useTheme(c)
	c.Root().Style(s.Background(s.Transparent))
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		ui.Dynamic(func() {
			l, data := a.viewLook(c), a.saved.Get()
			w := l.Words()
			codes := data.Codes()
			// Veiled the head is a count of services, and there are no sums.
			title, count := w.Categories, l.Count(len(codes))
			if l.Veiled {
				title, count = w.All, strconv.Itoa(len(codes))
			}
			ui.Row().Style(across, s.Gap(8), s.Padding(14, 16, 10)).Children(func() {
				ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				ui.Text(count).Style(muted, digits)
				ui.Spacer()
				pinButton("pin-panel", w.KeepOnTop, false, func() { a.setPinned(true, false) })
			})
			a.hint(l)
			a.problemBanner(l)
			if !l.Veiled && len(data.Holdings) > 0 {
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
				ui.Dynamic(func() {
					prices, series := a.prices.Get(), a.series.Get()
					for _, code := range codes {
						r := l.Row(quoteOf(prices, code), data.Aliases[code])
						divider()
						ui.Row().Style(across, s.Gap(8), s.Padding(8, 16), s.Shrink(0)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Text(r.Name).Style(oneRow, s.FontWeight(s.Medium))
								ui.Text(r.Sub).Style(oneRow, muted)
							})
							spark(series[code], r.Line, trend)
							ui.Text(r.Price).Style(digits, s.Width(84), s.TextAlign(s.End), s.NoWrap(true))
							ui.Text(r.Change).Style(digits, s.Width(58), s.TextAlign(s.End), s.TextColor(toned(r.Tone)))
						})
					}
				})
			})
			divider()
			ui.Row().Style(across, s.Padding(10, 16)).Children(func() {
				a.status(l, false)
				ui.Spacer()
				ui.Button(w.Dashboard).Key("open").OnClick(a.open).Style(small)
				ui.Button(w.Quit).Key("quit").OnClick(mygo.App.Quit).Style(small)
			})
		})
	})
}
