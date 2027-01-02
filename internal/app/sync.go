// The watchlist sync: internal/syncer says what is due, and this makes it run,
// tells it what happens in the app and shows what it answers. Without an
// account service there is no engine and every entry here does nothing.
package app

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
)

const (
	// How long the lists are left alone after a row was pressed or clicked, so
	// that none moves from under the pointer.
	syncSettled = time.Second
	// How long after the store would not say who is signed in it is read again.
	syncReread = time.Minute
)

var (
	// errSyncLeave is that the sign-in has no leave to keep the watchlist.
	errSyncLeave = errors.New("sync: sign in to sync first")
	// errSyncLost is that the account's list was not read, and nothing says why.
	errSyncLost = errors.New("sync: preview not read")
)

// syncStep is how far the user's wish to turn the sync on has come.
type syncStep int

const (
	syncIdle syncStep = iota
	syncAuthorizing
	syncReading
)

// syncView is all the views have of the sync. Ask, Preview and Delete number
// what is shown of each: a confirmation given for another number does nothing.
type syncView struct {
	Status syncer.Status
	Step   syncStep
	// NeedsLeave is that the sign-in there is has to be made again to sync.
	NeedsLeave           bool
	Ask, Preview, Delete int
	// Err is why the sync the user agreed to was not turned on, where
	// Status.Failed does not say.
	Err error
	// Of the last yes: the account's list was asked for, and the sync had been
	// on before.
	Fetch, Restarted bool
	// Again is that a deletion confirmed has to be shown once more.
	Again bool
}

// syncWish is the user's yes to turning the sync on, given once and for one
// sign-in. It is not kept across runs.
type syncWish struct {
	fetch   bool
	account string // signed in as it was given, "" for no one
	action  int    // the sign-in that is to bring the leave
	// Whether the leave is there, and the account has been asked.
	leave, asked bool
	// With account, the sign-in the leave is of.
	grant string
	turn  uint64
}

// bind takes the sign-in that the wish has leave of.
func (w *syncWish) bind(st account.Status) {
	w.leave, w.account, w.grant, w.turn = true, st.Account, st.Grant, st.Turn
}

// bound is whether the sign-in is still that one, with its leave.
func (w *syncWish) bound(st account.Status) bool {
	return st.State == account.SignedIn && st.Sync &&
		st.Account == w.account && st.Grant == w.grant && st.Turn == w.turn
}

type queuedAction struct {
	start func()
	out   bool // a sign-out, which is made even on the way out
}

type syncing struct {
	engine *syncer.Engine // nil while there are no accounts
	doer   syncer.Doer
	view   *ui.Signal[syncView]
	wish   *syncWish

	// inside is a call into the engine under way, which is not to be entered
	// again.
	inside bool
	// Left by the engine's calls to the app, to be shown once it has returned.
	swapped, caughtUp bool

	timer  int // the number of the one timer that counts
	after  func(time.Duration, func()) (stop func())
	stop   func()             // of that timer
	err    error              // see syncView.Err
	cancel context.CancelFunc // of the request under way, nil with none
	// queued are actions with the account that wait for that request: the
	// sign-in is used by one at a time.
	queued []queuedAction
	// unread is that a request could not tell who is signed in.
	unread     bool
	stopped    bool
	deleteView bool // the user is looking at a deletion
	previewOf  string

	fetch, restarted, confirmed bool // see syncView
	// leaveAction is the last sign-in asking leave to sync: a failure of it is
	// one the user is to be told.
	leaveAction int
}

func newSyncing() syncing {
	return syncing{view: ui.NewSignalFunc(syncView{}, func(x, y syncView) bool { return reflect.DeepEqual(x, y) })}
}

// startSync makes the engine of the data there is.
func (a *app) startSync(doer syncer.Doer) {
	y := &a.sync
	y.engine, y.doer = syncer.Open(a.data.Dir(), syncHost{a}), doer
	if y.after == nil {
		y.after = func(d time.Duration, fn func()) func() {
			t := time.AfterFunc(d, func() { a.onMain(fn) })
			return func() { t.Stop() }
		}
	}
}

