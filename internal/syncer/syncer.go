// Package syncer keeps the watchlist of this computer and the one of an account
// the same. An Engine is used from the main thread alone: it says what request
// is due, a Job makes it off that thread, and Done takes the answer. It starts
// no goroutine, sets no timer and saves no data of the app by itself.
//
// Nothing here relies on a write that failed being made later. What allows
// syncing on its own is three things agreeing: the state file, the sign-in and
// the data, and any one of them alone can take it back.
package syncer

import (
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/watch"
)

// Mode is what the user has chosen, and what became of it. Only On makes
// requests of its own.
type Mode string

const (
	Unasked  Mode = ""
	Declined Mode = "declined"
	Off      Mode = "off"
	Deleted  Mode = "deleted" // the account's list was deleted
	Confirm  Mode = "confirm" // stopped until the user has looked
	On       Mode = "on"
)

// Why is why things stand as they do, for the views to put in words.
type Why string

const (
	NoReason Why = ""
	// With Confirm.
	Restored      Why = "restored"   // the data is not the one synced
	SignedInAgain Why = "signed-in"  // the sign-in is not the one synced
	Missing       Why = "missing"    // the account no longer has a list it had; with Off too
	Uncertain     Why = "uncertain"  // no telling what came of a change
	Reopened      Why = "reopened"   // deleted elsewhere and then made again
	Changed       Why = "changed"    // not what the user saw as they turned the sync on
	Unpermitted   Why = "permission" // the sync is to be agreed to again
	// With Off.
	Deleting Why = "deleting" // a deletion was asked for and not answered
	Unsure   Why = "unsure"   // no telling whether it was done
	// The state file; nothing is sent.
	Damaged    Why = "damaged"
	Unreadable Why = "unreadable"
	NewerState Why = "newer-state"
	NotSaved   Why = "not-saved"
	// Nothing is changed on either side.
	RemoteNewer   Why = "remote-newer"
	RemoteInvalid Why = "remote-invalid"
	RemoteTooBig  Why = "remote-too-big"
	// Likewise: what is here, or it and the account's together, cannot be kept.
	LocalInvalid  Why = "local-invalid" // names or codes no list may have
	TooMany       Why = "too-many-codes"
	TooManyGroups Why = "too-many-groups"
	NameTooLong   Why = "name-too-long"
	TooBig        Why = "too-big"
	// The service would not take what was sent, which is not sent again.
	Rejected  Why = "rejected"
	OverLimit Why = "over-limit"
	// The last request.
	Failed  Why = "failed"
	Limited Why = "limited"
	Refused Why = "refused"
)

var (
	// ErrNotSaved is that what was asked for could not be recorded.
	ErrNotSaved = errors.New("syncer: state not saved")
	// ErrNotNow is that there is nothing to do this to, or another thing asked
	// for is still under way.
	ErrNotNow = errors.New("syncer: not now")
	// ErrSignInAgain is that the sign-in is too old to be synced with.
	ErrSignInAgain = errors.New("syncer: sign in again")
)

// Source is whose lists are over what the service keeps.
type Source string

const (
	OverHere     Source = "here"     // those of this computer alone
	OverTogether Source = "together" // only with the account's put to them
	OverAccount  Source = "account"  // those the account already has
)

// Outcome is what came of a Replace.
type Outcome int

const (
	Replaced Outcome = iota
	Busy             // not now: nothing was changed
	Unsaved          // not saved: the data is as it was
)

// Host is the app the Engine works for.
type Host interface {
	// Data is what is listed now. The Engine changes only a copy.
	Data() store.Data
	// Broken is that the data file is left as it is.
	Broken() bool
	// Ready is whether the lists may be changed: nothing is being dragged,
	// edited in a dialog or chosen, and all of it is saved.
	Ready() bool
	// Unsaved is that the data in memory is not yet what is on disk.
	Unsaved() bool
	// Replace puts what edit makes of the data in its place and saves it, or
	// leaves all as it was. It is not a restore: the Link stays.
	Replace(edit func(*store.Data)) Outcome
	// SetLink saves the data with that Link and nothing else changed, whether
	// Ready or not: store.Store.Swap does.
	SetLink(link string) error
}

