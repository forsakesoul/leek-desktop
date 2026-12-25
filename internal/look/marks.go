package look

import "strconv"

// Words of the volume and of the holder's own lines on a chart. Veiled there
// are none of these, and they are empty should a view ask.

// Big writes a large amount in three figures or so: 312万, 48.2亿, 1.92万亿.
func (l Look) Big(v float64) string {
	if l.Veiled {
		return hidden
	}
	for _, u := range []struct {
		size float64
		name string
	}{{1e12, "万亿"}, {1e8, "亿"}, {1e4, "万"}} {
		// What would round up to 10000 of the unit below is one of this.
		if x := v / u.size; x >= .99995 {
			decimals := 0
			switch {
			case x < 9.995:
				decimals = 2
			case x < 99.95:
				decimals = 1
			}
			// No separators: there is room for five characters.
			return strconv.FormatFloat(x, 'f', decimals, 64) + u.name
		}
	}
	return number(v, 0)
}

func (l Look) VolumeName() string { return l.pick("成交量", "Volume") }

// CostMark and AlertMark label a line: the cost, a price alerted at, and,
// for a percentage, the change itself.
func (l Look) CostMark(cost float64) string {
	if l.Veiled {
		return hidden
	}
	return "成本 " + l.Own(cost)
}

func (l Look) AlertMark(target float64, change bool) string {
	switch {
	case l.Veiled:
		return hidden
	case !change:
		return "提醒 " + l.Own(target)
	case target > 0:
		return "提醒 +" + l.Own(target) + "%"
	}
	return "提醒 " + l.Own(target) + "%"
}

// OffChart is added to the label of a line beyond the chart, and said of it
// to a screen reader.
func (l Look) OffChart(mark string, above bool) (shown, spoken string) {
	if l.Veiled {
		return hidden, hidden
	}
	if above {
		return mark + " 图外 ↑", mark + "，高于图中范围"
	}
	return mark + " 图外 ↓", mark + "，低于图中范围"
}

// AgainstNow heads the marks of a daily or weekly chart: they tell where the
// price stands now, not where it stood then.
func (l Look) AgainstNow() string { return l.pick("对比现价：", "") }
