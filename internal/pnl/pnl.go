// Package pnl works out what holdings have gained. It keeps raw values:
// rounding is for whoever shows them.
package pnl

import (
	"maps"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// Missing is why a holding has no figures, or cannot be put into yuan.
type Missing int

const (
	Nothing Missing = iota
	NoPrice
	NoRate
)

// Item is one holding, in its own currency.
type Item struct {
	Currency     string
	Value, Total float64
	Today        float64
	HasToday     bool // Today is known and of the current day, or a fund's last
	Missing      Missing
	Estimated    bool   // Today is from a fund's estimate
	Date         string // "12-24" of the data Today is from, if not now
	Stale        bool   // Today is of an earlier day, and left out of the sum
}

// Summary is the items and their sums in yuan.
type Summary struct {
	Items        map[string]Item
	Today, Total float64
	// LeftOut counts the holdings in neither sum, Stale those left out of
	// today's only.
	LeftOut, Stale int
}

var shanghai = zone("Asia/Shanghai")

func zone(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

func Compute(holdings map[string]store.Holding, quotes map[string]quote.Quote, rates quote.Rates, now time.Time) Summary {
	sum := Summary{Items: map[string]Item{}}
	for _, code := range slices.Sorted(maps.Keys(holdings)) {
		if quote.IsCoin(code) {
			continue // shown for its price alone, whatever the file holds
		}
		h, q := holdings[code], quotes[code]
		var it Item
		if isFund(code) {
			it = fund(h, q, now)
		} else {
			it = stock(h, q, now)
		}
		it.Currency = q.Currency
		rate := rates.Yuan(q.Currency)
		if it.Missing == Nothing && rate == 0 {
			it.Missing = NoRate
		}
		sum.Items[code] = it
		if it.Missing != Nothing {
			sum.LeftOut++
			continue
		}
		sum.Total += it.Total * rate
		switch {
		case it.Stale:
			sum.Stale++
		case it.HasToday:
			sum.Today += it.Today * rate
		default:
			sum.Stale++
		}
	}
	return sum
}

func isFund(code string) bool { return len(code) == 6 && strings.Trim(code, "0123456789") == "" }

func stock(h store.Holding, q quote.Quote, now time.Time) Item {
	if q.Price <= 0 {
		return Item{Missing: NoPrice}
	}
	it := Item{Value: h.Quantity * q.Price, Total: h.Quantity * (q.Price - h.Cost)}
	if q.DayClose > 0 {
		it.Today, it.HasToday = h.Quantity*(q.Price-q.DayClose), true
	}
	// Before a market opens, and on its holidays, the figures are of an
	// earlier day of its own.
	if !q.Time.IsZero() {
		if at := quote.LocalTime(q.Code, q.Time); at.Format(time.DateOnly) != quote.LocalTime(q.Code, now).Format(time.DateOnly) {
			it.Stale, it.Date = true, at.Format("01-02")
		}
	}
	return it
}

func fund(h store.Holding, q quote.Quote, now time.Time) Item {
	if q.Nav <= 0 {
		return Item{Missing: NoPrice} // money funds too: they have no net value
	}
	it := Item{Value: h.Quantity * q.Nav, Total: h.Quantity * (q.Nav - h.Cost)}
	today := now.In(shanghai).Format(time.DateOnly)
	if q.Estimated && q.Price > 0 && q.Time.In(shanghai).Format(time.DateOnly) == today && q.NavDate < today {
		it.Today, it.HasToday, it.Estimated = h.Quantity*(q.Price-q.Nav), true, true
		return it
	}
	if q.PrevNav > 0 {
		it.Today, it.HasToday = h.Quantity*(q.Nav-q.PrevNav), true
		if len(q.NavDate) >= 10 {
			it.Date = q.NavDate[5:10]
		}
	}
	return it
}
