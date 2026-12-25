package quote

import (
	"errors"
	"regexp"
	"time"

	"golang.org/x/text/encoding"
)

const ratesURL = "https://www.boc.cn/sourcedb/whpj/index.html"

// Rates is what the Bank of China sells foreign cash-in-account at.
type Rates struct {
	Per100  map[string]float64 `json:"per100"`  // yuan for 100 of a currency
	At      string             `json:"at"`      // when the bank set them
	Fetched time.Time          `json:"fetched"` // when they were asked for
}

// Yuan is how many yuan one of currency is worth, 0 if not known.
func (r Rates) Yuan(currency string) float64 {
	if currency == "CNY" {
		return 1
	}
	return r.Per100[currency] / 100
}

// The third number of a row is the selling rate for money in an account.
var rateRow = regexp.MustCompile(`<td>(美元|港币)</td>\s*<td>[\d.]*</td>\s*<td>[\d.]*</td>\s*<td>([\d.]+)</td>\s*<td>[\d.]*</td>\s*<td>[\d.]*</td>\s*<td[^>]*>([^<]+)</td>`)

func parseRates(body string) (Rates, error) {
	r := Rates{Per100: map[string]float64{}}
	for _, m := range rateRow.FindAllStringSubmatch(body, -1) {
		if v := num(m[2]); v > 0 {
			r.Per100[map[string]string{"美元": "USD", "港币": "HKD"}[m[1]]] = v
			r.At = m[3]
		}
	}
	if len(r.Per100) < 2 {
		return Rates{}, errors.New("not a rate page")
	}
	return r, nil
}

// Rates fetches the rates of the two currencies there are quotes in.
func (s *Store) Rates() (Rates, error) {
	body, err := s.get(ratesURL, tencentTimeout, "", encoding.Nop)
	if err != nil {
		return Rates{}, err
	}
	r, err := parseRates(body)
	r.Fetched = s.now()
	return r, err
}
