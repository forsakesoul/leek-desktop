// What is seen of the watchlist sync. The dialog on show follows from how the
// sync stands and what the user last asked, in followSync alone.
package app

import (
	"errors"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
)

// The dialogs of the sync, one at a time.
const (
	noSyncDialog = iota
	introDialog  // what turning it on does
	waitDialog   // the browser is waited for
	readDialog   // the account's list is being read
	previewDialog
	deleteDialog
	askDialog // a large deletion
)

// syncShown is the dialog on show. n numbers what it shows, so that another
// preview or question is another dialog.
type syncShown struct{ kind, n int }

// leaveWait is a deletion, or the check of one, waiting for leave to sync.
type leaveWait struct {
	action  int // the sign-in that is to bring it, 0 for none
	account string
	verify  bool
}

// syncOrigin is what something left on the screen belongs to: a sign-in, and a
// count of what has since made it void.
type syncOrigin struct {
	account, grant string
	turn           uint64
	epoch          int
}

// syncNotice is something asked for that was not done.
type syncNotice struct {
	from syncOrigin
	text say
	// retry is the fetch of the yes that may be given again, nil for none.
	retry *bool
}

// fetchedNotice is what came to an empty computer, not shown until read off.
type fetchedNotice struct {
	shown bool
	codes int // none where only empty groups came
}

// deleteFailure is why the deletion shown under the number n was not sent.
type deleteFailure struct {
	err error
	n   int
}

type syncScreen struct {
	shown *ui.Signal[syncShown]
	want  syncShown // what shown was last set to: a closing it does not say is the user's
	on    *ui.Signal[bool]
	howTo *ui.Signal[bool] // how to copy the reviews over
	// owner is whose all of this is. The views read it, to be made anew with it.
	owner *ui.Signal[syncOrigin]
	// note is said under the switch, and problem above the list too.
	note       *ui.Signal[say]
	problem    *ui.Signal[*syncNotice]
	deleteFail *ui.Signal[deleteFailure]
	fetched    *ui.Signal[fetchedNotice]
	mode       syncer.Mode // as last looked at
	// taking is that the account's list is taken, and not yet in place.
	taking bool

	held int // actions under way, after which alone the dialog is looked at
	// flow is that a yes of the user's is being carried out.
	flow, intro, deleting bool
	flowFrom              syncOrigin
	deleter               string // the account of the deletion on show
	leave                 leaveWait
	collapsed             int // the number of a large deletion put away
	login                 int // the sign-in asked from the account card
}

func newSyncScreen() syncScreen {
	return syncScreen{
		shown: ui.NewSignal(syncShown{}), on: ui.NewSignal(false), howTo: ui.NewSignal(false),
		owner: ui.NewSignal(syncOrigin{}), note: ui.NewSignalFunc(say(nil), nil),
		problem: ui.NewSignal[*syncNotice](nil), deleteFail: ui.NewSignal(deleteFailure{}),
		fetched: ui.NewSignal(fetchedNotice{}),
	}
}

// syncWords is whether anything is to be seen of the sync.
func (a *app) syncWords(l look.Look) bool { return a.sync.engine != nil && a.guided(l) }

func (a *app) showSyncDialog(d syncShown) {
	a.screen.want = d
	a.screen.shown.Set(d)
}

func (a *app) syncOrigin() syncOrigin {
	st := a.account.view.Peek().Status
	return syncOrigin{st.Account, st.Grant, st.Turn, a.screen.owner.Peek().epoch}
}

// owned has fn run only while what it was made for still stands.
func (a *app) owned(fn func()) func() {
	from := a.syncOrigin()
	return func() {
		if from == a.syncOrigin() {
			fn()
		}
	}
}

// clearSync takes away what is left on the screen of the sync.
func (a *app) clearSync() {
	y := &a.screen
	y.note.Set(nil)
	y.problem.Set(nil)
	y.deleteFail.Set(deleteFailure{})
	y.fetched.Set(fetchedNotice{})
	y.howTo.Set(false)
	y.intro, y.taking, y.collapsed = false, false, 0
	// A question put from the sync's banner goes with it.
	if e := &a.edit; e.syncAsked {
		e.syncAsked = false
		e.asking.Set(false)
	}
}

