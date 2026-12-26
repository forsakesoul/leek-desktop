package app

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

var (
	aIndexes     = []string{"sh000001", "sz399001", "sz399006"}
	hkIndexes    = []string{"hkHSI", "hkHSTECH"}
	usIndexes    = []string{"usr_inx", "usr_ixic"}
	worldIndexes = []string{"sh000001", "hkHSI", "usr_ixic"}
	allIndexes   = slices.Concat(aIndexes, hkIndexes, usIndexes)
)

// indexes is what the line above the list shows under filter, nil for no line.
func indexes(data store.Data, filter string) []string {
	// By the look chosen: holding Option over the veiled one asks for nothing.
	if !data.Plain || data.NoMarket || len(data.Codes()) == 0 {
		return nil
	}
	filter = filterOf(data, filter)
	if _, ok := group(filter, data); ok {
		return aIndexes
	}
	switch filter {
	case "a":
		return aIndexes
	case "hk":
		return hkIndexes
	case "us":
		return usIndexes
	}
	return worldIndexes
}

// marketCodes is the indexes in sight, and so to be asked for.
func (a *app) marketCodes() []string {
	if !a.listOn || !a.onScreen() {
		return nil
	}
	return indexes(a.data.Data, a.edit.filter.Peek())
}

// wantMarket asks at once for what has come into sight and was not asked for
// lately: out of sight an index stands still. It is called as the sight
// changes, never by an answer: a failure is not asked again.
func (a *app) wantMarket() {
	now := a.now()
	for _, code := range a.marketCodes() {
		if now.Sub(a.indexAsked[code]) >= quote.Interval([]string{code}, now) {
			a.tick()
			return
		}
	}
}

// indexQuotes is what is known of every index.
func (a *app) indexQuotes() map[string]quote.Quote {
	out := map[string]quote.Quote{}
	for _, q := range a.quotes.Snapshot(allIndexes) {
		out[q.Code] = q
	}
	return out
}

// marketRow is the line as drawn.
type marketRow struct {
	items [3]look.Index
	n     int
	bare  bool // without the points
}

// marketLine is a few indexes between the sums and the list.
func (a *app) marketLine(l look.Look, filter string, shape func() listShape) {
	ui.Dynamic(func() {
		codes := indexes(a.layout.Get(), filter)
		if codes == nil {
			return
		}
		// Apart from the list, which a new number must not remake.
		made := ui.NewMemo(func() marketRow {
			quotes := a.market.Get()
			row := marketRow{n: len(codes), bare: shape().bare}
			for i, code := range codes {
				row.items[i] = l.Index(quoteOf(quotes, code))
			}
			return row
		})
		ui.DynamicOn(made.Get, func(row marketRow) {
			gap, label := float32(18), l.MarketHead()
			if row.bare {
				gap = 10
			}
			for _, it := range row.items[:row.n] {
				label += "，" + it.Spoken()
			}
			ui.Row().Role(ui.RoleGroup).Label(label).Style(s.Shrink(0), s.Height(26), s.Margin(0, 18, 4), s.Overflow(s.Clip)).Children(func() {
				ui.Row().AccessHidden(true).Style(s.Align(s.Center), s.Gap(gap)).Children(func() {
					for _, it := range row.items[:row.n] {
						ui.Row().Style(s.Gap(5), s.Shrink(0)).Children(func() {
							size := s.Of(digits, s.FontSize(12), s.SingleLine(true))
							ui.Text(it.Name).Style(size, s.TextColor(s.Palette.TextMuted))
							if !row.bare && it.Points != "" {
								ui.Text(it.Points).Style(size)
							}
							ui.Text(it.Change).Style(size, s.TextColor(toned(it.Tone)))
						})
					}
				})
			})
		})
	})
}
