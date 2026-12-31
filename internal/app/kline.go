// When the days and weeks of the code on show are asked for, and what of them
// is kept.
package app

import (
	"errors"
	"log"
	"maps"
	"math"
	"slices"
	"time"

	"leek-desktop/internal/quote"
)

const (
	klineFile  = "kline.json"
	klinePause = 300 * time.Millisecond // a list leafed through asks for none
	// candleVersion grows as candles gain what older ones lack: 1 is volume.
	candleVersion = 1
)

// The periods of the detail. Each opening of the window starts live.
const (
	live = iota
	daily
	weekly
)

// candleSet is what is had of one code. Averages are not kept.
type candleSet struct {
	Version     int
	Symbol      string // what the requests call it
	Days, Weeks []quote.Candle
	Day, Week   quote.CandleFetch
}

type klines struct {
	sets *map[string]candleSet // replaced whole, never written into

	code   string // on show in the detail
	period int
	seq    int  // of what is on show, to drop a pause overtaken
	busy   bool // one request at a time
}

// chartShown reports whether there is a window with a detail open.
func (a *app) chartShown() bool {
	return a.window != nil && !a.hidden && a.edit.opened.Peek() != ""
}

// wantCandles is told what the detail draws.
func (a *app) wantCandles(code string, period int) {
	k := &a.kline
	if code == k.code && period == k.period {
		return
	}
	k.code, k.period = code, period
	k.seq++
	if a.reviews.day.Peek() != -1 {
		a.reviews.day.Set(-1)
	}
	// A reading of another chart would point elsewhere in this one.
	if a.edit.hover.Peek() != -1 {
		a.edit.hover.Set(-1)
	}
	if period == live {
		return
	}
	seq := k.seq
	time.AfterFunc(klinePause, func() {
		a.onMain(func() {
			if seq == a.kline.seq {
				a.fetchCandles()
			}
		})
	})
}

// weeksStale reports whether weeks disagree with what days make of the same
// weeks, as after an ex-dividend day has moved every price.
func weeksStale(weeks, days []quote.Candle) bool {
	if len(weeks) == 0 || len(days) == 0 {
		return false
	}
	made := quote.Weeks(days)
	// The last of either may be unfinished.
	for _, w := range made[:max(0, len(made)-1)] {
		i := slices.IndexFunc(weeks[:len(weeks)-1], func(c quote.Candle) bool { return c.Day == w.Day })
		if i >= 0 && math.Abs(weeks[i].Close-w.Close) > math.Abs(w.Close)*5e-4 {
			return true
		}
	}
	return false
}

// candlesDue tells which request is due for what is on show: days, then for
// the weekly chart the weeks.
func (a *app) candlesDue(now time.Time) (week, ok bool) {
	k := &a.kline
	// A code taken off the list keeps no record, so nothing would count the
	// requests for it.
	if !slices.Contains(a.data.Codes(), k.code) || k.period == live || !quote.HasCandles(k.code) || now.Before(a.minutes.Until) {
		return false, false
	}
	c, q := (*k.sets)[k.code], a.prices.Peek()[k.code]
	if quote.CandlesDue(k.code, c.Day, len(c.Days) > 0, q, now) {
		return false, true
	}
	if k.period != weekly {
		return false, false
	}
	f := c.Week
	switch {
	case weeksStale(c.Weeks, c.Days):
		f.OK = time.Time{}
	case len(c.Weeks) > 0:
		return false, false // the days bring them up to date
	}
	return true, quote.CandlesDue(k.code, f, false, q, now)
}

// fetchCandles asks for what is due of the code on show. It takes its turn
// with the series, and gives it up if another is on show by then.
func (a *app) fetchCandles() {
	// Due by the same beats as these.
	a.fetchFacts()
	a.firstNotices()
	k := &a.kline
	if k.busy || !a.shows() {
		return
	}
	week, ok := a.candlesDue(time.Now())
	if !ok {
		return
	}
	k.busy = true
	code, symbol := k.code, (*k.sets)[k.code].Symbol
	go func() {
		a.slot <- struct{}{}
		a.onMain(func() {
			if a.kline.code != code {
				<-a.slot
				a.kline.busy = false
				a.fetchCandles()
				return
			}
			go a.askCandles(code, symbol, week)
		})
	}()
}

