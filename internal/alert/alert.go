// Package alert decides which rules a round of quotes has crossed.
package alert

import (
	"strings"
	"time"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// again is how long a rule stays quiet after it was told.
const again = 3 * time.Minute

// Hit is a rule crossed, at the quote that crossed it.
type Hit struct {
	Rule  store.Rule
	Quote quote.Quote
}

type condition struct {
	code string
	rule store.Rule
}

// Judge remembers what the next round is compared with. The zero value is
// ready, and it is not safe for concurrent use.
type Judge struct {
	last  map[string]quote.Quote
	fired map[condition]time.Time
}

// Check takes in a round: quotes is everything listed. A quote without a
// price is passed over, so that the next one is compared with the one
// before the gap.
func (j *Judge) Check(quotes []quote.Quote, rules map[string][]store.Rule, now time.Time) []Hit {
	// The monotonic clock stands still while the computer sleeps.
	now = now.Round(0)
	last := map[string]quote.Quote{}
	if j.fired == nil {
		j.fired = map[condition]time.Time{}
	}
	var hits []Hit
	for _, q := range quotes {
		old, seen := j.last[q.Code]
		if q.Price <= 0 || q.Bad || q.Empty || seen && day(q) < day(old) {
			if seen {
				last[q.Code] = old
			}
			continue
		}
		kept := q
		// A coin's day turns at midnight UTC, and the source may still give
		// the old base for a while: the new day has not begun until it moves.
		if seen && quote.IsCoin(q.Code) && day(q) != day(old) && base(q) == base(old) {
			kept.Time = old.Time
		}
		last[q.Code] = kept
		// US stocks and funds are measured differently by each source.
		if !seen || old.Source != q.Source && differs(q.Code) {
			continue
		}
		for _, r := range rules[q.Code] {
			was, is := old.Price, q.Price
			// When the late session ends the price goes back to the close,
			// which was the previous close until now, with nothing traded.
			if !r.Change && strings.HasPrefix(q.Code, "usr_") && old.PrevClose != q.PrevClose && q.Price == old.PrevClose {
				continue
			}
			if r.Change {
				var ok bool
				if was, ok = percentBefore(old, q); !ok {
					continue
				}
				is = q.Percent
			}
			crossed := was < r.Target && is >= r.Target
			if r.Below {
				crossed = was > r.Target && is <= r.Target
			}
			key := condition{q.Code, r}
			if at, told := j.fired[key]; crossed && (!told || now.Sub(at) >= again) {
				j.fired[key] = now
				hits = append(hits, Hit{r, q})
			}
		}
	}
	j.last = last
	return hits
}

func isFund(code string) bool { return len(code) == 6 && strings.Trim(code, "0123456789") == "" }

func differs(code string) bool { return isFund(code) || strings.HasPrefix(code, "usr_") }

func day(q quote.Quote) string {
	if q.Time.IsZero() {
		return ""
	}
	return quote.LocalTime(q.Code, q.Time).Format(time.DateOnly)
}

// base is what the percentage of q is against.
func base(q quote.Quote) float64 {
	if isFund(q.Code) {
		return q.Nav
	}
	return q.PrevClose
}

// percentBefore is what the percentage of q is compared with: 0 on a new
// trading day, and nothing if the base changed within one.
func percentBefore(old, q quote.Quote) (float64, bool) {
	changed := base(old) != base(q) || old.Estimated != q.Estimated
	// A night session runs past midnight: for a future only a new base is a
	// new day.
	if strings.HasPrefix(q.Code, "nf_") || strings.HasPrefix(q.Code, "hf_") {
		if changed {
			return 0, true
		}
		return old.Percent, true
	}
	if day(q) != day(old) {
		return 0, !quote.IsCoin(q.Code) || changed
	}
	return old.Percent, !changed
}