const (
	batch    = 5 * time.Second
	opened   = 5 * time.Minute
	every    = 30 * time.Minute
	shortest = time.Minute
	asking   = 5 * time.Minute // a shown deletion may be confirmed for
	longest  = 30 * time.Minute
	refused  = time.Hour
	reads    = 3 // in a row, after a 412
)

// Engine is the sync of one data directory.
type Engine struct {
	dir  string
	host Host

	s state
	// owed is a state that could not be written: a record of what has happened,
	// or a more careful state. No request is made until it is written.
	owed *state
	bad  Why // the state file cannot be used

	account, grant string // signed in, "" for no one or no telling
	turn           uint64
	gen            int // what was asked under another is dropped

	flying *Job
	want   jobKind // a preview or a check of a deletion, asked for and not yet sent
	take   bool    // the preview asked for is to be taken where it can be
	resend bool    // the pending upload is to be sent again
	// sent is the upload this run has cleared to be sent, which is not weighed
	// again.
	sent string
	// del is the deletion the user is about. While it stands the sync makes no
	// request of its own.
	del *intent

	readAt, dirtyAt, lastRead time.Time
	// lapsed holds everything after a request found the sign-in to be another,
	// until the app has had time to say how it stands. It is of that sign-in.
	lapsed time.Time
	// By the account that asked: what one was told holds for it alone.
	wait    map[string]time.Time
	fails   map[string]int
	reread  int
	trouble Why
	// local is why the lists could not be put together or sent, and over whose
	// they are. They stand until worked out again.
	local Why
	over  Source
	// op is why the last thing the user asked for was not done. It is told apart
	// from how things stand, which it may leave as they were.
	op Why
	// rejected is the upload the service would not take, by account.
	rejected map[string]refusal
	stalls   int // reads in a row that did not take in what was seen
	applying bool

	preview *preview
	// takeFailed is why a list asked for was not taken as it came.
	takeFailed error
	ask, ok    *binding
}

// Open reads the state kept in dir, and settles nothing of it: that waits for
// the sign-in to be told.
func Open(dir string, host Host) *Engine {
	e := &Engine{dir: dir, host: host, wait: map[string]time.Time{}, fails: map[string]int{},
		rejected: map[string]refusal{}}
	e.s, e.bad = load(dir)
	// No request of an earlier run is still waiting to be made.
	if e.s.Why == Deleting {
		e.s.Why = Unsure
	}
	return e
}

// latest is the state as it is meant to be, written or not.
func (e *Engine) latest() state {
	if e.owed != nil {
		return e.owed.clone()
	}
	return e.s.clone()
}

// mine is latest, or nothing where that is another account's.
func (e *Engine) mine() state {
	s := e.latest()
	if e.account != "" && s.Account != "" && s.Account != e.account {
		return state{Version: version}
	}
	return s
}

// write puts next in the file, and changes nothing if that fails.
func (e *Engine) write(next state) bool {
	if e.owed == nil && next.equal(e.s) {
		return true
	}
	if save(e.dir, next) != nil {
		return false
	}
	e.s, e.owed = next, nil
	// Nothing is left in doubt.
	if e.op == Uncertain && next.Send == nil && next.Apply == nil {
		e.op = ""
	}
	return true
}

// must is write for what has happened already, and for turning more careful.
func (e *Engine) must(next state) bool {
	if e.write(next) {
		return true
	}
	e.owed = &next
	return false
}

// flush writes what is owed, if it still holds.
func (e *Engine) flush() bool {
	if e.owed == nil {
		return true
	}
	if e.owed.Mode == On && !e.check() {
		// Turned careful by the check, and written if it could be.
		return e.owed == nil
	}
	return e.write(*e.owed)
}

// check is the one answer to whether the sync may go on by itself: to make a
// request, to take one in or to record one. Where the sign-in or the data is
// known to be another than was synced, the sync is stopped for the user to
// look; where there is no telling, it only waits.
func (e *Engine) check() bool {
	s := e.latest()
	if s.Mode != On || e.account == "" || e.host.Broken() {
		return false
	}
	link := e.host.Data().Link
	why := NoReason
	switch {
	case s.Account != e.account || s.Grant == "" || s.Grant != e.grant:
		why = SignedInAgain
	case s.Link == "" || s.Link != link:
		why = Restored
	default:
		return true
	}
	// Of another account's state nothing is left.
	if s = e.mine(); s.Account != "" {
		s.leave(Confirm, why)
	}
	e.stop()
	e.must(s)
	return false
}