// expireSync makes what was shown or offered so far act no more.
func (a *app) expireSync() {
	a.clearSync()
	from := a.syncOrigin()
	from.epoch++
	a.screen.owner.Set(from)
}

// voidSync is for what the user or a replacing of the data has made of no
// account: nothing shown or waited for before it may be acted on.
func (a *app) voidSync() {
	y := &a.screen
	y.leave, y.login = leaveWait{}, 0
	a.expireSync()
}

// followMode drops what was left by a sync that has since stopped, or whose
// list is now known to be deleted: what that brings is said after. A yes being
// carried out stands, and a deletion waiting for leave too while there is
// something left to delete.
func (a *app) followMode(mode syncer.Mode) {
	y := &a.screen
	was := y.mode
	y.mode = mode
	if was == mode || was != syncer.On && mode != syncer.Deleted {
		return
	}
	if mode == syncer.Deleted {
		y.leave = leaveWait{}
	}
	a.expireSync()
	y.flowFrom.epoch = y.owner.Peek().epoch
}

// complain says that something asked for was not done.
func (a *app) complain(text say) {
	a.screen.problem.Set(&syncNotice{from: a.syncOrigin(), text: text})
}

// failed is complain of the error of an action.
func (a *app) failed(err error) {
	a.complain(func(l look.Look) string { return l.SyncError(err) })
}

// retrySync gives again the yes that n tells of, for the same sign-in and data.
func (a *app) retrySync(n *syncNotice) {
	if n.retry != nil && n.from == a.syncOrigin() {
		a.startSyncFlow(*n.retry)
	}
}

// syncDo is an action of the user's: the dialog is looked at once it is over.
func (a *app) syncDo(act func()) {
	y := &a.screen
	y.held++
	act()
	y.held--
	a.followSync()
	a.wake()
}

func (a *app) followSync() {
	y := &a.screen
	if a.sync.engine == nil {
		return
	}
	// Another sign-in has nothing to do with what was left by the last.
	if from := a.syncOrigin(); from != y.owner.Peek() {
		a.clearSync()
		y.owner.Set(from)
	}
	// Also with an action under way: it says what it has to after the engine has
	// answered.
	a.followMode(a.sync.view.Peek().Status.Mode)
	if y.held > 0 {
		return
	}
	v, st := a.sync.view.Peek(), a.account.view.Peek().Status
	y.on.Set(v.Status.Mode == syncer.On)
	if !a.data.Plain {
		a.showSyncDialog(syncShown{})
		return
	}
	// A yes that has since been carried out is no longer to be given again.
	if p := y.problem.Peek(); p != nil && p.retry != nil && v.Status.Mode == syncer.On {
		y.problem.Set(nil)
	}
	if y.flow {
		if y.flowFrom.account == "" {
			y.flowFrom.account = st.Account
		}
		a.followFlow(v, st)
	}
	// The lists may be put in place only once they are left alone.
	switch {
	case v.Status.Mode != syncer.On:
		y.taking = false
	case y.taking && v.Status.Based:
		y.taking = false
		y.fetched.Set(fetchedNotice{true, v.Status.Count})
	}
	var want syncShown
	if y.deleting {
		// Deleted, or no longer this account's to look at.
		if st.State != account.SignedIn || st.Account != y.deleter || v.Status.Delete == nil && v.Status.Mode == syncer.Deleted {
			y.deleting = false
			if st.State == account.SignedIn && st.Account != y.deleter {
				a.complain(look.Look.Withdrawn)
			}
			a.closeSyncDelete()
			return // which looks again
		}
	}
	switch {
	case y.deleting:
		want.kind = deleteDialog
	case y.leave.action != 0:
		want.kind = waitDialog
	case y.flow && v.Step == syncAuthorizing:
		want.kind = waitDialog
	case y.flow && (v.Step == syncReading || v.Status.Preview == nil):
		want.kind = readDialog
	case y.flow:
		want = syncShown{previewDialog, v.Preview}
	case v.Status.Ask != nil && y.collapsed != v.Ask && (y.want.kind == askDialog || !a.busy()):
		want = syncShown{askDialog, v.Ask}
	case y.intro && v.Status.Mode != syncer.On:
		want.kind = introDialog
	default:
		y.intro = false
	}
	a.showSyncDialog(want)
}

