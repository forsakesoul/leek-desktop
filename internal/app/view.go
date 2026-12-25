// Parts the window and the panel share: colors, sparklines and the chart.
package app

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

var (
	colorUp     = s.Palette.Danger
	colorDown   = s.Palette.Success
	colorAccent = s.Palette.Accent
	colorSide   = s.Palette.Surface
	colorSel    = s.Palette.SurfaceHover
	colorLine   = s.Palette.Border

	digits = s.FontFeatures("tnum")
	muted  = s.Of(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
	small  = s.Of(s.FontSize(12), s.Padding(4, 9))
	oneRow = s.Of(s.SingleLine(true), s.MinWidth(0))
	across = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10))
)

// toned is the color of a role.
func toned(t look.Tone) s.Color {
	switch t {
	case look.Up:
		return colorUp
	case look.Down:
		return colorDown
	case look.Accent:
		return colorAccent
	}
	return s.Palette.Text
}

func divider() { ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(colorLine), s.Shrink(0)) }

// scale puts a series and its baseline into a plot, as fractions.
func scale(series quote.Series) (xs, ys []float32, prev float32, y chart.Linear) {
	lo, hi := min(slices.Min(series.Prices), series.Prev), max(slices.Max(series.Prices), series.Prev)
	pad := (hi - lo) * .08
	if pad == 0 {
		pad = 1
	}
	y = chart.NewLinear(lo-pad, hi+pad)
	for i, v := range series.Prices {
		xs = append(xs, float32(i)/float32(len(series.Prices)-1))
		ys = append(ys, float32(y.At(v)))
	}
	return xs, ys, float32(y.At(series.Prev)), y
}

// spark is the little line in a list, or its empty place.
func spark(series quote.Series, tone look.Tone, width float32) {
	box := ui.Box().Style(s.Width(width), s.Height(22), s.Shrink(0))
	if len(series.Prices) < 2 {
		return
	}
	xs, ys, _, _ := scale(series)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		p.StrokePath(chart.Line(r, xs, ys, chart.CurveLinear), 1.5, p.Theme().Resolve(toned(tone)))
	})
}

// bigChart is the chart of the detail, with a reading under the pointer.
func bigChart(l look.Look, series quote.Series, decimals int, tone look.Tone, at *ui.Signal[int], baseline string, marks []mark) (lo, hi float64) {
	xs, ys, prev, y := scale(series)
	n := len(series.Prices)
	describe := func(i int) string {
		if i < 0 || i >= n {
			return ""
		}
		return look.Clock(series.Times[i]) + "  " + l.Value(series.Prices[i], decimals)
	}
	ui.Dynamic(func() {
		text := describe(at.Get())
		if text == "" {
			text = " "
		}
		ui.Text(text).Style(muted, digits)
	})
	chart.Plot(chart.Axes{}, func(area ui.Element) {
		area.Draw(func(p *ui.Painter, r ui.Rect) {
			t := p.Theme()
			color := t.Resolve(toned(tone))
			base := chart.Y(r, prev)
			for x := r.X; x < r.X+r.W; x += 10 {
				p.Line(x, base, min(x+6, r.X+r.W), base, 1.5, t.TextMuted.Alpha(.6))
			}
			// Under the day's line.
			for _, m := range marks {
				if m.price >= y.Lo && m.price <= y.Hi {
					markLine(p, m, r.X, r.X+r.W, chart.Y(r, y.At(m.price)))
				}
			}
			p.FillPath(chart.Area(r, xs, nil, ys, chart.CurveLinear), color.Alpha(.1))
			p.StrokePath(chart.Line(r, xs, ys, chart.CurveLinear), 2, color)
			end := ui.Rect{X: chart.X(r, 1) - 4, Y: chart.Y(r, ys[n-1]) - 4, W: 8, H: 8}
			p.Fill(end, color, 4)
			p.Border(end, t.Background, 2, 4)
		})
		chart.Select(area, chart.Selection{Index: at, Xs: func() []float32 { return xs }, Label: l.Words().Chart, Describe: describe})
		ui.Dynamic(func() {
			if i := at.Get(); i >= 0 && i < n {
				chart.RuleX(xs[i], 1).Style(s.Background(s.Palette.TextMuted))
			}
		})
	}).Label(l.Words().Chart).Style(s.Height(120), s.Shrink(0))
	ui.Row().Style(s.Justify(s.SpaceBetween)).Children(func() {
		ui.Text(look.Clock(series.Times[0])).Style(muted, digits)
		ui.Text(baseline).Style(muted, digits)
	})
	return y.Lo, y.Hi
}