// refusal is an upload the service will not take however often it is sent.
type refusal struct {
	body string
	why  Why
}

// unask drops what the sync has in mind to send or to ask about, to be worked
// out anew.
func (e *Engine) unask() { e.resend, e.ask, e.ok = false, nil, nil }

// stop drops what the sync was doing on its own, and what it had to say of it.
// What the user has asked for stays, but is no longer taken without asking.
func (e *Engine) stop() {
	e.unask()
	e.take, e.sent = false, ""
	// What went wrong with it says nothing once it has stopped.
	e.trouble, e.local, e.over, e.stalls = "", "", "", 0
}

// turned drops all that was asked, shown or under way: the sign-in, the data or
// the user's choice is another now. A deletion not yet answered is recorded as
// what it may be.
func (e *Engine) turned() {
	if s := e.latest(); s.Why == Deleting && e.bad == "" {
		s.Why = NoReason
		if e.del != nil && e.del.Stage == DeleteSent && e.del.job != nil {
			s.Why = Unsure
		}
		e.must(s)
	}
	e.stop()
	e.gen++
	e.want, e.preview, e.takeFailed, e.del = jobNone, nil, nil, nil
	e.dirtyAt, e.reread = time.Time{}, 0
}

// Account takes how the sign-in stands, at start and at every change of it.
func (e *Engine) Account(st account.Status, now time.Time) {
	if st.State != account.SignedIn {
		if e.account != "" {
			e.turned()
			e.account, e.grant, e.turn, e.lapsed = "", "", 0, time.Time{}
		}
		return
	}
	if st.Account == e.account && st.Turn == e.turn && st.Grant == e.grant {
		return
	}
	e.turned()
	// A refusal was of the account and the consent it was made to.
	if st.Account != e.account || e.op == Unpermitted && st.Grant != e.grant {
		e.op = ""
	}
	e.lapsed = time.Time{}
	e.account, e.grant, e.turn, e.readAt = st.Account, st.Grant, st.Turn, now
	if e.bad != "" {
		return
	}
	if s := e.latest(); s.Account != "" && s.Account != st.Account {
		e.must(state{Version: version})
	}
	if s := e.latest(); s.Why == Unpermitted && s.Grant != st.Grant {
		s.Why, s.Grant = SignedInAgain, ""
		e.must(s)
	}
	e.check()
	e.recheck()
	// Not where this very sign-in has been refused.
	if e.latest().Why == Unsure && e.op != Unpermitted {
		e.want = jobVerify
	}
}

// SignOut is to be called before the credentials are cleared. It makes no
// difference to the signing out whether any of it could be written.
func (e *Engine) SignOut() {
	e.turned()
	e.account, e.grant, e.turn, e.lapsed = "", "", 0, time.Time{}
	if s := e.latest(); e.bad == "" && s.Account != "" {
		s.leave(Unasked, NoReason)
		e.must(s)
	}
	e.unlink()
}

// Invalidate is to be called before the data is replaced: by a restore, its
// undo, an import or the backup of a damaged file. Replacing it takes its Link,
// which alone stops the sync, so there is nothing to fail.
func (e *Engine) Invalidate() {
	e.turned()
	if e.bad != "" {
		return
	}
	live := func(s state) bool { return s.Mode == On }
	if s := e.latest(); live(s) || live(e.s) {
		s.leave(Confirm, Restored)
		e.must(s)
	}
}

// setLink is Host.SetLink, whose save is no change of the user's.
func (e *Engine) setLink(link string) error {
	e.applying = true
	defer func() { e.applying = false }()
	return e.host.SetLink(link)
}

// unlink takes the Link out of the data, and reports whether it is known to be
// out. Of data that cannot be read there is no knowing.
func (e *Engine) unlink() bool {
	if e.host.Broken() {
		return false
	}
	return e.host.Data().Link == "" || e.setLink("") == nil
}