// engine calls into the engine, and shows what came of it once it has
// returned.
func (a *app) engine(call func(*syncer.Engine)) {
	y := &a.sync
	if y.engine == nil {
		return
	}
	if y.inside {
		panic("sync: the engine is entered again")
	}
	y.inside = true
	call(y.engine)
	y.inside = false
	if y.caughtUp {
		y.caughtUp = false
		a.problem.Set(nil)
	}
	if y.swapped {
		y.swapped = false
		a.takeSwapped()
	}
	a.showSync()
}

// syncHost is the app as the engine sees it. It saves, and leaves the showing
// of it to after the call.
type syncHost struct{ a *app }

func (h syncHost) Data() store.Data { return h.a.data.Data }
func (h syncHost) Broken() bool     { return h.a.data.Broken != nil }
func (h syncHost) Unsaved() bool    { return h.a.unsaved }

func (h syncHost) Ready() bool {
	a := h.a
	if a.data.Broken != nil || a.unsaved || a.picking || a.sort.held || a.sort.pressed || a.side.pressed {
		return false
	}
	now := a.now()
	if now.Sub(a.sort.touched) < syncSettled || now.Sub(a.side.touched) < syncSettled {
		return false
	}
	// The settings hold nothing of the lists.
	return !slices.ContainsFunc(a.mainDialogs(), func(open *ui.Signal[bool]) bool {
		return open != a.edit.settings && open.Peek()
	})
}

func (h syncHost) Replace(edit func(*store.Data)) syncer.Outcome {
	switch {
	case !h.Ready():
		return syncer.Busy
	case h.a.data.Swap(edit) != nil:
		return syncer.Unsaved
	}
	h.a.sync.swapped = true
	return syncer.Replaced
}

func (h syncHost) SetLink(link string) error {
	a := h.a
	if err := a.data.Swap(func(d *store.Data) { d.Link = link }); err != nil {
		return err
	}
	// All of the data went to disk with it.
	if a.unsaved {
		a.unsaved, a.sync.caughtUp = false, true
	}
	return nil
}

// takeSwapped shows the lists the sync has put in place of those shown.
func (a *app) takeSwapped() {
	was, now := a.saved.Peek(), a.data.Data.Clone()
	e := &a.edit
	// A group's filter is by its place.
	filter := e.filter.Peek()
	if g, ok := group(filter, was); ok {
		name := strings.TrimSpace(was.FundGroups[g].Name)
		filter = "all"
		if i := slices.IndexFunc(now.FundGroups, func(g store.Group) bool { return strings.TrimSpace(g.Name) == name }); i >= 0 {
			filter = "g" + strconv.Itoa(i)
		}
		e.filter.Set(filter)
	}
	had := was.Codes()
	// Before anything looks at the prices: see Forget.
	a.quotes.Forget(slices.DeleteFunc(now.Codes(), func(c string) bool { return slices.Contains(had, c) }))
	if code := e.opened.Peek(); code != "" && !slices.Contains(shown(now, filterOf(now, filter)), code) {
		a.closeDetail()
	}
	e.selected.Set(e.opened.Peek())
	e.hover.Set(-1)
	a.dragged.Set(nil)
	a.keptScroll = nil
	clear(a.abbrTried)
	a.swapped.Set(a.swapped.Peek() + 1)
	a.saved.Set(now)
	a.expireUndo()
	a.update()
	a.resortAll()
	a.tick()
	a.backfill()
}

// current has fn run only while the lists are those it was made for: a menu
// or a button made before the sync changed them may speak of another by now.
func (a *app) current(fn func()) func() {
	n := a.swapped.Peek()
	return func() {
		if n == a.swapped.Peek() {
			fn()
		}
	}
}

