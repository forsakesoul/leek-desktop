package quote

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/encoding"
)

// Notice is one announcement of a listed company.
type Notice struct {
	Title, URL string
	At         time.Time
}

const (
	noticeAge   = 30 * 24 * time.Hour // older ones are not news of the company
	noticeRunes = 100
)

var artCode = regexp.MustCompile(`^AN\d{18}$`)

// HasNotices reports whether code is an A share, the one kind with a source
// of announcements worth reading.
func HasNotices(code string) bool {
	if len(code) != 8 {
		return false
	}
	for _, p := range []string{"sh6", "sz00", "sz30", "bj"} {
		if strings.HasPrefix(code, p) {
			return !strings.HasPrefix(code, "bj899") // an index
		}
	}
	return false
}

// Notices asks Eastmoney for the latest announcements of an A share. Its
// errors name neither the share nor the address, which has the code in it.
func (s *Store) Notices(code string) ([]Notice, error) {
	if !HasNotices(code) {
		return nil, nil
	}
	body, err := s.get("https://np-anotice-stock.eastmoney.com/api/security/ann?sr=-1&page_size=3&page_index=1&client_source=web&f_node=0&s_node=0&ann_type=A&stock_list="+code[2:], 5*time.Second, "", encoding.Nop)
	if e, ok := errors.AsType[*url.Error](err); ok {
		return nil, e.Err
	}
	if err != nil {
		return nil, err
	}
	return parseNotices(body, code, s.now())
}

// parseNotices reads the answer for code. None of its links is used: an
// address is made of the article code alone.
func parseNotices(body, code string, now time.Time) ([]Notice, error) {
	var answer struct {
		Data struct {
			List []struct {
				Art   string `json:"art_code"`
				Title string `json:"title_ch"`
				Time  string `json:"display_time"` // Beijing; notice_date may be a day on
				Codes []struct {
					Stock string `json:"stock_code"`
					Name  string `json:"short_name"`
				} `json:"codes"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		return nil, err
	}
	if answer.Data.List == nil {
		return nil, errors.New("no list in the answer")
	}
	out := []Notice{}
	for _, n := range answer.Data.List {
		if !artCode.MatchString(n.Art) || len(n.Time) < 19 {
			continue
		}
		at, err := time.ParseInLocation(time.DateTime, n.Time[:19], shanghai)
		if err != nil || now.Sub(at) > noticeAge {
			continue
		}
		for _, c := range n.Codes {
			if c.Stock != code[2:] {
				continue
			}
			if title := noticeTitle(n.Title, c.Name); title != "" {
				out = append(out, Notice{Title: title, URL: "https://pdf.dfcfw.com/pdf/H2_" + n.Art + "_1.pdf", At: at})
			}
			break
		}
	}
	return out, nil
}

// noticeTitle is raw as plain text, without the name of the company at its
// head: the detail says whose it is.
func noticeTitle(raw, name string) string {
	clean := func(s string) string {
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			switch {
			case unicode.IsSpace(r):
				return ' '
			// Cf has the marks that turn the direction of a line.
			case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
				return -1
			}
			return r
		}, s))
	}
	title, name := clean(raw), clean(name)
	if name != "" {
		for _, colon := range []string{":", "："} {
			if rest, ok := strings.CutPrefix(title, name+colon); ok {
				title = strings.TrimSpace(rest)
				// Said twice as a rule; but not out of the middle of the full name.
				if again, ok := strings.CutPrefix(title, name); ok && !strings.HasPrefix(again, "股份") && !strings.HasPrefix(again, "集团") && !strings.Contains(again, "有限公司") {
					title = strings.TrimLeft(again, ":： ")
				}
				break
			}
		}
	}
	if r := []rune(title); len(r) > noticeRunes {
		title = string(r[:noticeRunes])
	}
	return title
}