// followFlow ends the flow once there is nothing more for it to show.
func (a *app) followFlow(v syncView, st account.Status) {
	y := &a.screen
	p := v.Status.Preview
	same := y.flowFrom.account == st.Account && y.flowFrom.epoch == y.owner.Peek().epoch
	switch {
	case v.Step != syncIdle:
	case v.Status.Mode == syncer.On:
		y.flow = false
		// Taken without asking: nothing here could be lost by it.
		y.taking = v.Fetch && same
	case p != nil && (p.Cloud != syncer.Never || v.Fetch), v.Status.Asked:
	default:
		y.flow = false
		if !same {
			// Said, but not to be given again: it was a yes about another account or
			// other data.
			if st.State == account.SignedIn {
				a.complain(look.Look.Withdrawn)
			}
			return
		}
		why := a.syncFailure(v)
		// Withdrawn with nothing to say why: it is not to vanish without a word.
		if why == nil && st.State == account.SignedIn && st.Sync && y.want.kind != noSyncDialog {
			why = look.Look.PreviewLost
		}
		if why != nil {
			fetch := v.Fetch
			y.problem.Set(&syncNotice{from: a.syncOrigin(), text: why, retry: &fetch})
		}
	}
}

// syncFailure is why what was agreed to was not done, nil for nothing known.
func (a *app) syncFailure(v syncView) say {
	switch {
	case errors.Is(v.Err, errSyncLost):
		return look.Look.PreviewLost
	case v.Err != nil:
		err := v.Err
		return func(l look.Look) string { return l.EnableError(err) }
	case v.Status.Failed != syncer.NoReason:
		// As it stood when it failed, not as it stands when read.
		st, was, now := a.account.view.Peek().Status, v.Status, a.now()
		return func(l look.Look) string { return l.SyncRow(st, was, now).Note }
	}
	return nil
}

// syncSignedIn is the answer of the sign-in numbered n, the engine told.
func (a *app) syncSignedIn(n int, st account.Status) {
	y := &a.screen
	if a.sync.engine == nil {
		return
	}
	ok := st.State == account.SignedIn && st.Failure == account.NoFailure
	if w := y.leave; w.action != 0 {
		y.leave = leaveWait{}
		if n == w.action && ok && st.Sync && st.Account == w.account {
			a.askDeletion(w.verify)
			return
		}
	}
	// Signing in is not agreeing to sync: it is asked, once.
	if n == y.login && ok && a.sync.wish == nil && a.data.Plain && a.sync.view.Peek().Status.Mode == syncer.Unasked {
		y.intro = true
	}
	a.followSync()
}

// userSignIn is the sign-in of the account card. It asks leave to sync along
// the way, to go to the browser once.
func (a *app) userSignIn() {
	a.syncDo(func() {
		was := a.account.last
		a.signInToSync()
		if a.account.last != was {
			a.screen.login = a.account.last
		} else if a.data.Plain {
			a.failed(syncer.ErrNotNow)
		}
	})
}

// startSyncFlow is the user's yes to the sync.
func (a *app) startSyncFlow(fetch bool) {
	a.syncDo(func() {
		y := &a.screen
		y.note.Set(nil)
		y.problem.Set(nil)
		y.intro, y.flow = false, true
		y.flowFrom = a.syncOrigin()
		if err := a.beginSync(fetch); err != nil {
			y.flow = false
			y.problem.Set(&syncNotice{from: a.syncOrigin(), text: func(l look.Look) string { return l.EnableError(err) }, retry: &fetch})
		}
	})
}

