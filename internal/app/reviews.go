// The reviews: what is read of them, and the few things written to them. Only
// the plain look chosen has any of it, and neither starting nor the quotes
// ever read a review.
package app

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/review"
	"leek-desktop/internal/store"
)

const (
	reviewPause = 200 * time.Millisecond // of typing, before the reviews are searched
	listWidth   = 292                    // of the reviews, beside one
)

// Swapped by tests, which open, show and trash no file.
var (
	openFile  = mygo.Shell.OpenPath
	showFile  = mygo.Shell.ShowItemInFolder
	trashFile = mygo.Shell.TrashItem
)

// reviewDoc is the review on show. Its text is "" while it is being read.
type reviewDoc struct {
	key     string
	loading bool
	doc     review.Doc
	err     error
}

// reviewsState is what is held of the reviews, forgotten behind the veil.
type reviewsState struct {
	root string // the folder of the reviews
	lib  *review.Library

	on      *ui.Signal[bool] // the main window shows them
	list    *ui.Signal[[]review.Meta]
	loaded  *ui.Signal[bool]
	failed  *ui.Signal[say] // why they could not be listed
	sel     *ui.Signal[string]
	doc     *ui.Signal[reviewDoc]
	query   *ui.Signal[string]
	hits    *ui.Signal[map[string]string] // the line found by key, nil with no search
	unfound *ui.Signal[say]               // why they could not be searched
	when    *ui.Signal[string]            // "all", "week", "month", "d90" or "pick"
	from    *ui.Signal[time.Time]
	to      *ui.Signal[time.Time]
	stock   *ui.Signal[string] // a code, "" for any
	reading *ui.Signal[bool]   // a narrow window shows the text, not the list
	day     *ui.Signal[int]    // the day of the chart last pointed at
	jump    *ui.Signal[string] // a key gone to, to be scrolled to once it is listed
	seek    bool               // the search field takes the keyboard as it is made

	open *ui.Signal[bool] // a dialog of theirs
	seq  *ui.Signal[int]  // of the dialog, to make it anew
	dlg  *reviewDialog

	used, scanning, again bool
	// Each moves as what was asked for is overtaken.
	scanGen, docGen, searchGen, actGen int
	stopScan, stopSearch               context.CancelFunc
	// Lists are numbered as they are asked for: the one in flight from the
	// window is scan, and none older than taken is of use.
	scans, scan, taken int
	asked              string // the key whose text was last asked for
	finding            bool   // what is typed has no answer yet
}

func newReviews(root string) reviewsState {
	return reviewsState{
		lib: review.New(root, quote.Valid), root: root,
		on: ui.NewSignal(false), list: ui.NewSignalFunc([]review.Meta(nil), nil), loaded: ui.NewSignal(false),
		failed: ui.NewSignalFunc(say(nil), nil), sel: ui.NewSignal(""),
		doc: ui.NewSignalFunc(reviewDoc{}, nil), query: ui.NewSignal(""),
		hits: ui.NewSignalFunc(map[string]string(nil), nil), unfound: ui.NewSignalFunc(say(nil), nil),
		when: ui.NewSignal("all"), from: ui.NewSignal(time.Time{}), to: ui.NewSignal(time.Time{}),
		stock: ui.NewSignal(""), reading: ui.NewSignal(false), day: ui.NewSignal(-1), jump: ui.NewSignal(""),
		open: ui.NewSignal(false), seq: ui.NewSignal(0),
	}
}

// reviewsRoot is where reviews are kept: beside the data -data names, else on
// Windows out of the profile that roams, else beside the data.
func reviewsRoot(args []string, dir, goos string, cache func() (string, error)) (string, error) {
	if goos != "windows" || dataNamed(args) != "" {
		return filepath.Join(dir, "reviews"), nil
	}
	local, err := cache()
	return filepath.Join(local, "pulse", "reviews"), err
}

// reviewing is whether the main window shows the reviews.
func (a *app) reviewing() bool { return a.reviews.on.Get() && a.layout.Get().Plain }

// today is the day it is here.
func (a *app) today() string { return a.now().Local().Format(time.DateOnly) }

// dropReviews leaves whatever is on its way unheard.
func (a *app) dropReviews() {
	r := &a.reviews
	r.docGen++
	r.actGen++
	a.stopScanning()
	a.stopSearching()
	// What was cut short is asked for again by whatever needs it.
	r.used = r.used && r.loaded.Peek()
	r.asked = ""
	r.jump.Set("")
	if r.doc.Peek().loading {
		r.doc.Set(reviewDoc{})
	}
	a.closeReviewDialog()
}