// showSync puts how the sync stands in the signal the views read.
func (a *app) showSync() {
	y := &a.sync
	if y.engine == nil {
		return
	}
	was := y.view.Peek()
	v := was
	v.Status, v.Step = y.engine.Status(), syncIdle
	if w := y.wish; w != nil {
		v.Step = syncAuthorizing
		if w.leave {
			v.Step = syncReading
		}
	}
	v.NeedsLeave = a.needsLeave(v.Status)
	v.Fetch, v.Restarted = y.fetch, y.restarted
	// Confirmed, and back before the sending: the account's list had changed.
	v.Again = y.confirmed && v.Status.Delete != nil && v.Status.Delete.Stage != syncer.DeleteSent
	if v.Status.Mode == syncer.On {
		y.err = nil
	}
	if !reflect.DeepEqual(was.Status.Ask, v.Status.Ask) {
		v.Ask++
	}
	if !reflect.DeepEqual(was.Status.Preview, v.Status.Preview) {
		v.Preview++
		y.previewOf = a.listing()
		// An error was of what was shown until now.
		y.err = nil
	}
	if !reflect.DeepEqual(was.Status.Delete, v.Status.Delete) {
		v.Delete++
	}
	v.Err = cmp.Or(y.err, v.Status.TakeFailed)
	if !reflect.DeepEqual(was, v) {
		y.view.Set(v)
		a.wake()
	}
	a.followSync()
}

// needsLeave is the one answer to whether the sign-in there is has to be made
// again before the account's list may be asked for.
func (a *app) needsLeave(s syncer.Status) bool {
	st := a.account.view.Peek().Status
	return st.State == account.SignedIn && (!st.Sync || s.Why == syncer.Unpermitted || s.Failed == syncer.Unpermitted)
}

// listing is what a preview was counted from.
func (a *app) listing() string {
	d := a.data.Data
	l := d.Watchlist(store.Kept{})
	var b strings.Builder
	for _, codes := range [][]string{l.Stocks, l.Top, {l.Sort, strconv.FormatBool(d.Untouched())}} {
		b.WriteString(strings.Join(codes, ",") + ";")
	}
	for _, g := range l.Groups {
		b.WriteString(strconv.Quote(g.Name) + strings.Join(g.Codes, ",") + ";")
	}
	return b.String()
}

// syncSoon has what is due dispatched once whatever is going on is over.
func (a *app) syncSoon() { a.syncIn(0) }

func (a *app) syncIn(d time.Duration) {
	y := &a.sync
	if y.engine == nil || y.stopped {
		return
	}
	y.stopTimer()
	n := y.timer
	y.stop = y.after(d, func() {
		if n == y.timer {
			a.syncDue()
		}
	})
}

// stopTimer has the timer that counted count no more.
func (y *syncing) stopTimer() {
	y.timer++
	if y.stop != nil {
		y.stop()
		y.stop = nil
	}
}

// syncDue is the one place a request is started.
func (a *app) syncDue() {
	y, u := &a.sync, &a.account
	// The sign-in is used by one at a time, and without leave nothing is asked
	// of the list, not even what the engine would ask of itself.
	if y.engine == nil || y.stopped || u.closed || y.cancel != nil || u.running > 0 || y.unread {
		return
	}
	if st := u.view.Peek().Status; st.State == account.SignedIn && !st.Sync {
		return
	}
	var job *syncer.Job
	var at time.Time
	n := y.timer
	a.engine(func(e *syncer.Engine) { job, at = e.Next(a.now()) })
	switch {
	case job != nil:
		a.syncRun(job)
	// Not over a sooner one asked for while showing what Next changed.
	case !at.IsZero() && n == y.timer:
		a.syncIn(max(at.Sub(a.now()), time.Second))
	}
}

// recorder keeps how the sign-in stood as a request returned.
type recorder struct {
	d      syncer.Doer
	status account.Status
}

func (r *recorder) Do(ctx context.Context, who string, turn uint64, req account.Request) (account.Response, account.Status, error) {
	res, status, err := r.d.Do(ctx, who, turn, req)
	r.status = status
	return res, status, err
}

func (a *app) syncRun(job *syncer.Job) {
	y, u := &a.sync, &a.account
	ctx, cancel := context.WithCancel(u.quitting)
	y.cancel = cancel
	d := &recorder{d: y.doer}
	// Quitting waits for it: it may be renewing the sign-in.
	u.work.Add(1)
	go func() {
		r := job.Run(ctx, d)
		cancel()
		u.work.Done()
		a.onMain(func() { a.syncDone(r, d.status) })
	}()
}