// switchSync is the switch of the settings turned.
func (a *app) switchSync(on bool) {
	a.syncDo(func() {
		y := &a.screen
		y.note.Set(nil)
		y.problem.Set(nil)
		if on {
			// What was agreed to before is confirmed by the preview itself.
			if st := a.sync.view.Peek().Status; st.Mode == syncer.Confirm && st.Why != syncer.Damaged {
				a.startSyncFlow(false)
			} else {
				y.intro = true
			}
			return
		}
		y.flow, y.intro = false, false
		switch underway, err := a.disableSync(); {
		case err != nil:
			a.disableFailed(err)
		case underway:
			y.note.Set(look.Look.Underway)
		}
	})
}

// disableFailed is of a sync that was to be turned off, by the switch or by
// refusing a large deletion.
func (a *app) disableFailed(err error) {
	if errors.Is(err, syncer.ErrNotSaved) {
		a.complain(look.Look.DisableUnsaved)
		return
	}
	a.failed(err)
}

// consent is the button of a sign-in lacking leave to sync. Where the sync was
// not agreed to on this computer, what it does is said first.
func (a *app) consent() {
	a.syncDo(func() {
		if st := a.sync.view.Peek().Status; st.Mode == syncer.On || st.Mode == syncer.Confirm && st.Why != syncer.Damaged {
			a.startSyncFlow(false)
		} else {
			a.screen.intro = true
		}
	})
}

// confirmDeletion is the yes to the deletion numbered n. Where it could not be
// recorded the dialog stays and says so.
func (a *app) confirmDeletion(n int) {
	a.syncDo(func() {
		if n != a.sync.view.Peek().Delete {
			return // what was shown is no longer there
		}
		a.screen.deleteFail.Set(deleteFailure{})
		if err := a.confirmSyncDelete(n); err != nil {
			a.screen.deleteFail.Set(deleteFailure{err, a.sync.view.Peek().Delete})
		}
	})
}

// answerDeletion is the yes or no to the large deletion numbered n.
func (a *app) answerDeletion(n int, approve bool) {
	a.syncDo(func() {
		if n != a.sync.view.Peek().Ask {
			return
		}
		if approve {
			if err := a.approveSync(n); err != nil {
				a.failed(err)
			}
		} else if err := a.refuseSync(n); err != nil {
			a.disableFailed(err)
		}
	})
}

// decline is the user's no to the offer.
func (a *app) decline() {
	a.syncDo(func() {
		if err := a.declineSync(); err != nil {
			a.failed(err)
		}
	})
}

// askDeletion opens the deletion of the account's list, or checks one whose
// outcome is unknown. Where leave is lacking it is got first, and this is done
// again.
func (a *app) askDeletion(verify bool) {
	a.syncDo(func() {
		y := &a.screen
		y.note.Set(nil)
		y.problem.Set(nil)
		y.deleteFail.Set(deleteFailure{})
		call := a.askSyncDelete
		if verify {
			call = a.verifySync
		}
		who := a.account.view.Peek().Status.Account
		switch err := call(); {
		case errors.Is(err, errSyncLeave):
			was := a.account.last
			a.signInToSync()
			if a.account.last != was {
				y.leave = leaveWait{a.account.last, who, verify}
			} else {
				a.failed(syncer.ErrNotNow)
			}
		case err != nil:
			a.failed(err)
		case !verify:
			y.deleting, y.deleter = true, who
		}
	})
}

// syncDismissed is a dialog closed by the user, by Esc, a press outside or its
// button.
func (a *app) syncDismissed(d syncShown) {
	a.syncDo(func() {
		y := &a.screen
		y.want = syncShown{}
		y.shown.Set(syncShown{})
		switch d.kind {
		case introDialog:
			y.intro = false
		case waitDialog:
			if y.leave.action != 0 {
				y.leave = leaveWait{}
				a.cancelSignIn()
				return
			}
			y.flow = false
			a.abandonSync()
		case readDialog:
			y.flow = false
			a.abandonSync()
		case previewDialog:
			y.flow = false
			a.dropWish()
		case deleteDialog:
			y.deleting = false
			a.closeSyncDelete()
		case askDialog:
			y.collapsed = d.n // not a refusal
		}
	})
}