// askCandles holds the slot until the request is done and the gap is past.
func (a *app) askCandles(code, symbol string, week bool) {
	var candles []quote.Candle
	var err error
	if symbol == "" {
		symbol, err = a.quotes.Symbol(code)
	}
	if err == nil {
		if week {
			candles, err = a.quotes.WeekCandles(symbol)
		} else {
			candles, err = a.quotes.Candles(symbol)
		}
	}
	if !errors.Is(err, quote.ErrHeld) {
		time.Sleep(seriesGap)
	}
	<-a.slot
	a.onMain(func() { a.gotCandles(code, symbol, week, candles, err, time.Now()) })
}

// gotCandles takes in an answer. A failure leaves what there was.
func (a *app) gotCandles(code, symbol string, week bool, candles []quote.Candle, err error, now time.Time) {
	k := &a.kline
	k.busy = false
	if errors.Is(err, quote.ErrHeld) {
		return // nothing was sent
	}
	c := (*k.sets)[code]
	c.Version, c.Symbol = candleVersion, symbol
	f, had := &c.Day, &c.Days
	if week {
		f, had = &c.Week, &c.Weeks
	}
	if today := tradingDay(code, now); f.Day != today {
		f.Day, f.Tries = today, 0
	}
	f.Tries, f.At = f.Tries+1, now
	switch {
	case errors.Is(err, quote.ErrNoSeries):
		f.OK = now // an answer too: there is none
	case errors.Is(err, quote.ErrBlocked):
		// The series are asked of the same host.
		a.minutes.Until = now.Add(blockedWait)
		a.keepUntil()
	case err != nil:
		log.Print("candles: ", err)
	default:
		f.OK, *had = now, candles
	}
	sets := maps.Clone(*k.sets)
	sets[code] = c
	listed := a.data.Codes()
	maps.DeleteFunc(sets, func(code string, _ candleSet) bool { return !slices.Contains(listed, code) })
	k.sets = &sets
	if err := a.data.WriteCache(klineFile, sets); err != nil {
		log.Print(err)
	}
	a.drawn.Set(a.drawn.Peek() + 1)
	a.wake()
	a.fetchCandles()
}

// keepUntil writes how long the host is to be left alone.
func (a *app) keepUntil() {
	if err := a.data.WriteCache(seriesFile, a.minutes); err != nil {
		log.Print(err)
	}
}

func (a *app) readCandles() {
	sets := map[string]candleSet{}
	if !a.data.ReadCache(klineFile, &sets) || sets == nil {
		sets = map[string]candleSet{}
	}
	// Clearing the record of the fetch alone would not do: none is asked for
	// at a weekend while there are old ones to show.
	for code, c := range sets {
		if c.Version != candleVersion {
			sets[code] = candleSet{Version: candleVersion, Symbol: c.Symbol}
		}
	}
	a.kline.sets = &sets
}

// candlesOf is the candles to draw: the days with today's, or the weeks with the
// current one made of those days.
func (a *app) candlesOf(code string, period int, q quote.Quote, now time.Time) []quote.Candle {
	c := (*a.kline.sets)[code]
	days := quote.WithQuote(c.Days, q, now)
	if period != weekly {
		return days
	}
	recent := quote.Weeks(days)
	switch {
	case len(c.Weeks) == 0:
		return nil
	case weeksStale(c.Weeks, c.Days):
		return recent
	case len(recent) == 0 || recent[len(recent)-1].Day < c.Weeks[len(c.Weeks)-1].Day:
		return c.Weeks
	}
	return quote.Splice(c.Weeks, recent)
}