// stopScanning cancels the list on its way, if any.
func (a *app) stopScanning() {
	r := &a.reviews
	r.scanGen++
	r.scanning, r.again = false, false
	if r.stopScan != nil {
		r.stopScan()
	}
}

// stopSearching cancels the search on its way or waiting to be.
func (a *app) stopSearching() {
	r := &a.reviews
	r.searchGen++
	if r.stopSearch != nil {
		r.stopSearch()
	}
}

// forgetReviews leaves nothing of them behind the veil.
func (a *app) forgetReviews() {
	r := &a.reviews
	a.dropReviews()
	r.used, r.seek, r.finding = false, false, false
	a.leaveReviews()
	r.list.Set(nil)
	r.loaded.Set(false)
	r.failed.Set(nil)
	r.sel.Set("")
	r.doc.Set(reviewDoc{})
	r.query.Set("")
	r.hits.Set(nil)
	r.unfound.Set(nil)
	r.when.Set("all")
	r.from.Set(time.Time{})
	r.to.Set(time.Time{})
	r.stock.Set("")
	r.reading.Set(false)
	r.day.Set(-1)
}

// leaveReviews gives the window back to the list. A jump the reviews had yet
// to scroll to is over with that.
func (a *app) leaveReviews() {
	a.reviews.on.Set(false)
	a.reviews.jump.Set("")
}

// showReviews puts the reviews in the window, read anew.
func (a *app) showReviews() {
	if !a.data.Plain {
		return
	}
	r := &a.reviews
	r.on.Set(true)
	r.reading.Set(false)
	a.refreshReviews()
}

// wantReviews reads them the first time something needs them.
func (a *app) wantReviews() {
	if !a.reviews.used {
		a.refreshReviews()
	}
}

// refreshReviews reads them all anew. Asked during a read, one more follows.
func (a *app) refreshReviews() {
	r := &a.reviews
	if !a.data.Plain {
		return
	}
	if r.scanning {
		r.again = true
		return
	}
	r.scanning, r.used = true, true
	r.scanGen++
	r.scans++
	r.scan = r.scans
	gen, n, lib := r.scanGen, r.scan, r.lib
	ctx, stop := context.WithCancel(context.Background())
	r.stopScan = stop
	go func() {
		list, err := lib.List(ctx)
		a.onMain(func() {
			stop()
			if gen != r.scanGen || !a.data.Plain {
				return
			}
			r.scanning, r.taken = false, n
			a.gotReviews(list, err)
			if r.again {
				r.again = false
				a.refreshReviews()
			}
		})
	}()
}

// gotReviews takes in a list, and reads again what is on show of it.
func (a *app) gotReviews(list []review.Meta, err error) {
	r := &a.reviews
	r.used = true
	r.loaded.Set(true)
	if err != nil {
		log.Print("reviews: cannot list")
		r.failed.Set(a.reviewSays(err))
		r.list.Set(nil)
	} else {
		r.failed.Set(nil)
		r.list.Set(list)
	}
	read := r.docGen
	a.settleReview()
	if r.on.Peek() {
		if read == r.docGen {
			a.loadReview() // the same one, which may have changed
		}
		if strings.TrimSpace(r.query.Peek()) != "" {
			a.searchReviews()
		}
	}
	a.wake()
}

// reviewRange is the days the choice of date takes in, "" for no bound, and
// whether there is a choice.
func (a *app) reviewRange() (from, to string, chosen bool) {
	r := &a.reviews
	now := a.now().Local()
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	switch r.when.Get() {
	case "week":
		return day(now.AddDate(0, 0, -(int(now.Weekday())+6)%7)), day(now), true
	case "month":
		return day(now.AddDate(0, 0, 1-now.Day())), day(now), true
	case "d90":
		return day(now.AddDate(0, 0, -89)), day(now), true
	case "pick":
		return day(r.from.Get()), day(r.to.Get()), true
	}
	return "", "", false
}

// pickRange starts a range picked by hand at the thirty days past.
func (a *app) pickRange() {
	r := &a.reviews
	if r.from.Peek().IsZero() {
		now := a.now().Local()
		r.from.Set(now.AddDate(0, 0, -29))
		r.to.Set(now)
	}
}

