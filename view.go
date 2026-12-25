// Parts the window and the panel share: colors, sparklines and the chart.
package main

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
)

var (
	colorUp     = s.LightDark(s.Hex("#d03b2f"), s.Hex("#f0655a"))
	colorDown   = s.LightDark(s.Hex("#0a8f6a"), s.Hex("#2db592"))
	colorAccent = s.LightDark(s.Hex("#3d6fb6"), s.Hex("#7da7e0"))
	colorSide   = s.LightDark(s.Hex("#f5f6f7"), s.Hex("#191a1d"))
	colorSel    = s.LightDark(s.Hex("#eceff3"), s.Hex("#2a2d32"))
	colorLine   = s.LightDark(s.Hex("#e6e8eb"), s.Hex("#2d2f34"))

	digits = s.FontFeatures("tnum")
	muted  = s.Of(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
	small  = s.Of(s.FontSize(12), s.Padding(4, 9))
	oneRow = s.Of(s.NoWrap(true), s.Ellipsis("…"), s.MinWidth(0))
	across = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10))
)

// The smoke build swaps themes to picture either whatever the system has.
var themes = func() (light, dark *ui.Theme) {
	l, d := *ui.LightTheme(), *ui.DarkTheme()
	l.Background, l.Text, l.TextMuted, l.Border, l.Accent = s.Hex("#ffffff"), s.Hex("#1c1e21"), s.Hex("#6a7078"), s.Hex("#e6e8eb"), s.Hex("#3d6fb6")
	d.Background, d.Text, d.TextMuted, d.Border, d.Accent = s.Hex("#1e1f22"), s.Hex("#e9eaec"), s.Hex("#969ca5"), s.Hex("#2d2f34"), s.Hex("#7da7e0")
	return &l, &d
}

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
func scale(series quote.Series) (xs, ys []float32, prev float32) {
	lo, hi := min(slices.Min(series.Prices), series.Prev), max(slices.Max(series.Prices), series.Prev)
	pad := (hi - lo) * .08
	if pad == 0 {
		pad = 1
	}
	y := chart.NewLinear(lo-pad, hi+pad)
	for i, v := range series.Prices {
		xs = append(xs, float32(i)/float32(len(series.Prices)-1))
		ys = append(ys, float32(y.At(v)))
	}
	return xs, ys, float32(y.At(series.Prev))
}

// spark is the little line in a list, or its empty place.
func spark(series quote.Series, tone look.Tone, width float32) {
	box := ui.Box().Style(s.Width(width), s.Height(22), s.Shrink(0))
	if len(series.Prices) < 2 {
		return
	}
	xs, ys, _ := scale(series)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		p.StrokePath(chart.Line(r, xs, ys, chart.CurveLinear), 1.5, p.Theme().Resolve(toned(tone)))
	})
}

// bigChart is the chart of the detail, with a reading under the pointer.
func bigChart(l look.Look, series quote.Series, decimals int, tone look.Tone, at *ui.Signal[int]) {
	xs, ys, prev := scale(series)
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
		ui.Text(l.Baseline(series.Prev, decimals)).Style(muted, digits)
	})
}
