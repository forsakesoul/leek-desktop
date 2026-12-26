// Package quote fetches and parses quotes, with no dependency on the UI.
package quote

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Windows has no zone database of its own.
)

type Source string

const (
	Sina    Source = "新浪"
	Tencent Source = "腾讯"
)

// Quote is one instrument as last heard of. A Price of 0 is no price.
type Quote struct {
	Code, Name       string
	Price, PrevClose float64
	Percent          float64 // of the session, against PrevClose
	DayClose         float64 // the close of the last trading day, for the day's gain
	Currency         string
	Open, High, Low  float64
	Volume, Amount   float64
	Decimals         int
	Nav, PrevNav     float64
	NavDate          string
	Time             time.Time
	DateOnly         bool // Time is a day, with no time of day
	Estimated        bool // a fund priced at today's estimate
	Bad              bool // the source refused the code
	Empty            bool // the source answered with nothing for it
	Source           Source
}

// Stamp is when the data is from, in China: "12-25 11:30".
func (q Quote) Stamp() string {
	switch {
	case q.Time.IsZero():
		return ""
	case q.DateOnly:
		return q.Time.Format("01-02")
	}
	return q.Time.In(shanghai).Format("01-02 15:04")
}

// at reads value as a time of day in loc, or else as a day in China.
func (q *Quote) at(layout, value string, loc *time.Location) {
	if t, err := time.ParseInLocation(layout, value, loc); err == nil {
		q.Time = t
	} else if t, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(value), shanghai); err == nil {
		q.Time, q.DateOnly = t, true
	}
}

func currency(code string) string {
	switch {
	case strings.HasPrefix(code, "usr_"), strings.HasPrefix(code, "hf_"), strings.HasPrefix(code, "sh900"), IsCoin(code):
		return "USD"
	case strings.HasPrefix(code, "sz200"), strings.HasPrefix(code, "hk"):
		return "HKD"
	}
	return "CNY"
}

var (
	shanghai = zone("Asia/Shanghai")
	newYork  = zone("America/New_York")
	hongkong = zone("Asia/Hong_Kong")

	sinaVar      = regexp.MustCompile(`var hq_str_([^=\s]+)="([^"]*)"`)
	tencentVar   = regexp.MustCompile(`v_([^=\s]+)="([^"]*)"`)
	indexFutures = regexp.MustCompile(`^nf_(IC|IF|IH|IM|TF|TS|TL|T\d)`)
)

func zone(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

func vars(re *regexp.Regexp, body string) map[string]string {
	out := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		out[m[1]] = m[2]
	}
	return out
}

