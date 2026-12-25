package quote

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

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
func Valid(code string) bool { return codeForm.MatchString(code) }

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

// Match is one stock a search found. Abbr may be empty.
type Match struct{ Code, Name, Abbr string }

// Search asks Tencent for stocks of the markets there are quotes for.
func (s *Store) Search(query string) ([]Match, error) {
	body, err := s.get(searchURL+url.QueryEscape(query), sinaTimeout, "", encoding.Nop)
	if err != nil {
		return nil, err
	}
	m := hint.FindStringSubmatch(body)
	if m == nil {
		return nil, errors.New("not a search response")
	}
	// The names come as \u escapes.
	list, err := strconv.Unquote(`"` + m[1] + `"`)
	if err != nil {
		return nil, err
	}
	var out []Match
	for _, row := range strings.Split(list, "^") {
		f := strings.Split(row, "~")
		if len(f) < 4 {
			continue
		}
		market, code := f[0], f[1]
		switch market {
		case "sh", "sz", "bj", "hk":
			code = market + code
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
			out = append(out, Match{code, f[2], strings.ToLower(f[3])})
		}
	}
	return out, nil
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