// closeSyncScreen puts away all there is to see of the sync, as it is veiled.
func (a *app) closeSyncScreen() {
	a.syncDo(func() {
		y := &a.screen
		y.flow, y.deleting = false, false
		a.voidSync()
		a.dropWish()
		a.closeSyncDelete()
		a.showSyncDialog(syncShown{})
	})
}

// syncWindowClosed gives up what only the window could show through. A yes
// being carried out stands, to be seen when the window is back.
func (a *app) syncWindowClosed() {
	a.syncDo(func() {
		y := &a.screen
		y.deleting = false
		a.voidSync()
		y.flowFrom.epoch = y.owner.Peek().epoch // the yes being carried out stands
		a.closeSyncDelete()
	})
}

// syncWatch follows the closings the sync is to hear of. It is called once a
// window, not in what is made anew with the look.
func (a *app) syncWatch() {
	y := &a.screen
	ui.Watch(y.shown.Get, func(now, _ syncShown) {
		if now == (syncShown{}) && y.want != (syncShown{}) {
			a.syncDismissed(y.want)
		}
	})
	// The deletion is asked from the settings, and goes with them.
	ui.Watch(a.edit.settings.Get, func(open, _ bool) {
		if !open && (y.deleting || y.leave.action != 0) {
			shown := syncShown{kind: deleteDialog}
			if y.leave.action != 0 {
				shown.kind = waitDialog
			}
			a.syncDismissed(shown)
		}
	})
}

// syncRows are under the account card in the settings.
func (a *app) syncRows(l look.Look) {
	y := &a.screen
	ui.Dynamic(func() {
		v, view := a.account.view.Get(), a.sync.view.Get()
		note, problem := y.note.Get(), y.problem.Get()
		y.owner.Get()
		if !a.syncWords(l) {
			return
		}
		now := a.now()
		card := l.SyncCard(v.Status, v.Read, v.Waiting, v.Asked, view.Status, now)
		line := func(title string, notes []string, controls func()) {
			ui.Row().Style(across, s.Gap(8), s.Justify(s.SpaceBetween), s.Shrink(0)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(title)
					// Not what the card or the line above has said.
					said := []string{"", card.Note}
					for _, n := range notes {
						if !slices.Contains(said, n) {
							ui.Text(n).Style(muted)
							said = append(said, n)
						}
					}
				})
				controls()
			})
		}
		if row := l.SyncRow(v.Status, view.Status, now); row.Shown {
			notes := []string{row.Hint, row.Note}
			var failure say
			if problem != nil {
				failure = problem.text
			}
			for _, more := range []say{failure, note} {
				if more != nil {
					notes = append(notes, more(l))
				}
			}
			line(row.Title, notes, func() {
				if view.NeedsLeave {
					ui.Button(l.ConsentButton()).Key("sync-consent").Disabled(row.Disabled || v.Waiting).
						OnClick(a.owned(a.consent)).Style(small)
				}
				if row.Button != "" {
					ui.Button(row.Button).Key("sync-look").OnClick(a.owned(func() {
						a.syncDo(func() { y.collapsed = 0 })
					})).Style(small)
				}
				from := a.syncOrigin()
				ui.Switch(y.on, "").Label(row.Title).Key("sync-switch").Disabled(row.Disabled).
					OnChange(func() {
						if from != a.syncOrigin() {
							a.followSync() // which puts the switch back
							return
						}
						a.switchSync(y.on.Peek())
					})
			})
		}
		if cloud := l.CloudRow(v.Status, view.Status, now); cloud.Shown {
			line(cloud.Title, []string{cloud.Note}, func() {
				if view.Status.Why == syncer.Unsure {
					ui.Button(l.VerifyButton()).Key("sync-verify").OnClick(a.owned(func() { a.askDeletion(true) })).Style(small)
				}
				ui.Button(cloud.Button).Key("sync-delete").OnClick(a.owned(func() { a.askDeletion(false) })).Style(small)
			})
		}
	})
	ui.Dynamic(func() {
		signedIn := a.account.view.Get().Status.State == account.SignedIn
		ui.Text(l.SyncFootnote(signedIn)).Style(muted, s.Shrink(0))
	})
}