func (a *app) syncDone(r syncer.Result, status account.Status) {
	y := &a.sync
	y.cancel = nil
	if y.stopped || a.account.closed {
		return
	}
	// A renewal made for the request may have changed the sign-in or taken its
	// leave: what the user agreed to for it is given up before the answer is in.
	if w := y.wish; w != nil && w.leave && status.State != account.Unreadable && !w.bound(status) {
		a.dropWish()
	}
	a.engine(func(e *syncer.Engine) { e.Done(r, a.now()) })
	a.adopt(status)
	a.pursue()
	// A deletion read again for no one to see would hold up the sync.
	if d := y.view.Peek().Status.Delete; d != nil && d.Stage != syncer.DeleteSent && !y.deleteView {
		a.engine(func(e *syncer.Engine) { e.CancelDelete() })
	}
	queued := y.queued
	y.queued = nil
	for _, q := range queued {
		q.start()
	}
	a.syncSoon()
}

// adopt takes how a request found the sign-in, which is the latest there is as
// no action with the account runs beside one.
func (a *app) adopt(st account.Status) {
	y, u := &a.sync, &a.account
	if st.State == account.Unreadable {
		// Not yet a thing to show: it is read once more, a little later.
		y.unread = true
		n := u.last
		y.after(syncReread, func() {
			if y.stopped || u.closed || u.last != n || u.running > 0 {
				return
			}
			client := u.client
			a.runAccount(func(*accountView) {}, func() account.Status { return client.Load() })
		})
		return
	}
	v := u.view.Peek()
	was := v.Status
	// A sign-out asked for meanwhile has the last word.
	if v.Leaving || st.State == was.State && st.Account == was.Account && st.Turn == was.Turn && st.Grant == was.Grant &&
		st.Sync == was.Sync && st.Renewed.Equal(was.Renewed) && st.Retry.Equal(was.Retry) {
		return
	}
	if st.State == was.State && st.Failure == account.NoFailure {
		st.Failure = was.Failure
	}
	v.Status = st
	u.view.Set(v)
	a.wake()
	a.syncAccount(st)
}

// syncAccount tells the engine how the sign-in stands.
func (a *app) syncAccount(st account.Status) {
	// With leave gone, neither a wish that had it nor a preview still shown is to
	// be acted on. A wish still waiting for it is answered by syncAnswered.
	w, lost := a.sync.wish, st.State == account.SignedIn && !st.Sync
	if w != nil && w.leave && !w.bound(st) || w == nil && lost {
		a.dropWish()
	}
	a.engine(func(e *syncer.Engine) { e.Account(st, a.now()) })
}

// syncAnswered is an action with the account answered.
func (a *app) syncAnswered(n int, st account.Status) {
	y := &a.sync
	if y.engine == nil {
		return
	}
	y.unread = false
	if w := y.wish; w != nil && !w.leave {
		if n == w.action && st.State == account.SignedIn && st.Failure == account.NoFailure && st.Sync &&
			(w.account == "" || w.account == st.Account) {
			w.bind(st)
		} else {
			a.dropWish()
		}
	}
	a.syncAccount(st)
	a.pursue()
	a.syncSoon()
}

// pursue takes the wish to turn the sync on as far as it can go by now.
func (a *app) pursue() {
	y := &a.sync
	w := y.wish
	if w == nil || !w.leave {
		return
	}
	if !w.bound(a.account.view.Peek().Status) {
		a.dropWish()
		return
	}
	// end has the wish met or given up on, and why where that is all there is to
	// tell it by.
	end := func(err error) { y.wish, y.err = nil, err }
	s := y.engine.Status()
	switch {
	case s.Mode == syncer.On:
		end(nil)
	// Refused while it waited: the next yes signs in anew, and what was told
	// stays.
	case !w.asked && a.needsLeave(s):
		end(nil)
	case !w.asked:
		// Refused while a check is under way, and asked again after it.
		var err error
		a.engine(func(e *syncer.Engine) {
			if w.fetch {
				err = e.Fetch()
			} else {
				err = e.Preview()
			}
		})
		if w.asked = err == nil; !w.asked && !y.engine.Status().Asked {
			end(err)
		}
	case s.Asked:
	case s.Preview != nil:
		end(nil)
		// With nothing at the account there is nothing to confirm, but for one
		// who asked for its list and is yet to be told there is none. Once only.
		if s.Preview.Cloud == syncer.Never && !w.fetch {
			a.engine(func(e *syncer.Engine) { y.err = e.Enable(false, a.now()) })
		}
	case s.Failed != "":
		end(nil)
	default:
		end(errSyncLost)
	}
	a.showSync()
}