// shownReviews is those the filters and the search let through.
func (a *app) shownReviews() []review.Meta {
	r := &a.reviews
	from, to, dated := a.reviewRange()
	stock, hits := r.stock.Get(), r.hits.Get()
	return slices.DeleteFunc(slices.Clone(r.list.Get()), func(m review.Meta) bool {
		if dated && (m.Day == "" || m.Day < from || m.Day > to) {
			return true
		}
		if stock != "" && !mentions(m, stock) {
			return true
		}
		if hits != nil {
			_, found := hits[m.Key]
			return !found
		}
		return false
	})
}

func mentions(m review.Meta, code string) bool {
	return slices.ContainsFunc(m.Stocks, func(s review.Stock) bool { return s.Code == code })
}

// filtered is whether anything is held back.
func (a *app) filtered() bool {
	r := &a.reviews
	return r.when.Get() != "all" || r.stock.Get() != "" || r.hits.Get() != nil
}

func (a *app) clearReviewFilters() {
	r := &a.reviews
	r.when.Set("all")
	r.stock.Set("")
	r.query.Set("")
	a.searchReviews()
}

// settleReview keeps the one chosen among those on show.
func (a *app) settleReview() {
	r := &a.reviews
	shown := a.shownReviews()
	if slices.ContainsFunc(shown, func(m review.Meta) bool { return m.Key == r.sel.Peek() }) {
		return
	}
	key := ""
	if len(shown) > 0 {
		key = shown[0].Key
	}
	r.sel.Set(key)
	r.reading.Set(false)
	if r.on.Peek() {
		a.loadReview()
	}
}

// loadReview reads the one chosen.
func (a *app) loadReview() {
	r := &a.reviews
	key := r.sel.Peek()
	r.docGen++
	r.asked = key
	gen, lib := r.docGen, r.lib
	if key == "" || !a.data.Plain {
		r.doc.Set(reviewDoc{})
		return
	}
	// The text there is stays while the same one is read again.
	if r.doc.Peek().key != key {
		r.doc.Set(reviewDoc{key: key, loading: true})
	}
	go func() {
		doc, err := lib.Read(key)
		a.onMain(func() {
			if gen != r.docGen || !a.data.Plain {
				return
			}
			r.doc.Set(reviewDoc{key: key, doc: doc, err: err})
			a.wake()
		})
	}()
}

// chosen reads the one the list came to, unless it was asked for already.
func (a *app) chosen() {
	if a.reviews.sel.Peek() != a.reviews.jump.Peek() {
		a.reviews.jump.Set("") // another was chosen before it was listed
	}
	if a.reviews.sel.Peek() != a.reviews.asked {
		a.loadReview()
	}
}

// searchReviews looks for what is typed once typing pauses. It goes nowhere
// but to the files.
func (a *app) searchReviews() {
	r := &a.reviews
	a.stopSearching()
	r.unfound.Set(nil)
	gen, query := r.searchGen, strings.TrimSpace(r.query.Peek())
	r.finding = query != "" && a.data.Plain
	if !r.finding {
		r.hits.Set(nil)
		a.settleReview()
		return
	}
	a.later(reviewPause, func() {
		if gen != r.searchGen {
			return
		}
		ctx, stop := context.WithCancel(context.Background())
		r.stopSearch = stop
		lib := r.lib
		go func() {
			found, err := lib.Search(ctx, query)
			a.onMain(func() {
				stop()
				if gen != r.searchGen || !a.data.Plain || errors.Is(err, context.Canceled) {
					return
				}
				var hits map[string]string // none, and all are listed
				if err != nil {
					log.Print("reviews: cannot search")
					r.unfound.Set(a.reviewSays(err))
				} else {
					hits = make(map[string]string, len(found))
					for _, h := range found {
						hits[h.Key] = h.Line
					}
				}
				r.finding = false
				r.hits.Set(hits)
				a.settleReview()
				a.wake()
			})
		}()
	})
}

// showReview goes to one review, clearing whatever would hide it.
func (a *app) showReview(key string) {
	r := &a.reviews
	if !a.data.Plain {
		return
	}
	if i := slices.IndexFunc(r.list.Peek(), func(m review.Meta) bool { return m.Key == key }); i >= 0 {
		a.uncover(r.list.Peek()[i])
	}
	r.on.Set(true)
	r.sel.Set(key)
	r.reading.Set(true)
	r.jump.Set(key) // last: a list about to go must not take it
	a.loadReview()
}

