package look

import "time"

// Words of the daily and weekly charts. Veiled, they are those of a monitor's
// history: no open, high, low or close, and no averages.

// Periods are the choices of the detail, the live one first.
func (l Look) Periods() []string {
	if l.Veiled {
		return []string{"Live", "Daily", "Weekly"}
	}
	return []string{"分时", "日线", "周线"}
}

func (l Look) Period() string { return l.pick("周期", "Range") }

// HistoryWait says why there is no chart yet. until is when the source may be
// asked again, zero if it is not being left alone; failed and none are of the
// last request.
func (l Look) HistoryWait(weekly bool, until time.Time, failed, none bool) string {
	what := "日线"
	if weekly {
		what = "周线"
	}
	switch {
	case !until.IsZero():
		at := until.Format("15:04")
		return l.pick("行情源暂停，约 "+at+" 后再试", "History paused, retry about "+at)
	case failed:
		return l.pick("暂时取不到"+what, "No history yet")
	case none:
		return l.pick("暂无"+what, "No history yet")
	}
	return l.pick("正在读取…", "Loading…")
}

// UpTo marks a chart that stops short of the latest quote.
func (l Look) UpTo(day time.Time) string {
	return l.pick("数据到 "+day.Format("01-02"), "Up to "+day.Format("Jan 2"))
}

func (l Look) TooFew() string { return l.pick("数据不足", "Not enough data") }

// CandleDay dates a reading. brief leaves out the year.
func (l Look) CandleDay(day time.Time, weekly, brief bool) string {
	if l.Veiled {
		return day.Format("Jan 2")
	}
	layout := "06-01-02"
	if brief {
		layout = "01-02"
	}
	if weekly {
		return day.Format(layout) + " 周"
	}
	return day.Format(layout)
}

// Month marks the time axis; year says to tell which year begins.
func (l Look) Month(day time.Time, year bool) string {
	if l.Veiled {
		return day.Format("Jan")
	}
	if year {
		return day.Format("2006-01")
	}
	return day.Format("1") + "月"
}

// Figure writes a price, on a chart or off it, with decimals places. Veiled
// it is a latency, in seconds from ten thousand on: no latency reads so long
// in milliseconds, and some prices do.
func (l Look) Figure(v float64, decimals int) string {
	if !l.Veiled {
		return number(v, decimals)
	}
	if v >= 10000 {
		return number(v/1000, 2) + " s"
	}
	return number(v, decimals) + " ms"
}

// Move is the change from the close before.
func (l Look) Move(close, before float64) (string, Tone) {
	if before <= 0 {
		return "--", Plain
	}
	v := (close/before - 1) * 100
	return signed(v, 2) + "%", l.tone(v)
}

// OHLC names the four prices of a candle, for the plain look alone.
var OHLC = [4]string{"开", "高", "低", "收"}
