package look

import "leek-desktop/internal/quote"

// Words of the facts of a detail and of buying more. Veiled neither is shown:
// the facts are empty, and the words are there for the dialog should it ask.

// Figured is one label and its value.
type Figured struct{ Name, Value string }

// Facts are the facts of f's kind in the order shown. One there is none of
// yet keeps its place.
func (l Look) Facts(f quote.Facts) []Figured {
	if l.Veiled || f.Kind == quote.NoFacts {
		return nil
	}
	const none = "--"
	amount := func(v float64) string {
		if v <= 0 {
			return none
		}
		return l.Big(v)
	}
	turnover, pe := none, none
	if f.Turnover > 0 {
		turnover = number(f.Turnover, 2) + "%"
	}
	switch {
	case f.PE > 0:
		pe = number(f.PE, 2)
	case f.PE < 0:
		pe = "亏损"
	}
	out := []Figured{{"成交额", amount(f.Amount)}}
	if f.Kind == quote.AmountOnly {
		return out
	}
	out = append(out, Figured{"换手率", turnover})
	if f.Kind == quote.StockFacts {
		out = append(out, Figured{"市盈率", pe})
	}
	return append(out, Figured{"总市值", amount(f.Cap)})
}

// HoldingWays are the two things the dialog of a holding does.
func (l Look) HoldingWays() []string {
	if l.Veiled {
		return []string{"Edit", "Add"}
	}
	return []string{"修改", "加仓"}
}

func (l Look) HoldingWay() string  { return l.pick("修改或加仓", "Edit or add") }
func (l Look) AddQuantity() string { return l.pick("加仓数量", "Add units") }
func (l Look) AddPrice() string    { return l.pick("买入价", "Unit base") }
func (l Look) AddHint() string {
	return l.pick("填完这里显示新的数量和成本价", "")
}
func (l Look) FeeHint() string { return l.pick("想算手续费，就摊进买入价", "") }

// Became writes a quantity or a cost before and after.
func (l Look) Became(was, is float64) string {
	if l.Veiled {
		return hidden
	}
	return l.Own(was) + " → " + l.Own(is)
}