// dropWish gives up turning the sync on: nothing asked of the engine for it is
// shown or taken afterwards. A wish that was met is not dropped.
func (a *app) dropWish() {
	y := &a.sync
	y.wish, y.err = nil, nil
	a.engine((*syncer.Engine).Withdraw)
}

// syncSaved is told of every save of the data but the engine's own.
func (a *app) syncSaved() {
	y := &a.sync
	if y.engine == nil {
		return
	}
	a.engine(func(e *syncer.Engine) { e.Saved(a.now()) })
	// A preview counted from other lists is withdrawn and asked again.
	if y.view.Peek().Status.Preview != nil && a.listing() != y.previewOf {
		a.engine(func(e *syncer.Engine) { _ = e.Preview() })
	}
	a.syncSoon()
}

// syncReplacing is told before the data is replaced by a restore, its undo or
// an import.
func (a *app) syncReplacing() {
	a.voidSync()
	a.dropWish()
	a.engine(func(e *syncer.Engine) { e.Invalidate() })
	a.syncSoon()
}

// syncOpened is the main window coming up.
func (a *app) syncOpened() {
	a.engine(func(e *syncer.Engine) { e.Opened(a.now()) })
	a.syncSoon()
}

// stopSync has nothing more dispatched or taken in, on the way out.
func (a *app) stopSync() {
	a.sync.stopped = true
	a.sync.stopTimer()
}

// What follows is what the views may ask of the sync.

// syncAsk is one thing asked of the engine by the user.
func (a *app) syncAsk(call func(*syncer.Engine) error) error {
	if a.sync.engine == nil {
		return syncer.ErrNotNow
	}
	var err error
	a.engine(func(e *syncer.Engine) { err = call(e) })
	a.syncSoon()
	return err
}

// syncLeave is whether requests for the list may be asked for.
func (a *app) syncLeave() error {
	if y := &a.sync; y.engine != nil && a.needsLeave(y.engine.Status()) {
		return errSyncLeave
	}
	return nil
}

// beginSync is the user's yes, given having read what the sync does. fetch is
// the one of a computer with nothing of its own, asking for the account's list.
// The leave is got first where it is lacking.
func (a *app) beginSync(fetch bool) error {
	y, u := &a.sync, &a.account
	st := u.view.Peek().Status
	if y.engine == nil || u.closed || u.running > 0 || !a.data.Plain ||
		st.State != account.SignedIn && st.State != account.SignedOut {
		return syncer.ErrNotNow
	}
	// Nothing an earlier yes asked for serves this one.
	a.dropWish()
	w := &syncWish{fetch: fetch, account: st.Account}
	y.wish = w
	mode := y.engine.Status().Mode
	y.fetch, y.restarted = fetch, mode == syncer.Confirm || mode == syncer.Off || mode == syncer.Deleted
	if st.State == account.SignedIn && !a.needsLeave(y.engine.Status()) {
		w.bind(st)
		a.pursue()
		a.syncSoon()
		return nil
	}
	a.signInToSync()
	w.action = u.last
	a.showSync()
	return nil
}

// abandonSync gives up on turning the sync on.
func (a *app) abandonSync() {
	if w := a.sync.wish; w != nil && !w.leave {
		a.cancelSignIn()
	}
	a.dropWish()
}

// confirmSync turns the sync on by the preview numbered n. remake is the yes
// to saving a deleted list again.
func (a *app) confirmSync(n int, remake bool) error {
	if n != a.sync.view.Peek().Preview || a.sync.engine == nil {
		return syncer.ErrNotNow
	}
	// Met, not given up: what was shown stands to be enabled by.
	a.sync.wish = nil
	return a.syncAsk(func(e *syncer.Engine) error {
		a.sync.err = e.Enable(remake, a.now())
		return a.sync.err
	})
}