// uncover drops the filters that would hide m, and a search that does or, not
// yet answered, might.
func (a *app) uncover(m review.Meta) {
	r := &a.reviews
	if from, to, dated := a.reviewRange(); dated && (m.Day == "" || m.Day < from || m.Day > to) {
		r.when.Set("all")
	}
	if code := r.stock.Peek(); code != "" && !mentions(m, code) {
		r.stock.Set("")
	}
	if strings.TrimSpace(r.query.Peek()) == "" {
		return
	}
	if _, found := r.hits.Peek()[m.Key]; r.finding || !found {
		r.query.Set("")
		a.searchReviews()
	}
}

// showReviewsOf is the reviews that mention code, the latest first.
func (a *app) showReviewsOf(code string) {
	r := &a.reviews
	a.clearReviewFilters()
	r.stock.Set(code)
	r.on.Set(true)
	r.reading.Set(false)
	r.sel.Set("")
	r.jump.Set("")
	a.settleReview()
	a.refreshReviews()
}

// ofDay is the review of day: that of the standard name, else the only one.
// several says there are more and none of them standard.
func ofDay(list []review.Meta, day string) (m review.Meta, found, several bool) {
	n := 0
	for _, it := range list {
		if it.Day != day {
			continue
		}
		if strings.EqualFold(it.Key, day+".md") {
			return it, true, false
		}
		m, n = it, n+1
	}
	return m, n == 1, n > 1
}

// withReviews reads them all anew and hands them to fn, unless something else
// was asked for, or the veil fell, meanwhile. A list the files have moved on
// from is read again.
func (a *app) withReviews(fn func([]review.Meta)) {
	r := &a.reviews
	if !a.data.Plain {
		return
	}
	r.actGen++
	r.scans++
	gen, n, lib := r.actGen, r.scans, r.lib
	go func() {
		list, err := lib.List(context.Background())
		a.onMain(func() {
			if gen != r.actGen || !a.data.Plain || a.hidden {
				return
			}
			if n < r.taken {
				a.withReviews(fn)
				return
			}
			r.taken = n
			// An older list on its way must not land over this one.
			again := false
			if r.scanning && r.scan < n {
				again = r.again
				a.stopScanning()
			}
			a.gotReviews(list, err)
			if again {
				a.refreshReviews()
			}
			if err != nil {
				a.sayReview(a.reviewSays(err))
				return
			}
			fn(list)
		})
	}()
}

// pickAmong shows the reviews of a day that has several, to choose from.
func (a *app) pickAmong(list []review.Meta, day string) {
	i := slices.IndexFunc(list, func(m review.Meta) bool { return m.Day == day })
	if i < 0 {
		return
	}
	a.clearReviewFilters()
	a.showReview(list[i].Key)
	a.reviews.reading.Set(false)
	a.sayReview(func(l look.Look) string { return l.ReviewSeveral() })
}

// openReview hands a review to the editor of the user's. A failure writes
// nothing again.
func (a *app) openReview(key string) {
	if !a.data.Plain || a.hidden {
		return
	}
	path, err := a.reviews.lib.Path(key)
	if err != nil {
		a.sayReview(a.reviewSays(err))
		return
	}
	if err := openFile(path); err != nil {
		log.Print("reviews: cannot open")
		a.showReviewDialog(&reviewDialog{kind: dialogMessage, key: key, says: func(l look.Look) string { return l.ReviewNotOpened() }})
	}
}

func (a *app) revealReview(key string) {
	path, err := a.reviews.lib.Path(key)
	if err != nil {
		a.sayReview(a.reviewSays(err))
		return
	}
	showFile(path)
}

// told says once where reviews are kept, before the first is written.
func (a *app) told(then func()) {
	if a.data.ReviewTold {
		then()
		return
	}
	a.showReviewDialog(&reviewDialog{kind: dialogNotice, then: func() {
		a.save(func(d *store.Data) error { d.ReviewTold = true; return nil })
		then()
	}})
}

// nameOf is what code is called in a review: its real name, or else what an
// earlier review called it.
func (a *app) nameOf(code string) string {
	if q := a.quotes.Snapshot([]string{code})[0]; q.Name != "" && q.Name != code {
		return q.Name
	}
	for _, m := range a.reviews.list.Peek() {
		for _, s := range m.Stocks {
			if s.Code == code {
				return s.Name
			}
		}
	}
	return code
}