func num(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

// decimals is how many places the prices of one quote carry, as the
// extension counts them: indexes come with 4 and are shown with 2.
func decimals(prices ...string) int {
	n := 0
	for _, p := range prices {
		p = strings.TrimRight(p, "0")
		if i := strings.IndexByte(p, '.'); i >= 0 {
			n = max(n, len(p)-i-1)
		}
	}
	if n > 3 {
		return 2
	}
	return n
}

func build(code, name, open, prev, price, high, low string) Quote {
	q := Quote{
		Code: code, Name: name, Decimals: decimals(open, prev, price, high, low),
		Open: num(open), PrevClose: num(prev), Price: num(price), High: num(high), Low: num(low),
	}
	// During the opening auction both are 0, which would read as -100%.
	if q.Price <= 0 && q.Open <= 0 {
		q.Price = q.PrevClose
	}
	if q.PrevClose > 0 && q.Price > 0 {
		q.Percent = (q.Price - q.PrevClose) / q.PrevClose * 100
	}
	q.DayClose, q.Currency = q.PrevClose, currency(code)
	return q
}

func isFund(code string) bool {
	return len(code) == 6 && strings.Trim(code, "0123456789") == ""
}

func isAShare(code string) bool {
	return strings.HasPrefix(code, "sh") || strings.HasPrefix(code, "sz") || strings.HasPrefix(code, "bj")
}

// parseSina reads the value of one hq_str_ variable of a stock or a
// future. now decides which fields a US stock's session reads.
func parseSina(code, value string, now time.Time) (Quote, bool) {
	f := strings.Split(value, ",")
	var q Quote
	switch {
	case isAShare(code):
		if len(f) < 32 || num(f[2]) == 0 && num(f[3]) == 0 && num(f[4]) == 0 && num(f[5]) == 0 {
			return q, false
		}
		price := f[3]
		if num(price) == 0 {
			price = f[6] // the best bid, during the auction
			if num(price) == 0 {
				price = f[2]
			}
		}
		q = build(code, f[0], f[1], f[2], price, f[4], f[5])
		q.Volume, q.Amount = num(f[8]), num(f[9])
		q.at(time.DateTime, f[30]+" "+f[31], shanghai)
	case strings.HasPrefix(code, "usr_"):
		// An index may stop short of the fields after the previous close.
		if len(f) < 27 {
			return q, false
		}
		price, prev := f[1], f[26]
		ny, day := now.In(newYork), f[26]
		switch m := ny.Hour()*60 + ny.Minute(); {
		case m >= 4*60 && m < 9*60+30: // before the open
			if num(f[21]) != 0 {
				price = f[21]
			}
			if len(f) > 35 && num(f[35]) != 0 {
				prev, day = f[35], f[35]
			}
		case m >= 16*60 && m < 20*60: // after the close
			// An index has no late price, and keeps the day's change.
			if num(f[21]) != 0 {
				price, prev = f[21], f[1]
			}
		}
		q = build(code, f[0], f[5], prev, price, f[6], f[7])
		q.Volume, q.DayClose = num(f[10]), num(day)
		q.at(time.DateTime, f[3], shanghai)
	case indexFutures.MatchString(code):
		if len(f) < 50 {
			return q, false
		}
		q = build(code, f[49], f[0], f[13], f[3], f[1], f[2])
		q.Volume = num(f[4])
		q.at(time.DateTime, f[36]+" "+f[37], shanghai)
	case strings.HasPrefix(code, "nf_"):
		if len(f) < 18 {
			return q, false
		}
		// Change is against yesterday's settlement: Sina gives no close.
		q = build(code, f[0], f[2], f[10], f[8], f[3], f[4])
		q.Volume = num(f[14])
		if len(f[1]) == 6 {
			q.at("2006-01-02 150405", f[17]+" "+f[1], shanghai)
		} else {
			q.at(time.DateTime, f[17], shanghai)
		}
	case strings.HasPrefix(code, "hf_"):
		if len(f) < 14 {
			return q, false
		}
		price := f[0]
		if bid, ask := num(f[2]), num(f[3]); bid > 0 && ask > 0 && (num(price) > ask || num(price) < bid) {
			price = f[2]
		}
		q = build(code, f[13], f[8], f[7], price, f[4], f[5])
		q.at(time.DateTime, f[12]+" "+f[6], shanghai)
		if len(f) > 14 {
			q.Volume = num(f[14])
		}
	default:
		return q, false
	}
	return q, true
}

// parseSinaFund reads the fu_ (today's estimate) and f_ (last net value)
// variables of a fund.
func parseSinaFund(code, estimate, nav string) (Quote, bool) {
	fu, f := strings.Split(estimate, ","), strings.Split(nav, ",")
	if len(f) < 5 {
		return Quote{}, false
	}
	q := Quote{Code: code, Name: f[0], Decimals: 4, Currency: "CNY", PrevNav: num(f[3]), NavDate: f[4]}
	q.at(time.DateTime, f[4], shanghai)
	q.DayClose = q.PrevNav
	// A money fund has no previous value, and f[1] is its yield.
	if f[3] != "" {
		q.Nav = num(f[1])
	}
	if len(fu) > 7 {
		q.Price, q.Percent = num(fu[2]), num(fu[6])
		q.Estimated, q.DateOnly = true, false
		q.at(time.DateTime, fu[7]+" "+fu[1], shanghai)
	} else if q.Nav > 0 {
		// Bond funds and others have no estimate: the net value is the price.
		q.Price = q.Nav
		if q.PrevNav > 0 {
			q.Percent = (q.Nav - q.PrevNav) / q.PrevNav * 100
		}
	}
	return q, true
}

// parseTencent reads the value of one v_ variable.
func parseTencent(code, value string) (Quote, bool) {
	if strings.HasPrefix(code, "hf_") {
		// Laid out as Sina's, but for a percentage where Sina has nothing.
		return parseSina(code, value, time.Time{})
	}
	f := strings.Split(value, "~")
	if isFund(code) {
		if len(f) < 9 {
			return Quote{}, false
		}
		// The net value only: there is no estimate of today's.
		q := Quote{Code: code, Name: f[1], Decimals: 4, Currency: "CNY", NavDate: f[8]}
		q.at(time.DateTime, f[8], shanghai)
		if nav := num(f[5]); nav > 0 {
			q.Nav, q.Price, q.Percent = nav, nav, num(f[7])
			q.PrevNav = math.Round(nav/(1+q.Percent/100)*1e4) / 1e4
			q.DayClose = q.PrevNav
		}
		return q, true
	}
	if len(f) < 38 {
		return Quote{}, false
	}
	var q Quote
	switch {
	case strings.HasPrefix(code, "usr_"):
		q = build(code, f[1], f[5], f[4], f[3], f[33], f[34])
		q.Volume = num(f[6])
		q.at(time.DateTime, f[30], newYork)
	case strings.HasPrefix(code, "hk"):
		price := f[3]
		if num(price) == 0 {
			price = f[4]
		}
		q = build(code, f[1], f[5], f[4], price, f[33], f[34])
		q.Volume, q.Amount = num(f[36]), num(f[37])
		q.at("2006/01/02 15:04:05", f[30], hongkong)
	case isAShare(code):
		if num(f[3]) == 0 && num(f[4]) == 0 && num(f[33]) == 0 {
			return q, false
		}
		price := f[3]
		if num(f[5]) <= 0 { // no open yet, or suspended
			price = f[9]
			if num(price) == 0 {
				price = f[4]
			}
		}
		q = build(code, f[1], f[5], f[4], price, f[33], f[34])
		q.Volume = num(f[6]) * lotOf(code)
		if deal := strings.Split(f[35], "/"); len(deal) == 3 {
			q.Amount = num(deal[2])
		}
		q.at("20060102150405", f[30], shanghai)
	default:
		return q, false
	}
	// Tencent names the currency, which tells the yuan and dollar counters
	// of Hong Kong apart.
	if strings.HasPrefix(code, "hk") && len(f) > 75 {
		switch v := f[75]; v {
		case "CNY", "HKD", "USD":
			q.Currency = v
		}
	}
	return q, true
}

// lotOf is what Tencent's volume of code counts in: lots, of 10 for bonds and
// repos, except on these.
func lotOf(code string) float64 {
	switch {
	case hasAnyPrefix(code, "sh000", "sh688", "sh689"):
		return 1
	case hasAnyPrefix(code, "sh1", "sh204", "sz12", "sz13"):
		return 10
	}
	return 100
}

// indexLot turns the volume of a quote into shares: of the Shanghai indices
// both sources give lots. Of a Hong Kong index what is given is money: none.
func indexLot(code string) float64 {
	switch {
	case strings.HasPrefix(code, "sh000"):
		return 100
	case strings.HasPrefix(code, "hk") && strings.Trim(code[2:], "0123456789") != "":
		return 0
	}
	return 1
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
