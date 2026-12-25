package quote

import (
	"strings"
	"time"
)

// How long to wait between fetches.
const (
	Busy = 5 * time.Second
	Idle = 5 * time.Minute // never stops: net values come out in the evening
	// Round is for coins, which never close, while every market is.
	Round = 30 * time.Second
)

// Closed reports whether the market of code is not trading at now; last is
// when its latest quote is from, zero if there is none. Holidays are not
// known, so a listed stock of the mainland, Hong Kong or the US with nothing
// dated today ten minutes after the open counts as closed. Funds do not:
// some are only ever dated the day before.
func Closed(code string, now, last time.Time) bool {
	if IsCoin(code) {
		return false
	}
	if Interval([]string{code}, now) != Busy {
		return true
	}
	if last.IsZero() || !isAShare(code) && !strings.HasPrefix(code, "hk") && !strings.HasPrefix(code, "usr_") {
		return false
	}
	zone := markets[marketOf(code)].zone
	t := now.In(zone)
	// All three open at half past nine.
	return t.Hour()*60+t.Minute() >= 9*60+40 && last.In(zone).Format(time.DateOnly) != t.Format(time.DateOnly)
}

type market struct {
	zone       *time.Location
	open, shut int // hours; open > shut spans midnight
}

// Holidays are not known: polling through one only fetches unchanged quotes.
var markets = map[string]market{
	"a":  {shanghai, 9, 15},
	"nf": {shanghai, 21, 15},
	"hf": {shanghai, 9, 7},
	"hk": {hongkong, 9, 16},
	"us": {newYork, 4, 20},
	"cc": {time.UTC, 0, 24}, // its day alone counts: it never closes
}

func marketOf(code string) string {
	switch {
	case isFund(code), isAShare(code):
		return "a"
	case strings.HasPrefix(code, "usr_"):
		return "us"
	}
	return code[:min(2, len(code))]
}

// Interval is Busy if the market of any of codes trades at now, or closed
// within the last 5 minutes; otherwise Round with a coin among them, and Idle
// without.
func Interval(codes []string, now time.Time) time.Duration {
	idle := Idle
	for _, c := range codes {
		if IsCoin(c) {
			idle = Round
			continue
		}
		m, ok := markets[marketOf(c)]
		if !ok {
			continue
		}
		t := now.In(m.zone)
		h := t.Hour()
		late := h < m.shut || h == m.shut && t.Minute() <= 5
		in := h >= m.open && late
		day := t
		if m.open > m.shut {
			in = h >= m.open || late
			if h < 9 { // still the session that began the day before
				day = t.AddDate(0, 0, -1)
			}
		}
		if d := day.Weekday(); in && d != time.Saturday && d != time.Sunday {
			return Busy
		}
	}
	return idle
}
