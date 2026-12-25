package look

import (
	"strconv"

	"leek-desktop/internal/pnl"
)

// Nothing of what is owned is shown while veiled, not even that it is there:
// the views leave it out, and these are empty should one ask.
const hidden = ""

// Amount is a quantity, a cost or a value: decimals places at most 4.
func (l Look) Amount(v float64, decimals int) string {
	if l.Veiled {
		return hidden
	}
	return number(v, decimals)
}

// Own writes a quantity or a cost as it was typed, up to 4 places.
func (l Look) Own(v float64) string {
	if l.Veiled {
		return hidden
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	decimals := 0
	for i := range s {
		if s[i] == '.' {
			decimals = min(len(s)-i-1, 4)
		}
	}
	return number(v, decimals)
}

// In marks an amount that is not in yuan with its currency, never veiled.
func (l Look) In(amount, currency string) string {
	if l.Veiled || currency == "" || currency == "CNY" {
		return amount
	}
	return amount + " " + currency
}

// Gain is an amount won or lost, with its tone.
func (l Look) Gain(v float64) (string, Tone) {
	if l.Veiled {
		return hidden, Plain
	}
	return signed(v, 2), l.tone(v)
}

// Today is what an item gained today, or why that is not known.
func (l Look) Today(it pnl.Item) (string, Tone) {
	switch {
	case it.Missing == pnl.NoPrice:
		return l.pick("无价", "no sample"), Plain
	case it.Missing == pnl.NoRate:
		return l.pick("缺汇率", "no rate"), Plain
	case it.Stale:
		return it.Date, Plain
	case !it.HasToday:
		return "--", Plain
	}
	v, tone := l.Gain(it.Today)
	return l.In(v, it.Currency), tone
}

// Basis says what an item's figure for today rests on.
func (l Look) Basis(it pnl.Item) string {
	switch {
	case it.Missing != pnl.Nothing:
		return l.pick("不计入合计", "not counted")
	case it.Stale:
		return l.pick(it.Date+" 的数据，不计入今日", "as of "+it.Date+", not counted today")
	case it.Estimated:
		return l.pick("按今日估值", "estimated")
	case it.Date != "":
		return l.pick("按 "+it.Date+" 净值", "committed "+it.Date)
	}
	return ""
}

// Totals is the two sums in one line, "" without holdings.
func (l Look) Totals(sum pnl.Summary) (today, total, notes string) {
	t, _ := l.Gain(sum.Today)
	a, _ := l.Gain(sum.Total)
	today = l.Words().Today + " " + t
	total = l.Words().TotalGain + " " + a
	if sum.LeftOut > 0 {
		notes = strconv.Itoa(sum.LeftOut) + l.pick(" 项未计入", " skipped")
	}
	if sum.Stale > 0 {
		if notes != "" {
			notes += " · "
		}
		notes += strconv.Itoa(sum.Stale) + l.pick(" 项不计入今日", " skipped today")
	}
	return today, total, notes
}

// RateAt says when the rates used were set.
func (l Look) RateAt(at string) string { return l.pick("汇率 ", "ref ") + at }

// AlsoHeld is added to the question of a removal that drops a holding.
func (l Look) AlsoHeld() string {
	return l.pick("持仓也会一起删除。", " Its capacity settings go too.")
}