// Saved is to be called after every save of the data, whatever made it.
func (e *Engine) Saved(now time.Time) {
	if e.applying || e.bad != "" || e.host.Broken() {
		return
	}
	// What is owed would not outlast this run, and the data now has changed: it
	// is not to be taken for synced after a restart.
	// With no telling who is signed in nothing was tried, and it only waits.
	if !e.flush() && (e.account != "" || e.owed.Mode != On) && e.unlink() && e.owed.Mode == On {
		s := e.latest()
		s.leave(Confirm, Uncertain)
		e.stop()
		e.must(s)
	}
	was := e.latest().Mode
	if was == On && e.account != "" && !e.check() {
		return
	}
	if e.latest().Apply == nil {
		s := e.latest()
		s.Kept = s.Kept.Listed(e.host.Data())
		s.prune()
		e.must(s)
	}
	if e.dirtyAt.IsZero() {
		e.dirtyAt = now.Add(batch)
	}
	// What could not be put together is put together anew.
	s := e.latest()
	if (e.local != "" || s.Start != nil && s.Start.Cloud == Present) && e.readAt.After(now.Add(batch)) {
		e.readAt = now.Add(batch)
	}
	e.local, e.over = "", ""
	e.recheck()
}

// outgoing is what is here as it would be sent.
func (e *Engine) outgoing(s state) (string, error) {
	b, err := watch.Encode(e.host.Data().Watchlist(s.Kept))
	return string(b), err
}

// recheck forgets a refusal once something else is to be sent, or nothing is
// and no upload is unanswered. Where there is
// no telling what is, it stands.
func (e *Engine) recheck() {
	r, ok := e.rejected[e.account]
	s := e.mine()
	if !ok || s.Mode != On || s.Apply != nil || e.host.Broken() || e.host.Unsaved() {
		return
	}
	if body, err := e.outgoing(s); err != nil || body != r.body || s.Send == nil && !e.differs(s) {
		delete(e.rejected, e.account)
	}
}

// Opened is to be called when the main window is opened.
func (e *Engine) Opened(now time.Time) {
	if now.Sub(e.lastRead) > opened {
		e.readAt = now
	}
}

// Status is all that is told of the sync.
type Status struct {
	Mode    Mode
	Why     Why
	Count   int       // of the codes the account has, as last agreed
	Unsent  bool      // a change here is yet to be taken
	Working bool      // a request is on its way
	Asked   bool      // a preview or a check the user asked for is yet to be answered
	Aligned time.Time // when both were last the same
	Based   bool      // both have been the same since turning it on
	Wait    time.Time // no request is made before this
	Ask     *Ask
	Kept    []string // kept here, deleted elsewhere, not yet read
	Preview *Preview
	// TakeFailed is the error of the Enable that Fetch made by itself, nil where
	// none was tried or it went through.
	TakeFailed error
	Delete     *DeleteAsk
	// Over is set where Why is that the lists hold too much.
	Over Source
	// Failed is why the last thing asked for was not done.
	Failed Why
}

// Ask is a deletion too large to be made without asking.
type Ask struct{ FromAccount, FromHere []string }

// CloudState is what the account has. The zero value says nothing, so that a
// state file lacking it is not taken to have seen none.
type CloudState string

const (
	Never   CloudState = "never"
	Present CloudState = "present"
	Gone    CloudState = "gone"
)

// Preview is what turning the sync on would do.
type Preview struct {
	Cloud                      CloudState
	Here, There, AfterTogether int
}

// DeleteStage is how far a deletion has come.
type DeleteStage string

const (
	DeleteQueued  DeleteStage = "queued"  // waits to be read
	DeleteReading DeleteStage = "reading" // being read
	DeleteShown   DeleteStage = "shown"   // to be confirmed
	DeleteSent    DeleteStage = "sent"    // confirmed
)

// DeleteAsk is a deletion under way. Cloud and Codes, what there is to delete,
// are set once it is shown. Cancel is whether CancelDelete still calls it off.
type DeleteAsk struct {
	Stage  DeleteStage
	Cancel bool
	Cloud  CloudState
	Codes  int
}

type intent struct {
	DeleteAsk
	etag  string
	until time.Time // when what was shown is withdrawn, by the wall clock
	job   *Job      // the request it waits for
}

type preview struct {
	Preview
	list                   *watch.List
	body, etag, generation string
}

