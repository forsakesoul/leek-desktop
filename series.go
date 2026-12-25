package main

import (
	"errors"
	"log"
	"maps"
	"time"

	"leek-desktop/internal/quote"
)

const (
	seriesFile  = "minute.json"
	seriesRetry = 10 * time.Minute // at least, between two tries of one day
	seriesTries = 2                // a day, for each code
	seriesGap   = time.Second      // between two requests
	blockedWait = 30 * time.Minute
	openMinute  = 9*60 + 31 // every market with a series opens at 9:30 its time
)

// fetched is what was asked of one code on its latest trading day.
type fetched struct {
	Day   string
	Tries int
	Done  bool // the series of that day came
	At    time.Time
}

// minuteCache outlives the run: the source blocks those who ask too much,
// and a restart is no reason to ask again.
type minuteCache struct {
	Until  time.Time // the source is left alone until then
	Coins  time.Time // as Until, the other source, of coins
	Codes  map[string]fetched
	Series map[string]quote.Series
}

func tradingDay(code string, at time.Time) string {
	return quote.LocalTime(code, at).Format("20060102")
}

// until is where the refusals of the source of code are kept.
func (c *minuteCache) until(code string) *time.Time {
	if quote.IsCoin(code) {
		return &c.Coins
	}
	return &c.Until
}

// seriesDue reports whether to ask for the series of code: once a trading
// day, and once more after the open if that did not bring today's. With one
// of an earlier day to show, the first waits for the open too: a panel that
// stays up would spend both tries around midnight.
func (a *app) seriesDue(code string, now time.Time) bool {
	if !quote.HasMinutes(code) || a.fetching[code] || now.Before(*a.minutes.until(code)) {
		return false
	}
	f, today := a.minutes.Codes[code], tradingDay(code, now)
	switch {
	case f.Day != today:
		if len(a.minutes.Series[code].Prices) == 0 {
			return true
		}
	case f.Done || f.Tries >= seriesTries || now.Sub(f.At) < seriesRetry:
		return false
	}
	local := quote.LocalTime(code, now)
	traded := a.prices.Peek()[code].Time
	open := openMinute
	if quote.IsCoin(code) {
		open = 5 // of the UTC day, when its first bar is whole
	}
	return local.Hour()*60+local.Minute() >= open && !traded.IsZero() && tradingDay(code, traded) == today
}

// fetchSeries asks for the sparklines while something shows them.
func (a *app) fetchSeries() {
	if a.panel == nil && a.float == nil && (a.window == nil || a.hidden) {
		return
	}
	now := time.Now()
	for _, code := range a.data.Codes() {
		if !a.seriesDue(code, now) {
			continue
		}
		a.fetching[code] = true
		go func() {
			a.slot <- struct{}{}
			series, err := a.quotes.Minute(code)
			if !errors.Is(err, quote.ErrHeld) {
				time.Sleep(seriesGap)
			}
			<-a.slot
			a.onMain(func() { a.gotSeries(code, series, err, time.Now()) })
		}()
	}
}

// gotSeries takes in a series. A failure leaves the one there was.
func (a *app) gotSeries(code string, series quote.Series, err error, now time.Time) {
	delete(a.fetching, code)
	if errors.Is(err, quote.ErrHeld) {
		return // nothing was sent
	}
	f, today := a.minutes.Codes[code], tradingDay(code, now)
	if f.Day != today {
		f = fetched{Day: today}
	}
	f.Tries, f.At = f.Tries+1, now
	switch {
	case errors.Is(err, quote.ErrNoSeries):
		// Outside its hours there is one price of a US stock: worth another
		// try once it has opened.
	case errors.Is(err, quote.ErrBlocked):
		*a.minutes.until(code) = now.Add(blockedWait)
	case err == nil:
		f.Done = series.Date == today
		all := maps.Clone(a.series.Peek())
		if series.Date >= all[code].Date {
			all[code] = series.Extend(a.prices.Peek()[code])
			a.series.Set(all)
			a.minutes.Series[code] = all[code]
			a.wake()
		}
	}
	a.minutes.Codes[code] = f
	if err := a.data.WriteCache(seriesFile, a.minutes); err != nil {
		log.Print(err)
	}
}

// keepMinutes writes the series as they are now, with the points polled since
// each was asked for: the day's is not asked for again.
func (a *app) keepMinutes() {
	a.minutes.Series = a.series.Peek()
	if err := a.data.WriteCache(seriesFile, a.minutes); err != nil {
		log.Print(err)
	}
}

// readMinutes takes up where the last run left off.
func (a *app) readMinutes() {
	var c minuteCache
	if !a.data.ReadCache(seriesFile, &c) || c.Codes == nil || c.Series == nil {
		c = minuteCache{Until: c.Until, Coins: c.Coins, Codes: map[string]fetched{}, Series: map[string]quote.Series{}}
	}
	a.minutes = c
	a.series.Set(maps.Clone(c.Series))
}
