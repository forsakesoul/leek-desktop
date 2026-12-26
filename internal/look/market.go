package look

import "leek-desktop/internal/quote"

// The indexes show only in the plain look, so there are no veiled words.

// Index is one index as the line above the list writes it.
type Index struct {
	Name, Full, Points, Change string // Points is "" before the first answer
	Tone                       Tone
}

var indexNames = map[string][2]string{
	"sh000001": {"上证", "上证指数"},
	"sz399001": {"深证", "深证成指"},
	"sz399006": {"创业板", "创业板指"},
	"hkHSI":    {"恒生", "恒生指数"},
	"hkHSTECH": {"恒生科技", "恒生科技指数"},
	"usr_inx":  {"标普", "标普 500 指数"},
	"usr_ixic": {"纳指", "纳斯达克综合指数"},
}

// Index writes q, nothing while veiled.
func (l Look) Index(q quote.Quote) Index {
	if l.Veiled {
		return Index{}
	}
	names := indexNames[q.Code]
	it := Index{Name: names[0], Full: names[1], Change: "--"}
	if q.Price > 0 {
		it.Points, it.Change, it.Tone = number(q.Price, 2), signed(q.Percent, 2)+"%", l.tone(q.Percent)
	}
	return it
}

// Spoken is what a screen reader says of it.
func (i Index) Spoken() string {
	if i.Points == "" {
		return i.Full + " 暂无"
	}
	return i.Full + " " + i.Points + " " + i.Change
}

// MarketHead names the line, and the setting that shows it.
func (l Look) MarketHead() string { return l.pick("大盘指数", "") }