// Status is how things stand. Of what could not be written, nothing is claimed.
func (e *Engine) Status() Status {
	s := e.mine()
	out := Status{Mode: s.Mode, Why: s.Why, Working: e.flying != nil, Asked: e.asked(), Aligned: s.Aligned, Wait: later(e.wait[e.account], e.lapsed),
		Failed: e.op}
	switch {
	case e.bad != "":
		out.Why = e.bad
	case e.owed != nil:
		out.Why = NotSaved
	case out.Why != "":
	case e.local != "":
		out.Why, out.Over = e.local, e.over
	case e.trouble != "":
		out.Why = e.trouble
	default:
		if r, ok := e.rejected[e.account]; ok && s.Mode == On && !e.host.Broken() && e.differs(s) {
			if body, err := e.outgoing(s); err == nil && body == r.body {
				out.Why = r.why
			}
		}
	}
	if l, err := watch.Decode([]byte(s.Base)); err == nil {
		out.Count, out.Based = len(codes(l)), true
	}
	out.Unsent = s.Mode == On && (e.owed != nil || s.Send != nil || s.Apply != nil || e.differs(s))
	if e.ask != nil {
		out.Ask = &Ask{slices.Clone(e.ask.cloud), slices.Clone(e.ask.here)}
	}
	for _, c := range s.Kept.Codes {
		if !slices.Contains(s.Told, c) && slices.Contains(e.s.Kept.Codes, c) {
			out.Kept = append(out.Kept, c)
		}
	}
	if e.preview != nil {
		p := e.preview.Preview
		out.Preview, out.TakeFailed = &p, e.takeFailed
	}
	if e.del != nil {
		d := e.del.DeleteAsk
		d.Cancel = d.Stage != DeleteSent
		out.Delete = &d
	}
	return out
}

// fresh is whether the lists here are a new install's, which is not sent where
// the account has nothing. A deleted list made again is sent whatever it is.
func fresh(s state, d store.Data) bool {
	return s.Start != nil && s.Start.Cloud != Gone && d.Untouched()
}

// differs is whether the lists here are to be sent.
func (e *Engine) differs(s state) bool {
	if e.host.Broken() {
		return false
	}
	d := e.host.Data()
	if fresh(s, d) {
		return false
	}
	body, err := e.outgoing(s)
	return err != nil || body != s.Base
}

// Kept reports whether code is still one kept here alone, to be asked again
// before it is deleted.
func (e *Engine) Kept(code string) bool { return slices.Contains(e.mine().Kept.Codes, code) }

// Told records that the user has read of these kept codes.
func (e *Engine) Told(codes []string) error {
	s := e.mine()
	for _, c := range codes {
		if slices.Contains(s.Kept.Codes, c) && !slices.Contains(s.Told, c) {
			s.Told = append(s.Told, c)
		}
	}
	return e.change(s)
}

// Resume has a kept code synced again, as one added here.
func (e *Engine) Resume(code string, now time.Time) error {
	s := e.mine()
	s.Kept.Codes = slices.DeleteFunc(s.Kept.Codes, func(c string) bool { return c == code })
	s.prune()
	if err := e.change(s); err != nil {
		return err
	}
	e.dirtyAt = now
	e.recheck()
	return nil
}

func (e *Engine) change(next state) error {
	if e.bad != "" || !e.flush() || !e.write(next) {
		return ErrNotSaved
	}
	return nil
}

// unfit records why what is here, or it and remote together, cannot be kept.
// Of several causes the one told is the account's, then this computer's.
func (e *Engine) unfit(err error, remote *watch.List, here watch.List) {
	e.local, e.over = LocalInvalid, ""
	if capacity(err) == "" {
		return
	}
	if remote != nil {
		if _, err := watch.Encode(*remote); capacity(err) != "" {
			e.local, e.over = capacity(err), OverAccount
			return
		}
	}
	if _, err := watch.Encode(here); capacity(err) != "" {
		e.local, e.over = capacity(err), OverHere
		return
	}
	e.local, e.over = capacity(err), OverTogether
}

// capacity is which of the service's limits err is, "" for none.
func capacity(err error) Why {
	for _, c := range []struct {
		err error
		why Why
	}{
		{watch.ErrTooMany, TooMany}, {watch.ErrTooManyGroups, TooManyGroups},
		{watch.ErrNameTooLong, NameTooLong}, {watch.ErrTooBig, TooBig},
	} {
		if errors.Is(err, c.err) {
			return c.why
		}
	}
	return ""
}

// newLink is a name no data has had.
func newLink() string { return rand.Text() }