// settingsEntry is the way to the settings at the foot of the sidebar, with a
// word on the sync beside it.
func (a *app) settingsEntry(l look.Look) {
	w := l.Words()
	b := ui.ButtonBase().Key("settings").Label(w.Settings).Style(across, s.Width(s.Fill), s.Gap(5), s.Padding(5, 8), s.Radius(6), s.Hover(s.Background(colorSel)))
	b.Children(func() {
		ui.Text(w.Settings).Style(s.Grow(1), muted)
		ui.Dynamic(func() {
			v, view := a.account.view.Get(), a.sync.view.Get()
			if !a.syncWords(l) {
				return
			}
			short := l.SyncShort(v.Status, view.Status)
			if short == "" {
				return
			}
			ui.Row().Style(across, s.Gap(4)).Children(func() {
				// The word says it; the dot only marks that all is well.
				if l.SyncCard(v.Status, v.Read, v.Waiting, false, view.Status, a.now()).Green {
					ui.Box().Style(s.Width(6), s.Height(6), s.Shrink(0), s.Radius(3), s.Background(signedInColor(a.saved.Get().Tones)))
				}
				ui.Text(short).Style(muted)
			})
		})
	})
	b.OnClick(a.openSettings)
}

// banner is a notice above the list, as the other ones there.
func banner(title, note string, buttons func()) {
	ui.Row().Style(across, s.Gap(8), s.Padding(6, 16), s.Background(colorSel)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(title)
			if note != "" {
				ui.Text(note).Style(muted)
			}
		})
		buttons()
	})
}

func (a *app) syncBanners(l look.Look) {
	y := &a.screen
	ui.Dynamic(func() {
		problem, got := y.problem.Get(), y.fetched.Get()
		view := a.sync.view.Get()
		y.owner.Get()
		if !a.syncWords(l) {
			return
		}
		if problem != nil {
			if text := problem.text(l); text != "" {
				banner(text, "", func() {
					if problem.retry != nil {
						ui.Button(l.RetryNow()).Key("sync-retry").OnClick(func() { a.retrySync(problem) }).Style(small)
					}
					ui.Button(l.GotIt()).Key("sync-dismiss").OnClick(a.owned(func() { y.problem.Set(nil) })).Style(small)
				})
			}
		}
		if got.shown {
			b := l.FetchedBanner(got.codes)
			banner(b.Title, b.Note, func() {
				ui.Button(b.OK).Key("sync-fetched").OnClick(a.owned(func() { y.fetched.Set(fetchedNotice{}) })).Style(small)
			})
		}
		a.keptBanner(l, view.Status.Kept)
	})
}

// keptBanner is of the codes deleted elsewhere and held here.
func (a *app) keptBanner(l look.Look, kept []string) {
	if len(kept) == 0 {
		return
	}
	codes := slices.Clone(kept)
	data, prices := a.saved.Get(), a.prices.Peek()
	names := make([]string, len(codes))
	for i, code := range codes {
		names[i] = l.Title(quoteOf(prices, code), data.Aliases[code])
	}
	b := l.KeptBanner(names)
	read := a.owned(func() {
		a.syncDo(func() {
			if err := a.readKept(codes); err != nil {
				a.failed(err)
			}
		})
	})
	banner(b.Title, b.Note, func() {
		// Through the removal there is, which asks.
		ui.Button(b.Other).Key("sync-kept-remove").OnClick(a.current(a.owned(func() { a.removeKept(codes, read) }))).Style(small)
		ui.Button(b.OK).Key("sync-kept").OnClick(read).Style(small)
	})
}

func (a *app) removeKept(codes []string, then func()) {
	if len(codes) == 1 {
		a.removeThen("all", codes[0], then)
		a.bindQuestion()
		return
	}
	a.ask(func(l look.Look) string { return l.AskRemoveKept(len(codes)) }, func() {
		if a.change(func(d *store.Data) error {
			for _, code := range codes {
				if err := removeFrom(d, "all", code); err != nil {
					return err
				}
			}
			return nil
		}) {
			then()
		}
	})
	a.bindQuestion()
}