// sectionsOf is what is added for codes, with the price of the moment if the
// review is today's.
func (a *app) sectionsOf(codes []string, today bool) []review.Section {
	var out []review.Section
	for _, code := range codes {
		s := review.Section{Name: a.nameOf(code), Code: code}
		if today {
			var cost float64
			if quote.Holdable(code) {
				cost = a.data.Holdings[code].Cost
			}
			s.Note = a.look().Recorded(a.quotes.Snapshot([]string{code})[0], cost)
		}
		out = append(out, s)
	}
	return out
}

// createReview makes the review of day, which was not there, and opens it.
// today is one reading of the clock, so that the head and the prices agree with
// what was looked for. taken is for a name that turns out to be taken.
func (a *app) createReview(day, today string, codes []string, taken func()) {
	if !a.data.Plain {
		return
	}
	l := a.look()
	head := l.Backfilled(today)
	if day == today {
		head = l.IndexLine(a.quotes.Snapshot(worldIndexes))
	}
	key, err := a.reviews.lib.Create(day, head, a.sectionsOf(codes, day == today))
	switch {
	case errors.Is(err, review.ErrExists):
		taken()
		return
	case err != nil:
		log.Print("reviews: cannot create")
		a.sayReview(a.reviewSays(err))
		a.wrote()
		return
	}
	a.wrote()
	if a.reviews.on.Peek() {
		// Not listed yet: what it holds is what it was made with.
		made := review.Meta{Key: key, Day: day}
		for _, code := range codes {
			made.Stocks = append(made.Stocks, review.Stock{Code: code})
		}
		a.uncover(made)
		a.reviews.sel.Set(key)
		a.reviews.jump.Set(key)
	}
	a.openReview(key)
}

// appendReview adds codes to a review still at version.
func (a *app) appendReview(key, version, day string, codes []string, thenOpen bool) {
	if !a.data.Plain || len(codes) == 0 {
		return
	}
	_, err := a.reviews.lib.Append(key, version, a.sectionsOf(codes, day == a.today()))
	a.wrote()
	if err != nil {
		log.Print("reviews: cannot add")
		a.sayReview(a.reviewSays(err))
		return
	}
	if thenOpen {
		a.openReview(key)
	}
}

// wrote follows a change of the files: what was on its way is of before.
func (a *app) wrote() {
	r := &a.reviews
	r.docGen++
	a.stopScanning()
	a.stopSearching()
	r.scans++
	r.taken = r.scans
	r.asked = ""
	a.refreshReviews()
}

// addToday adds code to today's review, making it if there is none.
func (a *app) addToday(code string) { a.addOfToday(code, false, false) }

// addOfToday is addToday, told of where reviews are kept or not, and looking
// again after the name turned out taken or not.
func (a *app) addOfToday(code string, told, again bool) {
	a.withReviews(func(list []review.Meta) {
		day := a.today()
		m, found, several := ofDay(list, day)
		switch {
		case several:
			a.pickAmong(list, day)
		case found && m.Problem != nil:
			a.sayUnreadable(true)
		case found:
			doc, err := a.reviews.lib.Read(m.Key)
			switch {
			case err != nil:
				a.sayReview(a.reviewSays(err))
			case mentions(doc.Meta, code):
				a.openReview(m.Key)
			default:
				a.showReviewDialog(&reviewDialog{kind: dialogConfirm, key: m.Key, version: doc.Version, day: m.Day, codes: []string{code}, thenOpen: true})
			}
		case !told && !a.data.ReviewTold:
			// The day may turn, or get its review, while the notice is up.
			a.told(func() { a.addOfToday(code, true, again) })
		default:
			a.createReview(day, day, []string{code}, func() {
				if again {
					a.sayUnreadable(true)
					return
				}
				a.addOfToday(code, true, true)
			})
		}
	})
}

// writeReview is the end of the dialog of a new review.
func (a *app) writeReview() {
	d := a.reviews.dlg
	if d == nil || d.kind != dialogNew {
		return
	}
	day := d.date.Peek().Format(time.DateOnly)
	if day > a.today() {
		d.note.Set(true)
		return
	}
	codes := d.picked()
	a.closeReviewDialog()
	a.writeOf(day, codes, false, false)
}

