// The daily and weekly charts of the detail.
package app

import (
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/review"
)

const (
	candlesShown = 90
	listRoom     = 300 // left to the list beside a chart
	chartMax     = 520 // of the detail
	axisRoom     = 44  // of the values beside the plot
	chartHeight  = 240
	datesHeight  = 18 // of chartHeight, below the plot
	volumeHeight = 34 // of the plot, at its foot
	volumeGap    = 8  // between the volume and the candles
	dotRoom      = 10 // under the volume, for the days with a review
	labelApart   = 38 // between two months on the axis
)

var averages = [5]int{10, 20, 30, 60, 120}

// The averages' colors, light and dark: apart from each other and from the
// rise and fall of every theme.
var averageColors = [2][5]s.Color{
	{s.Hex("#652800"), s.Hex("#4779ea"), s.Hex("#d6559f"), s.Hex("#8c2c95"), s.Hex("#3c326e")},
	{s.Hex("#906f23"), s.Hex("#8ec2fd"), s.Hex("#a55093"), s.Hex("#ab79f5"), s.Hex("#2a76c3")},
}

func averageColor(t *ui.Theme, i int) s.Color {
	bg := t.Background
	if int(bg.R)+int(bg.G)+int(bg.B) < 3*128 {
		return averageColors[1][i]
	}
	return averageColors[0][i]
}

// chartWidth is the detail's while it shows a daily or weekly chart.
func chartWidth(window float32) float32 {
	return max(detailWidth, min(chartMax, window-sideWidth-listRoom))
}

func dayOf(c quote.Candle) time.Time {
	t, _ := time.Parse("20060102", c.Day)
	return t
}

// steps are round values within lo and hi, five at most, and the step.
func steps(lo, hi float64) (out []float64, step float64) {
	step = math.Pow(10, math.Floor(math.Log10((hi-lo)/5)))
	for _, m := range []float64{1, 2, 5, 10} {
		if (hi-lo)/(step*m) <= 5 {
			step *= m
			break
		}
	}
	for v := math.Ceil(lo/step) * step; v <= hi && len(out) < 5; v += step {
		out = append(out, v)
	}
	return out, step
}

// places is how many decimals tell steps of step apart.
func places(step float64) int {
	n := 0
	for ; n < 4 && math.Abs(step*math.Pow10(n)-math.Round(step*math.Pow10(n))) > 1e-6; n++ {
	}
	return n
}