// bindQuestion ties the question just put to what stands now: its yes writes
// nothing once that is gone.
func (a *app) bindQuestion() {
	a.edit.confirm = a.owned(a.edit.confirm)
	a.edit.syncAsked = true
}

// emptyEntry offers the account's list to a computer that has none, and
// reports whether it did.
func (a *app) emptyEntry(l look.Look) bool {
	v, view, data := a.account.view.Get(), a.sync.view.Get(), a.layout.Get()
	if !a.syncWords(l) || len(data.Codes()) > 0 || !v.Read {
		return false
	}
	a.screen.owner.Get()
	st := view.Status
	signedIn := v.Status.State == account.SignedIn
	switch {
	case signedIn && st.Mode != syncer.On && st.Mode != syncer.Deleted && st.Why != syncer.Damaged && st.Why != syncer.Unreadable && st.Why != syncer.NewerState:
	case v.Status.State == account.SignedOut:
	default:
		return false
	}
	e := l.EmptyEntry(signedIn)
	ui.Column().Style(s.Padding(18), s.Gap(10)).Children(func() {
		ui.Text(l.Words().NoneYet).Style(muted)
		ui.Column().Style(s.Gap(6), s.Padding(12), s.Radius(9), s.BorderWidth(1), s.BorderColor(colorLine)).Children(func() {
			ui.Text(e.Title).Style(s.FontWeight(s.Medium))
			ui.Text(e.Note).Style(muted)
			ui.Row().Children(func() {
				ui.PrimaryButton(e.Button).Key("sync-fetch").Disabled(v.Waiting).OnClick(a.owned(func() { a.startSyncFlow(true) })).Style(small)
			})
		})
	})
	return true
}

// noReview is the list of reviews of a computer that has none.
func (a *app) noReview(l look.Look) {
	e := l.ReviewEmpty(a.reviews.root)
	ui.Column().Style(s.Padding(18), s.Gap(8)).Children(func() {
		ui.Text(e.Title).Style(s.FontWeight(s.Medium))
		ui.Text(e.Note).Style(muted)
		ui.Row().Children(func() {
			ui.Button(e.Button).Key("review-first").OnClick(a.newReview).Style(small)
		})
		ui.Text(e.Question).Style(s.FontWeight(s.Medium), s.Padding(8, 0, 0))
		ui.Text(e.Explain).Style(muted)
		ui.Row().Children(func() {
			ui.Button(e.HowLabel).Key("review-how").OnClick(func() { a.screen.howTo.Set(true) }).Style(small)
		})
	})
}

func list(title string, items []string) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Text(title).Style(s.FontWeight(s.Medium))
		for _, item := range items {
			ui.Text(item).Style(muted)
		}
	})
}

// syncDialogBody is a dialog of the sync between its edges. ok is nil for none.
func syncDialogBody(d look.Dialog, cancel, ok func()) {
	ui.Text(d.Title).Style(s.FontWeight(s.Semibold))
	ui.Column().Style(s.Gap(8), s.Shrink(0)).Children(func() {
		for _, line := range d.Lines {
			ui.Text(line)
		}
		// What goes and what stays, side by side.
		if len(d.Synced) > 0 {
			ui.Row().Style(s.Gap(16), s.Align(s.Start)).Children(func() {
				list(d.SyncedTitle, d.Synced)
				list(d.LocalTitle, d.Local)
			})
		}
		if d.Warn != "" {
			ui.Spans([]ui.Span{{Text: d.Warn, Style: s.FontWeight(s.Semibold)}, {Text: d.Rest}})
		}
		if d.Footnote != "" {
			ui.Text(d.Footnote).Style(muted)
		}
	})
	ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
		if d.Cancel != "" {
			ui.Button(d.Cancel).Key("sync-cancel").OnClick(cancel)
		}
		if d.OK != "" && ok != nil {
			button := ui.PrimaryButton[string]
			// Not the theme's red, which is the color of a rise.
			if d.Danger {
				button = ui.Button[string]
			}
			button(d.OK).Key("sync-ok").OnClick(ok)
		}
	})
}

