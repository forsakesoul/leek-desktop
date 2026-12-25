package quote

import (
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// FactsKind is which of the facts an instrument has.
type FactsKind int

const (
	NoFacts    FactsKind = iota
	AmountOnly           // an index, a bond, a US fund
	FundFacts            // the amount, turnover and size
	StockFacts           // and the ratio of price to earnings
)

// Facts are what the detail shows beyond a quote. They are asked of Tencent
// alone, so that they read the same whichever source the quote is from. A
// value there is none of is 0.
type Facts struct {
	Kind         FactsKind
	Amount, Cap  float64 // traded today and of the whole, in its currency
	Turnover, PE float64 // Turnover in percent; PE below 0 is a loss
}

// FactsKindOf is what code tells of its facts before any are had. An answer
// may tell better.
func FactsKindOf(code string) FactsKind {
	switch {
	case !Valid(code) || IsCoin(code) || isFund(code) || hasAnyPrefix(code, "nf_", "hf_"):
		return NoFacts
	case code == "usr_ixic" || code == "usr_dji" || code == "usr_inx":
		return NoFacts
	case strings.HasPrefix(code, "usr_"):
		return StockFacts
	case strings.HasPrefix(code, "hk"):
		if strings.Trim(code[2:], "0123456789") != "" {
			return AmountOnly
		}
		return StockFacts
	case hasAnyPrefix(code, "sh5", "sz15", "sz16", "sz18"):
		return FundFacts
	case hasAnyPrefix(code, "sh000", "sz399", "bj899"):
		return AmountOnly
	case hasAnyPrefix(code, "sh6", "sh900", "sz00", "sz20", "sz30", "bj"):
		return StockFacts
	}
	return AmountOnly
}

// Facts asks for the facts of code.
func (s *Store) Facts(code string) (Facts, error) {
	if FactsKindOf(code) == NoFacts {
		return Facts{}, ErrNoSeries
	}
	name := tencentCode(code)
	body, err := s.get(tencentURL+name, tencentTimeout, "", simplifiedchinese.GBK)
	if err != nil {
		return Facts{}, err
	}
	f, ok := parseFacts(code, vars(tencentVar, body)[name])
	if !ok {
		return Facts{}, ErrNoSeries
	}
	return f, nil
}

// parseFacts reads the fields of Tencent's answer, which differ by market.
func parseFacts(code, value string) (Facts, bool) {
	v := strings.Split(value, "~")
	f := Facts{Kind: FactsKindOf(code)}
	if f.Kind == NoFacts || len(v) < 65 {
		return Facts{}, false
	}
	const hundredMillion = 1e8
	switch {
	case strings.HasPrefix(code, "usr_"):
		f.Amount, f.Turnover, f.PE, f.Cap = num(v[37]), num(v[38]), num(v[39]), num(v[45])*hundredMillion
		if v[38] == "" && v[45] == "" { // a fund: there is no mark of it
			f.Kind = AmountOnly
		}
	case strings.HasPrefix(code, "hk"):
		f.Amount, f.Turnover, f.PE, f.Cap = num(v[37]), num(v[59]), num(v[39]), num(v[45])*hundredMillion
		switch v[63] {
		case "GP-FUND":
			f.Kind = FundFacts
		case "ZS":
			f.Kind = AmountOnly
			f.Amount *= 1e4 // an index gives its amount in ten thousands
		}
	default:
		if deal := strings.Split(v[35], "/"); len(deal) == 3 {
			f.Amount = num(deal[2])
		}
		f.Turnover, f.PE, f.Cap = num(v[38]), num(v[39]), num(v[45])*hundredMillion
		switch {
		case v[61] == "ZS":
			f.Kind = AmountOnly
		case v[61] == "ETF" || v[61] == "LOF":
			f.Kind = FundFacts
		case strings.HasPrefix(v[61], "GP"):
			f.Kind = StockFacts
		}
	}
	// What a kind has not is not kept, whatever the field holds.
	if f.Kind == AmountOnly {
		f.Turnover, f.Cap = 0, 0
	}
	if f.Kind != StockFacts {
		f.PE = 0
	}
	return f, true
}