// candleChart draws what is had of code over period, in a detail width wide.
func (a *app) candleChart(l look.Look, code string, q quote.Quote, period int, width float32) {
	now := time.Now()
	all := a.candlesOf(code, period, q, now)
	set := (*a.kline.sets)[code]
	f := set.Day
	if period == weekly && len(set.Days) > 0 {
		f = set.Week
	}
	var until time.Time
	if now.Before(a.minutes.Until) {
		until = a.minutes.Until.Local()
	}
	if len(all) < 2 {
		text := l.HistoryWait(period == weekly, until, f.At.After(f.OK), !f.OK.IsZero())
		if len(all) == 1 {
			text = l.TooFew()
		}
		ui.Text(text).Style(muted)
		return
	}
	// The averages are of everything, and the chart of the end of it.
	from := max(0, len(all)-candlesShown)
	shown := all[from:]
	var means [5][]float64
	lo, hi := math.Inf(1), math.Inf(-1)
	see := func(v float64) {
		if !math.IsNaN(v) {
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	for _, c := range shown {
		if l.Veiled {
			see(c.Close)
		} else {
			see(c.High)
			see(c.Low)
		}
	}
	if !l.Veiled {
		for i, n := range averages {
			means[i] = quote.Average(all, n)[from:]
			for _, v := range means[i] {
				see(v)
			}
		}
	}
	pad := (hi - lo) * .03
	if pad == 0 {
		pad = 1
	}
	y := chart.NewLinear(lo-pad, hi+pad)
	// A candle keeps its width however few there are.
	xs := make([]float32, len(shown))
	for i := range xs {
		xs[i] = (float32(candlesShown-len(shown)+i) + .5) / candlesShown
	}

	var most float64
	if !l.Veiled {
		for _, c := range shown {
			most = max(most, c.Volume)
		}
	}
	// The days a review mentions code have a dot under them. Its room is held
	// whether or not there is one, so that nothing moves as they are read.
	dotted := period == daily && !l.Veiled && a.layout.Get().Plain
	var dots map[int]review.Meta
	if dotted {
		a.wantReviews()
		dots = reviewDots(a.reviews.list.Get(), code, shown)
		// The day last pointed at keeps its line as the pointer leaves for it.
		ui.Watch(a.edit.hover.Get, func(i, _ int) {
			if i >= 0 {
				a.reviews.day.Set(i)
			}
		})
	}
	// The volume takes the foot of the plot, and the prices what is above.
	const tall = chartHeight - datesHeight
	var foot, floor, volumeTop float32
	if dotted {
		foot = dotRoom / float32(tall)
		floor = foot
	}
	if most > 0 {
		volumeTop, floor = foot+volumeHeight/float32(tall), foot+(volumeHeight+volumeGap)/float32(tall)
	}
	at := func(v float64) float32 { return floor + (1-floor)*y.At(v) }
	marks, room := a.marks(l, code, q, period)

	before := func(i int) float64 {
		if from+i == 0 {
			return 0
		}
		return all[from+i-1].Close
	}
	describe := func(i int) string {
		if i < 0 || i >= len(shown) {
			return ""
		}
		c := shown[i]
		move, _ := l.Move(c.Close, before(i))
		text := l.CandleDay(dayOf(c), period == weekly, false) + "  " + l.Figure(c.Close, q.Decimals) + "  " + move
		if _, reviewed := dots[i]; reviewed {
			text += l.Reviewed()
		}
		return text
	}
	// The reading is that under the pointer, or else of the latest.
	ui.Dynamic(func() {
		i := a.edit.hover.Get()
		if i < 0 || i >= len(shown) {
			i = len(shown) - 1
		}
		c := shown[i]
		move, tone := l.Move(c.Close, before(i))
		ui.Row().Style(s.Gap(8), s.Wrap(true), s.FontSize(11.5)).Children(func() {
			ui.Text(l.CandleDay(dayOf(c), period == weekly, width < 480)).Style(muted, digits)
			value := func(label string, v float64) {
				ui.Row().Style(s.Gap(2)).Children(func() {
					if label != "" {
						ui.Text(label).Style(muted)
					}
					ui.Text(l.Figure(v, q.Decimals)).Style(digits, s.FontSize(11.5))
				})
			}
			if l.Veiled {
				value("", c.Close)
			} else {
				for n, v := range [4]float64{c.Open, c.High, c.Low, c.Close} {
					value(look.OHLC[n], v)
				}
			}
			ui.Text(move).Style(digits, s.FontSize(11.5), s.TextColor(toned(tone)))
		})
		if l.Veiled {
			return
		}
		ui.Row().Style(s.Margin(4, 0, 0)).Children(func() {
			for n := range averages {
				value := "–"
				if v := means[n][i]; !math.IsNaN(v) {
					places := q.Decimals
					if v >= 1000 {
						places = 0
					}
					value = l.Figure(v, places)
				}
				ui.Row().Style(across, s.Gap(4), s.Grow(1), s.Width(0)).Children(func() {
					ui.Box().Style(s.Width(8), s.Height(3), s.Shrink(0)).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Fill(r, averageColor(p.Theme(), n), 1.5)
					})
					ui.Text(strconv.Itoa(averages[n])+" "+value).Style(digits, s.FontSize(11), s.NoWrap(true))
				})
			}
		})
	})

	if dotted {
		ui.Row().Style(across, s.Height(24), s.Shrink(0), s.MinWidth(0)).Children(func() {
			ui.Dynamic(func() {
				i := a.reviews.day.Get()
				if at := a.edit.hover.Get(); at >= 0 {
					i = at
				}
				m, reviewed := dots[i]
				if !reviewed {
					return
				}
				text := l.DayReview(reviewGist(l, m, code))
				ui.ButtonBase().Key("day-review").Label(text).OnClick(func() { a.showReview(m.Key) }).
					Style(s.MinWidth(0), s.Padding(2, 6), s.Margin(0, -6), s.Radius(5), s.Cursor(s.CursorPointer), s.Hover(s.Background(colorSel))).
					Children(func() { ui.Text(text).Style(oneRow, s.FontSize(11.5), s.TextColor(colorAccent)) })
			})
		})
	}

	values, step := steps(y.Lo, y.Hi)
	var axes chart.Axes
	axes.Gap = 6
	for _, v := range values {
		decimals := places(step)
		if l.Veiled && v >= 1000 {
			decimals = max(1, places(step/1000))
		}
		axes.Right = append(axes.Right, chart.Tick{At: at(v), Value: v, Label: l.Figure(v, decimals)})
	}
	prices := len(axes.Right)
	if most > 0 {
		axes.Right = append(axes.Right, chart.Tick{At: (foot + volumeTop) / 2}) // the volume's number: no label of its own
	}
	// A month, or a quarter of weeks, each where it begins.
	group := func(t time.Time) int {
		if period == weekly {
			return t.Year()*4 + int(t.Month()-1)/3
		}
		return t.Year()*12 + int(t.Month())
	}
	plot, last := width-36-axisRoom, float32(-labelApart)
	for i := 1; i < len(shown); i++ {
		t := dayOf(shown[i])
		at := xs[i] * plot
		if group(t) == group(dayOf(shown[i-1])) || at-last < labelApart || at < 16 || at > plot-14 {
			continue
		}
		first := len(axes.Bottom) == 0 || t.Month() == time.January
		axes.Bottom = append(axes.Bottom, chart.Tick{At: xs[i], Label: l.Month(t, first)})
		last = at
	}
	axes.Label = func(_ chart.Side, t chart.Tick) {
		if t.Label != "" {
			ui.Text(t.Label).Style(muted, digits, s.FontSize(10.5), s.NoWrap(true))
			return
		}
		// That of the day pointed at, or else of the latest.
		ui.Dynamic(func() {
			i := a.edit.hover.Get()
			if i < 0 || i >= len(shown) {
				i = len(shown) - 1
			}
			text := l.Big(shown[i].Volume)
			ui.Text(text).Style(muted, digits, s.FontSize(10.5), s.NoWrap(true)).Label(l.VolumeName() + " " + text)
		})
	}

	chart.Plot(axes, func(area ui.Element) {
		area.Draw(func(p *ui.Painter, r ui.Rect) {
			t := p.Theme()
			for _, tick := range axes.Right[:prices] {
				p.Line(r.X, chart.Y(r, tick.At), r.X+r.W, chart.Y(r, tick.At), 1, t.Border)
			}
			fractions := func(v []float64) []float32 {
				out := make([]float32, len(v))
				for i := range v {
					if out[i] = float32(math.NaN()); !math.IsNaN(v[i]) {
						out[i] = at(v[i])
					}
				}
				return out
			}
			if l.Veiled {
				// One line, as of anything measured over time.
				closes := make([]float64, len(shown))
				for i, c := range shown {
					closes[i] = c.Close
				}
				ys := fractions(closes)
				p.FillPath(chart.Area(r, xs, nil, ys, chart.CurveLinear), t.Accent.Alpha(.1))
				p.StrokePath(chart.Line(r, xs, ys, chart.CurveLinear), 2, t.Accent)
				return
			}
			body := max(1, r.W/candlesShown*.68)
			for i, c := range shown {
				x := chart.X(r, xs[i])
				top, bottom := chart.Y(r, at(max(c.Open, c.Close))), chart.Y(r, at(min(c.Open, c.Close)))
				high, low := chart.Y(r, at(c.High)), chart.Y(r, at(c.Low))
				color := t.Danger
				if c.Close < c.Open {
					color = t.Success
				}
				p.Line(x, high, x, top, 1, color)
				p.Line(x, bottom, x, low, 1, color)
				box := ui.Rect{X: x - body/2, Y: top, W: body, H: max(1, bottom-top)}
				// A rise is hollow, a fall filled: told apart without color.
				if c.Close >= c.Open && box.H > 2 {
					p.Border(box, color, 1, 0)
				} else {
					p.Fill(box, color, 0)
				}
				if c.Volume > 0 {
					from := chart.Y(r, foot+(volumeTop-foot)*float32(c.Volume/most))
					p.Fill(ui.Rect{X: x - body/2, Y: from, W: body, H: max(1, chart.Y(r, foot)-from)}, color.Alpha(.7), 0)
				}
			}
			for n := range averages {
				p.StrokePath(chart.Line(r, xs, fractions(means[n]), chart.CurveLinear), 1.3, averageColor(t, n))
			}
			// Over the candles, and at their end alone: the past is at
			// adjusted prices, which a cost is not.
			for _, m := range marks {
				if m.price >= y.Lo && m.price <= y.Hi {
					markLine(p, m, r.X+r.W*(1-recentPart), r.X+r.W, chart.Y(r, at(m.price)))
				}
			}
			for i := range dots {
				size := float32(6)
				if i == a.edit.hover.Peek() {
					size = 8
				}
				p.Fill(ui.Rect{X: chart.X(r, xs[i]) - size/2, Y: r.Y + r.H - dotRoom/2 - size/2, W: size, H: size}, t.Accent, size/2)
			}
		})
		if dotted {
			// A click on a dot itself opens its day.
			area.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind != ui.PointerRelease || ev.Button != 0 || ev.Y < area.Bounds().H-dotRoom {
					return
				}
				if m, reviewed := dots[a.edit.hover.Peek()]; reviewed {
					a.showReview(m.Key)
				}
			})
		}
		chart.Select(area, chart.Selection{Index: a.edit.hover, Xs: func() []float32 { return xs }, Label: l.Words().Chart, Describe: describe})
		ui.Dynamic(func() {
			if i := a.edit.hover.Get(); i >= 0 && i < len(shown) {
				chart.RuleX(xs[i], 1).Style(s.Background(s.Palette.TextMuted))
			}
		})
	}).Label(l.Words().Chart).Style(s.Height(chartHeight), s.Shrink(0))
	// Where the chart stops short of the quote, say so.
	if last := all[len(all)-1]; !q.Time.IsZero() && last.Day < tradingDay(code, q.Time) {
		ui.Text(l.UpTo(dayOf(last))).Style(muted)
	}
	markNotes(l, marks, room, period, y.Lo, y.Hi, width)
}

// reviewDots is the reviews that mention code, by the candle of shown each
// falls on: a day without one goes on the candle before, and one before the
// first is not drawn. The latest of a candle stands for it.
func reviewDots(list []review.Meta, code string, shown []quote.Candle) map[int]review.Meta {
	out := map[int]review.Meta{}
	// The list has the latest day first, and of a day the standard name.
	for _, m := range list {
		day := strings.ReplaceAll(m.Day, "-", "")
		if day == "" || !mentions(m, code) || day < shown[0].Day {
			continue
		}
		i := len(shown) - 1
		for shown[i].Day > day {
			i--
		}
		if _, had := out[i]; !had {
			out[i] = m
		}
	}
	return out
}

// reviewGist is what m says of code, or else of the day.
func reviewGist(l look.Look, m review.Meta, code string) string {
	for _, st := range m.Stocks {
		if st.Code == code && st.Gist != "" {
			return st.Gist
		}
	}
	if m.Gist != "" {
		return m.Gist
	}
	return l.ReviewWords().NoBlank
}