func (a *app) declineSync() error {
	a.voidSync()
	a.dropWish()
	return a.syncAsk((*syncer.Engine).Decline)
}

// disableSync turns the sync off. underway is that something sent may still be
// done.
func (a *app) disableSync() (underway bool, err error) {
	a.voidSync()
	a.dropWish()
	err = a.syncAsk(func(e *syncer.Engine) (err error) {
		underway, err = e.Disable()
		return err
	})
	return underway, err
}

// approveSync lets the large deletion numbered n be made, and refuseSync turns
// the sync off instead.
func (a *app) approveSync(n int) error {
	if n != a.sync.view.Peek().Ask {
		return syncer.ErrNotNow
	}
	return a.syncAsk(func(e *syncer.Engine) error { return e.Approve(a.now()) })
}

func (a *app) refuseSync(n int) error {
	if n != a.sync.view.Peek().Ask {
		return syncer.ErrNotNow
	}
	a.voidSync()
	return a.syncAsk((*syncer.Engine).Refuse)
}

// askSyncDelete reads what deleting the account's list would delete. The view
// of it is to call closeSyncDelete however it is closed.
func (a *app) askSyncDelete() error {
	if err := a.syncLeave(); err != nil {
		return err
	}
	err := a.syncAsk((*syncer.Engine).AskDelete)
	if err == nil {
		a.sync.deleteView, a.sync.confirmed = true, false
	}
	return err
}

func (a *app) closeSyncDelete() {
	a.sync.deleteView, a.sync.confirmed = false, false
	a.screen.deleteFail.Set(deleteFailure{})
	_ = a.syncAsk(func(e *syncer.Engine) error { e.CancelDelete(); return nil })
}

// confirmSyncDelete deletes what was shown under the number n.
func (a *app) confirmSyncDelete(n int) error {
	v := a.sync.view.Peek()
	if n != v.Delete {
		return syncer.ErrNotNow
	}
	// The button is dead before the deletion is tried.
	v.Delete++
	a.sync.view.Set(v)
	err := a.syncAsk(func(e *syncer.Engine) error {
		err := e.Delete(a.now())
		a.sync.confirmed = err == nil
		return err
	})
	if err == nil {
		a.voidSync()
	}
	return err
}

// verifySync asks whether a deletion of unknown outcome was made.
func (a *app) verifySync() error {
	if err := a.syncLeave(); err != nil {
		return err
	}
	return a.syncAsk((*syncer.Engine).Verify)
}

func (a *app) readKept(codes []string) error {
	return a.syncAsk(func(e *syncer.Engine) error { return e.Told(codes) })
}

func (a *app) resumeKept(code string) error {
	return a.syncAsk(func(e *syncer.Engine) error { return e.Resume(code, a.now()) })
}

// keptCode is whether code is one kept here alone.
func (a *app) keptCode(code string) bool {
	return a.sync.engine != nil && a.sync.engine.Kept(code)
}

// ownData reports whether path is the data file or the state of the sync of
// dir, or one kept beside them, there yet or not and under whatever name: none
// is to be written over by a file the user saves.
func ownData(dir, path string) bool {
	if path == "" {
		return false
	}
	ours := func(name string) bool {
		name = strings.ToLower(name)
		return strings.HasPrefix(name, "data.json") || strings.HasPrefix(name, "sync.json")
	}
	home, err := os.Stat(dir)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	// Through links, to where a write would land.
	for range 8 {
		if parent, err := os.Stat(filepath.Dir(path)); err == nil && os.SameFile(home, parent) && ours(filepath.Base(path)) {
			return true
		}
		to, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(path), to)
		}
		path = to
	}
	file, err := os.Stat(path)
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	return err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		other, err := os.Stat(filepath.Join(dir, e.Name()))
		return err == nil && ours(e.Name()) && os.SameFile(file, other)
	})
}

// protectedSave is protected for a file about to be written.
func (a *app) protectedSave(path string) bool {
	return a.protected(path) || ownData(a.data.Dir(), path)
}
