package quote

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/encoding"
)

// Its answers carry the pinyin abbreviation of each name.
const searchURL = "https://smartbox.gtimg.cn/s3/?t=all&q="

var (
	codeForm    = regexp.MustCompile(`^((sh|sz|bj)\d{6}|hk(\d{5}|[A-Za-z]+)|usr_[a-z0-9.]+|nf_[A-Z]+\d*|hf_[A-Za-z0-9]+|\d{6})$`)
	bareFutures = regexp.MustCompile(`^[A-Za-z]{1,2}\d{1,4}$`)
	hint        = regexp.MustCompile(`v_hint="([^"]*)"`)

	ErrFundCode = errors.New("基金代码是 6 位数字")
	ErrNoName   = errors.New("取不到名称：代码不存在，或数据源暂时不可用")
)

// Valid reports whether code may be put in a request.
func Valid(code string) bool { return codeForm.MatchString(code) || IsCoin(code) }

// Futures is the code meant by input typed as a future, "" if it is not one.
func Futures(input string) string {
	v := strings.TrimSpace(input)
	if bareFutures.MatchString(v) {
		v = "nf_" + v
	}
	prefix, rest, _ := strings.Cut(v, "_")
	switch p := strings.ToLower(prefix); p {
	case "nf", "cnf", "hf":
		code := strings.TrimPrefix(p, "c") + "_" + strings.ToUpper(rest)
		if Valid(code) {
			return code
		}
	}
	return ""
}

// Match is one stock or fund a search found. Abbr may be empty.
type Match struct {
	Code, Name, Abbr string
	Fund             bool // an ETF or LOF on an exchange, or a fund off it
}

// OTC reports whether m is a fund bought off the exchange, which goes into a
// group of funds; anything else is listed among the stocks.
func (m Match) OTC() bool { return m.Fund && isFund(m.Code) }

// found is how many of each Find returns at most, so that neither the stocks
// nor the funds crowd the other out.
const found = 6

// Search asks Tencent for stocks of the markets there are quotes for. It
// leaves out funds off the exchange: what it returns can be added as a stock.
func (s *Store) Search(query string) ([]Match, error) {
	all, _, err := s.search(query)
	return slices.DeleteFunc(all, Match.OTC), err
}

// Find is Search with the coins, and the funds off the exchange: those
// matching by name, the other side of each LOF, and the one with the six
// digits typed. The coins come first, then the listed stocks, then the funds.
func (s *Store) Find(query string) ([]Match, error) {
	// The search does not know every fund by its code.
	var looked Match
	var wg sync.WaitGroup
	if isFund(query) {
		wg.Go(func() {
			if name, err := s.LookupFund(query); err == nil {
				looked = Match{Code: query, Name: name, Fund: true}
			}
		})
	}
	all, lofs, err := s.search(query)
	wg.Wait()
	// A LOF is sold both ways, and the search knows the listed one only.
	var matches []Match
	for _, m := range all {
		matches = append(matches, m)
		if lofs[m.Code] {
			m.Code = m.Code[2:]
			matches = append(matches, m)
		}
	}
	if looked.Code != "" {
		err = nil
		if !slices.ContainsFunc(matches, func(m Match) bool { return m.Code == looked.Code }) {
			matches = append([]Match{looked}, matches...)
		}
	}
	var stocks, funds []Match
	seen := map[string]bool{}
	for _, m := range matches {
		into := &stocks
		if m.Fund {
			into = &funds
		}
		if !seen[m.Code] && len(*into) < found {
			seen[m.Code] = true
			*into = append(*into, m)
		}
	}
	coins := FindCoins(query)
	if len(coins) > 0 {
		err = nil // found, whatever the network says
	}
	// A coin goes ahead of the stocks only when it is what was typed.
	named, near := []Match{}, []Match{}
	for _, m := range coins {
		if coinNamed(m.Code, query) {
			named = append(named, m)
		} else {
			near = append(near, m)
		}
	}
	return slices.Concat(named, stocks, near, funds), err
}

func (s *Store) search(query string) (out []Match, lofs map[string]bool, err error) {
	body, err := s.get(searchURL+url.QueryEscape(query), sinaTimeout, "", encoding.Nop)
	if err != nil {
		return nil, nil, err
	}
	m := hint.FindStringSubmatch(body)
	if m == nil {
		return nil, nil, errors.New("not a search response")
	}
	// The names come as \u escapes.
	list, err := strconv.Unquote(`"` + m[1] + `"`)
	if err != nil {
		return nil, nil, err
	}
	lofs = map[string]bool{}
	for _, row := range strings.Split(list, "^") {
		f := strings.Split(row, "~")
		if len(f) < 4 {
			continue
		}
		market, code := f[0], f[1]
		switch market {
		case "sh", "sz", "bj", "hk":
			code = market + code
		case "jj": // a fund, by its six digits
		case "us":
			// "brk.b.n": the last part names the exchange.
			if i := strings.LastIndexByte(code, '.'); i > 0 {
				code = code[:i]
			}
			code = "usr_" + strings.ToLower(code)
		default:
			continue
		}
		if Valid(code) {
			kind := ""
			if len(f) > 4 {
				kind = f[4]
			}
			fund := market == "jj" || strings.Contains(kind, "ETF") || strings.Contains(kind, "LOF")
			out = append(out, Match{code, f[2], strings.ToLower(f[3]), fund})
			if (market == "sh" || market == "sz") && strings.Contains(kind, "LOF") {
				lofs[code] = true
			}
		}
	}
	return out, lofs, nil
}

// Abbr is the pinyin abbreviation of a mainland or Hong Kong stock, "" if
// the search does not know it.
func (s *Store) Abbr(code string) (string, error) {
	if !Valid(code) || !isAShare(code) && !strings.HasPrefix(code, "hk") {
		return "", nil
	}
	matches, err := s.Search(code[2:])
	if err != nil {
		return "", err
	}
	for _, m := range matches {
		if m.Code == code {
			return m.Abbr, nil
		}
	}
	return "", nil
}

// LookupFund is the name of the fund with code, to be confirmed before it
// is added.
func (s *Store) LookupFund(code string) (string, error) {
	if !isFund(code) {
		return "", ErrFundCode
	}
	if q, ok := s.fetch(funds, []string{code})[code]; ok && q.Name != "" {
		return q.Name, nil
	}
	return "", ErrNoName
}
