package review

import (
	"strings"
	"unicode"
)

const gistRunes = 40

type parsed struct {
	gist   string
	stocks []Stock
	open   bool // a code fence is not closed
}

func (l *Library) meta(key string, b []byte) Meta {
	p := l.parse(b)
	return Meta{Key: key, Day: dayOf(key), Gist: p.gist, Stocks: p.stocks, Version: versionOf(b)}
}

// lines are those of b without their ends and without a leading BOM.
func lines(b []byte) []string {
	out := strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n")
	for i := range out {
		out[i] = strings.TrimSuffix(out[i], "\r")
	}
	return out
}

// parse is the one reading of a review, for the list and for what Append may
// add: the two must agree on which instruments are there.
func (l *Library) parse(b []byte) parsed {
	var p parsed
	var fence byte
	var fenceLen int
	at := -1 // the section the line is in, -1 for the day as a whole
	seen := map[string]int{}
	for _, line := range lines(b) {
		body := strings.TrimLeft(line, " ")
		indented := len(line)-len(body) > 3
		mark, n := fenceMark(body)
		if fence != 0 {
			if !indented && mark == fence && n >= fenceLen && strings.TrimSpace(body[n:]) == "" {
				fence = 0
			}
			continue
		}
		// Backticks after backticks are code within a line, not a fence.
		if !indented && n >= 3 && (mark == '~' || !strings.Contains(body[n:], "`")) {
			fence, fenceLen = mark, n
			continue
		}
		if level := headingLevel(body); !indented && level > 0 {
			if level > 2 {
				continue
			}
			at = -1
			if name, code, ok := l.stockHeading(body); ok {
				i, have := seen[code]
				if !have {
					i = len(p.stocks)
					seen[code] = i
					p.stocks = append(p.stocks, Stock{Name: name, Code: code})
				}
				at = i
			}
			continue
		}
		into := &p.gist
		if at >= 0 {
			into = &p.stocks[at].Gist
		}
		if *into == "" {
			*into = gistOf(line)
		}
	}
	p.open = fence != 0
	// A part of the text would hold all of it in memory, for as long as a list
	// is kept.
	p.gist = strings.Clone(p.gist)
	for i, s := range p.stocks {
		p.stocks[i] = Stock{strings.Clone(s.Name), strings.Clone(s.Code), strings.Clone(s.Gist)}
	}
	return p
}

// fenceMark is the run of backticks or tildes s starts with.
func fenceMark(s string) (mark byte, n int) {
	if s == "" || s[0] != '`' && s[0] != '~' {
		return 0, 0
	}
	for n < len(s) && s[n] == s[0] {
		n++
	}
	return s[0], n
}

func headingLevel(s string) int {
	rest := strings.TrimLeft(s, "#")
	n := len(s) - len(rest)
	if n > 6 || rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return 0
	}
	return n
}

// stockHeading reads "## name code".
func (l *Library) stockHeading(s string) (name, code string, ok bool) {
	rest, found := strings.CutPrefix(s, "##")
	if !found || headingLevel(s) != 2 {
		return "", "", false
	}
	rest = strings.TrimSpace(rest)
	i := strings.LastIndexFunc(rest, unicode.IsSpace)
	if i < 0 {
		return "", "", false
	}
	code = strings.TrimLeftFunc(rest[i:], unicode.IsSpace)
	name = strings.TrimSpace(rest[:i])
	if name == "" || !l.valid(code) {
		return "", "", false
	}
	return name, code, true
}

// gistOf is what line says, "" for one the app wrote or that only leads on.
func gistOf(line string) string {
	s := strings.TrimSpace(line)
	for _, p := range []string{"大盘：", "记录时：", "补写于"} {
		if strings.HasPrefix(s, p) {
			return ""
		}
	}
	if strings.HasSuffix(s, "：") {
		return ""
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "想法："))
	if r := []rune(s); len(r) > gistRunes {
		s = string(r[:gistRunes]) + "…"
	}
	return s
}