// writeOf opens the review of day, making it with codes if there is none. told
// and again are as for addOfToday.
func (a *app) writeOf(day string, codes []string, told, again bool) {
	a.withReviews(func(list []review.Meta) {
		m, found, several := ofDay(list, day)
		switch {
		case several:
			a.pickAmong(list, day)
		case found:
			a.openReview(m.Key)
		case !told && !a.data.ReviewTold:
			a.told(func() { a.writeOf(day, codes, true, again) })
		default:
			today := a.today()
			a.createReview(day, today, codes, func() {
				if again {
					a.sayUnreadable(day == today)
					return
				}
				a.writeOf(day, codes, true, true)
			})
		}
	})
}

// sayUnreadable tells that the day has a review which cannot be read.
func (a *app) sayUnreadable(today bool) {
	a.sayReview(func(l look.Look) string {
		if today {
			return l.ReviewUnreadableToday()
		}
		return l.ReviewUnreadable()
	})
}

// addPicked is the end of the dialog that adds to a review.
func (a *app) addPicked() {
	d := a.reviews.dlg
	if d == nil || d.kind != dialogAdd && d.kind != dialogConfirm {
		return
	}
	codes := d.codes
	if d.kind == dialogAdd {
		codes = d.picked()
	}
	a.closeReviewDialog()
	if len(codes) > 0 {
		a.told(func() { a.appendReview(d.key, d.version, d.day, codes, d.thenOpen) })
	}
}

// addStocks opens the dialog that adds to the review on show.
func (a *app) addStocks(key string) {
	doc, err := a.reviews.lib.Read(key)
	if err != nil {
		a.sayReview(a.reviewSays(err))
		return
	}
	d := a.newPicks(&reviewDialog{kind: dialogAdd, key: key, version: doc.Version, day: doc.Day}, false)
	for _, s := range doc.Stocks {
		if on, listed := d.checks[s.Code]; listed {
			on.Set(true)
			d.have[s.Code] = true
		}
	}
	a.showReviewDialog(d)
}

// newReview opens the dialog of a new review.
func (a *app) newReview() {
	if !a.data.Plain {
		return
	}
	d := a.newPicks(&reviewDialog{kind: dialogNew, date: ui.NewSignal(a.now().Local()), note: ui.NewSignal(false)}, true)
	a.refreshReviews() // to say whether the day has one
	a.showReviewDialog(d)
}

// newPicks lists what may be picked in d, what is held first and, for a new
// review, picked.
func (a *app) newPicks(d *reviewDialog, check bool) *reviewDialog {
	d.filter, d.checks, d.have = ui.NewSignal(""), map[string]*ui.Signal[bool]{}, map[string]bool{}
	codes := a.data.Codes()
	held := func(code string) bool { _, ok := a.data.Holdings[code]; return ok }
	slices.SortStableFunc(codes, func(x, y string) int {
		switch {
		case held(x) == held(y):
			return 0
		case held(x):
			return -1
		}
		return 1
	})
	d.codes = codes
	for _, code := range codes {
		d.checks[code] = ui.NewSignal(check && held(code))
	}
	return d
}

func (a *app) askTrash(key string) {
	a.showReviewDialog(&reviewDialog{kind: dialogTrash, key: key})
}

func (a *app) trashReview(key string) {
	a.closeReviewDialog()
	path, err := a.reviews.lib.Path(key)
	if err != nil {
		a.sayReview(a.reviewSays(err))
		a.wrote()
		return
	}
	if err := trashFile(path); err != nil {
		log.Print("reviews: cannot trash")
		a.sayReview(func(l look.Look) string { return l.ReviewNotTrashed() })
	}
	a.wrote()
}

// bringBack lists again a stock that a review names.
func (a *app) bringBack(code string) {
	if len(code) == 6 && !strings.ContainsFunc(code, func(r rune) bool { return r < '0' || r > '9' }) {
		a.addFund(0, code)
		return
	}
	a.add(quote.Match{Code: code})
}

// protected is whether a path the user chose is of the reviews, which no
// file of the app's may be written over or taken from. "" is none chosen.
func (a *app) protected(path string) bool {
	return path != "" && a.reviews.lib.Protects(path)
}

func (a *app) reviewSays(err error) say {
	return func(l look.Look) string { return l.ReviewError(err) }
}

// sayReview tells what became of something asked of the reviews.
func (a *app) sayReview(says say) {
	a.showReviewDialog(&reviewDialog{kind: dialogMessage, says: says})
}
