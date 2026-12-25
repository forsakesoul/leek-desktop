// The holder's own lines on the charts of the detail: the cost and the
// nearest alerts.
package app

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

const (
	recentPart  = .18 // of a daily or weekly chart, from its end: where marks are drawn
	markRow     = 17
	markRowsTwo = 35
)

type mark struct {
	cost  bool // else an alert
	price float64
	text  string
}

// marks are the lines of code over period: the cost, and the alerts next
// above and next below the price. room is how many there could be, whatever
// the price is now. Veiled there is none.
func (a *app) marks(l look.Look, code string, q quote.Quote, period int) (out []mark, room int) {
	if l.Veiled {
		return nil, 0
	}
	data := a.layout.Get()
	if h, held := data.Holdings[code]; held && quote.Holdable(code) {
		out = append(out, mark{true, h.Cost, l.CostMark(h.Cost)})
		room++
	}
	if data.Alerts.Off {
		return out, room
	}
	below, above := mark{price: math.Inf(-1)}, mark{price: math.Inf(1)}
	for _, r := range data.Alerts.Rules[code] {
		price := r.Target
		if r.Change {
			// The base of a percentage is each day's own.
			if period != live {
				continue
			}
			price = q.PrevClose * (1 + r.Target/100)
		}
		room++
		if price <= 0 || q.Price <= 0 || r.Change && q.PrevClose <= 0 {
			continue
		}
		m := mark{false, price, l.AlertMark(r.Target, r.Change)}
		switch {
		case price >= q.Price && price < above.price:
			above = m
		case price < q.Price && price > below.price:
			below = m
		}
	}
	for _, m := range []mark{below, above} {
		if !math.IsInf(m.price, 0) {
			out = append(out, m)
		}
	}
	return out, room
}

// markLine draws the line of m from x0 to x1: solid for the cost, dotted for
// an alert.
func markLine(p *ui.Painter, m mark, x0, x1, y float32) {
	color := p.Theme().Text
	if m.cost {
		p.Line(x0, y, x1, y, 1.2, color)
		return
	}
	for x := x0; x < x1; x += 4.5 {
		p.Line(x, y, min(x+1.5, x1), y, 1.2, color)
	}
}

// markNotes names the lines under the chart, and says which are beyond it,
// between lo and hi. Its height does not move with the price, which would
// move the buttons below.
func markNotes(l look.Look, marks []mark, room, period int, lo, hi float64, width float32) {
	if len(marks) == 0 {
		return
	}
	height := float32(markRow)
	if width <= detailWidth && marks[0].cost && room > 2 {
		height = markRowsTwo
	}
	ui.Row().Style(s.Gap(12), s.Wrap(true), s.Height(height), s.Shrink(0), s.Margin(1, 0, 0), s.FontSize(11)).Children(func() {
		if period != live {
			ui.Text(l.AgainstNow()).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(11))
		}
		for _, m := range marks {
			text, spoken := m.text, m.text
			off := m.price < lo || m.price > hi
			if off {
				text, spoken = l.OffChart(m.text, m.price > hi)
			}
			ui.Row().Style(across, s.Gap(4)).Label(spoken).Children(func() {
				if !off {
					ui.Box().Style(s.Width(16), s.Height(3), s.Shrink(0)).Draw(func(p *ui.Painter, r ui.Rect) {
						markLine(p, m, r.X, r.X+r.W, r.Y+r.H/2)
					})
				}
				ui.Text(text).Style(digits, s.FontSize(11), s.NoWrap(true))
			})
		}
	})
}
