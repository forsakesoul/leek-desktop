package main

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) panelView() {
	c := ui.Current()
	c.SetThemes(themes())
	c.Root().Style(s.Background(s.Transparent))
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		ui.Dynamic(func() {
			l, data := a.viewLook(c), a.saved.Get()
			w := l.Words()
			codes := data.Codes()
			ui.Row().Style(s.Padding(14, 16, 10), s.Justify(s.SpaceBetween), s.Align(s.End)).Children(func() {
				ui.Text(w.Categories).Style(s.FontSize(15), s.FontWeight(s.Semibold))
				ui.Text(l.Count(len(codes))).Style(muted)
			})
			a.hint(l)
			a.problemBanner(l)
			if len(data.Holdings) > 0 {
				ui.Dynamic(func() {
					today, _, notes := l.Totals(a.summary())
					ui.Row().Style(across, s.Gap(10), s.Padding(0, 16, 8)).Children(func() {
						ui.Text(today).Style(digits, s.FontWeight(s.Semibold))
						ui.Text(notes).Style(muted)
					})
				})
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
							spark(series[code], r.Line, 62)
							ui.Text(r.Price).Style(digits, s.Width(84), s.TextAlign(s.End), s.NoWrap(true))
							ui.Text(r.Change).Style(digits, s.Width(58), s.TextAlign(s.End), s.TextColor(toned(r.Tone)))
						})
					}
				})
			})
			divider()
			ui.Row().Style(across, s.Padding(10, 16)).Children(func() {
				a.status(l)
				ui.Spacer()
				ui.Button(w.Dashboard).Key("open").OnClick(a.open).Style(small)
				ui.Button(w.Quit).Key("quit").OnClick(mygo.App.Quit).Style(small)
			})
		})
	})
}