func (a *app) syncDialogs(l look.Look) {
	y := &a.screen
	ui.DialogFor(y.shown, func(d syncShown, panel ui.Element) {
		if !a.syncWords(l) {
			return
		}
		panel.Style(s.Width(380), s.Gap(12))
		dismiss := func() { a.syncDismissed(d) }
		ui.Dynamic(func() {
			view := a.sync.view.Get()
			v := a.account.view.Get()
			y.owner.Get()
			st := view.Status
			switch d.kind {
			case introDialog:
				box := l.EnableDialog(len(a.data.Codes()), a.data.Data.Untouched())
				panel.Label(box.Title)
				syncDialogBody(box, a.owned(func() {
					a.syncDismissed(d)
					a.decline()
				}), a.owned(func() { a.startSyncFlow(false) }))
			case waitDialog:
				box := l.ConsentDialog(v.Status.State == account.SignedIn)
				panel.Label(box.Title)
				syncDialogBody(box, dismiss, nil)
			case readDialog:
				box := l.ReadingDialog()
				panel.Label(box.Title)
				syncDialogBody(box, dismiss, nil)
			case previewDialog:
				if st.Preview == nil {
					return
				}
				box := l.PreviewDialog(*st.Preview, look.Asking{Restarted: view.Restarted, Untouched: a.data.Data.Untouched(), Fetching: view.Fetch})
				// A list asked for that could not be taken as it came: by hand now.
				if view.Err != nil {
					if why := l.EnableError(view.Err); why != "" {
						box.Lines = append(box.Lines, why)
					}
				}
				panel.Label(box.Title)
				remake := st.Preview.Cloud == syncer.Gone
				syncDialogBody(box, a.owned(func() {
					a.syncDismissed(d)
					a.decline()
				}), a.owned(func() { a.confirmPreview(d.n, remake) }))
			case deleteDialog:
				var box look.Dialog
				if st.Delete != nil {
					box = l.DeleteDialog(*st.Delete, view.Again, st.Wait, a.now())
					if st.Why == syncer.NotSaved {
						box.Lines = append(box.Lines, l.SyncRow(v.Status, st, a.now()).Note)
					}
				} else {
					box = l.DeleteEnded(v.Status, st, a.now())
				}
				n := view.Delete
				if f := y.deleteFail.Get(); f.err != nil && f.n == n {
					box.Lines = append(box.Lines, l.DeleteFailed(f.err))
				}
				panel.Label(box.Title)
				syncDialogBody(box, dismiss, a.owned(func() { a.confirmDeletion(n) }))
			case askDialog:
				if st.Ask == nil {
					return
				}
				box := l.AskDialog(*st.Ask)
				panel.Label(box.Title)
				// Esc only puts it away; this button turns the sync off.
				syncDialogBody(box, a.owned(func() {
					a.syncDismissed(d)
					a.answerDeletion(d.n, false)
				}), a.owned(func() {
					a.syncDismissed(d)
					a.answerDeletion(d.n, true)
				}))
			}
		})
	})
	ui.Dialog(y.howTo, func(panel ui.Element) {
		e := l.ReviewEmpty(a.reviews.root)
		panel.Label(e.HowTitle).Style(s.Width(380), s.Gap(10))
		ui.Text(e.HowTitle).Style(s.FontWeight(s.Semibold))
		for i, step := range e.How {
			ui.Text(strconv.Itoa(i+1) + ". " + step)
		}
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Button(l.ReviewWords().OK).Key("how-ok").OnClick(func() { y.howTo.Set(false) })
		})
	})
}

// confirmPreview is the yes to the preview numbered n. The dialog is closed
// first, and a failure is said under the switch and above the list.
func (a *app) confirmPreview(n int, remake bool) {
	a.syncDo(func() {
		y := &a.screen
		if n != a.sync.view.Peek().Preview {
			return // what was shown is no longer there
		}
		y.flow = false
		a.showSyncDialog(syncShown{})
		fetch := a.sync.view.Peek().Fetch
		if err := a.confirmSync(n, remake); err != nil {
			y.problem.Set(&syncNotice{from: a.syncOrigin(), text: func(l look.Look) string { return l.EnableError(err) }, retry: &fetch})
		}
	})
}
