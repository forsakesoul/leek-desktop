package app

import (
	"errors"
	"net/http"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

// bare is a computer with nothing of its own, signed in with leave, whose
// account has a list.
func bare(t *testing.T) *synced {
	t.Helper()
	c := newSynced(t)
	c.data.Stocks, c.data.FundGroups, c.data.MenuBar = []string{}, []store.Group{}, ""
	c.write()
	c.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh600000"} })
	c.signedIn(true)
	c.run()
	return c
}

// notTaken is that a wish given up left no trace: not on, nothing put in place
// and nothing to confirm.
func (c *synced) notTaken(name string, codes []string, link string) {
	c.t.Helper()
	if s := c.status(); s.Mode == syncer.On || s.Preview != nil || c.sync.wish != nil ||
		c.data.Link != link && c.data.Link != "" || !slices.Equal(c.data.Codes(), codes) {
		c.t.Error(name, c.cloud.asked, s, c.data.Codes())
	}
}

// asksAfresh is that a yes given after one was lost is served as any other,
// where the sign-in can still give one.
func (c *synced) asksAfresh(name string) {
	c.t.Helper()
	v := c.account.view.Peek()
	if st := v.Status; v.Leaving || st.State != account.SignedIn || !st.Sync || st.Account != syncMark {
		return
	}
	c.data.Plain = true
	c.clock = c.clock.Add(time.Hour)
	if err := c.beginSync(false); err != nil {
		c.t.Error(name, err)
		return
	}
	c.run()
	if v := c.sync.view.Peek(); v.Step != syncIdle || v.Status.Preview == nil || v.Err != nil {
		c.t.Errorf("%s, asked again: %+v %v", name, v, c.cloud.asked)
	}
}

// send has the request queued go out and wait, and returns what lets it back.
func (c *synced) send() (release func()) {
	c.t.Helper()
	release = c.cloud.stall()
	c.fire()
	select {
	case <-c.cloud.reached:
	case <-time.After(10 * time.Second):
		c.t.Fatal("nothing was sent", c.cloud.asked)
	}
	return release
}

// signInChanges has the sign-in be another from here: as the request on its way
// returns, which no action with the account runs beside, or else by an action.
func (c *synced) signInChanges(change func(*account.Status)) {
	st := c.account.view.Peek().Status
	change(&st)
	if c.sync.cancel == nil {
		c.answered(st)
		return
	}
	c.cloud.mu.Lock()
	defer c.cloud.mu.Unlock()
	c.cloud.status = st
	c.cloud.once = func(out *account.Status) { *out = st }
}

// dropped are the ways the user's yes is lost before it has come to anything.
var dropped = map[string]func(c *synced){
	"given up": func(c *synced) { c.abandonSync() },
	"veiled":   func(c *synced) { c.data.Plain = false; c.applyLook() },
	"signed out": func(c *synced) {
		c.signOut()
	},
	"restored or imported": func(c *synced) { c.syncReplacing() },
	"declined":             func(c *synced) { _ = c.declineSync() },
	"turned off":           func(c *synced) { _, _ = c.disableSync() },
	"another account": func(c *synced) {
		c.signInChanges(func(st *account.Status) { st.Account, st.Grant = "mark-other", "grant-other" })
	},
	"another grant": func(c *synced) { c.signInChanges(func(st *account.Status) { st.Grant = "grant-other" }) },
	"leave taken":   func(c *synced) { c.signInChanges(func(st *account.Status) { st.Sync = false }) },
}

func TestAWishGivenUpIsTakenBackFromTheEngine(t *testing.T) {
	for _, fetch := range []bool{true, false} {
		for name, drop := range dropped {
			for _, stage := range []string{"queued", "on the way", "shown"} {
				// Fetched, there is nothing shown: it is taken as it comes.
				if fetch && stage == "shown" {
					continue
				}
				label := name + ", " + stage
				if fetch {
					label += ", fetching"
				}
				c := bare(t)
				codes := c.data.Codes()
				if err := c.beginSync(fetch); err != nil {
					t.Fatal(label, err)
				}
				release := func() {}
				switch stage {
				case "on the way":
					release = c.send()
				case "shown":
					c.run()
					if c.status().Preview == nil {
						t.Fatal(label, c.status())
					}
				}
				n := c.sync.view.Peek().Preview
				drop(c)
				release()
				c.run()
				c.notTaken(label, codes, "")
				if c.confirmSync(n, false) == nil || c.confirmSync(c.sync.view.Peek().Preview, false) == nil {
					t.Error(label, "confirmed")
				}
				c.asksAfresh(label)
			}
		}
	}
}

func TestAWishAfterOneGivenUpAsksAnew(t *testing.T) {
	c := bare(t)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	release := c.send()
	c.abandonSync()
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	if v := c.sync.view.Peek(); v.Step != syncReading || !v.Status.Asked {
		t.Fatalf("%+v", v)
	}
	release()
	c.run()
	if n := c.cloud.sent(http.MethodGet); n != 2 {
		t.Fatal("one answer served both", c.cloud.asked)
	}
	if v := c.sync.view.Peek(); v.Step != syncIdle || v.Status.Preview == nil || v.Err != nil {
		t.Fatalf("%+v", v)
	}
	if err := c.confirmSync(c.sync.view.Peek().Preview, false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
}

// A wish waiting on a check of a deletion goes by the same ways, among them
// another sign-in with the same Turn.
func TestAWishWaitingOnACheckIsGivenUp(t *testing.T) {
	for name, drop := range dropped {
		c := unsure(t)
		// The check that is made on its own is on its way.
		c.signedIn(true)
		release := c.send()
		if err := c.beginSync(false); err != nil {
			t.Fatal(name, err)
		}
		if w := c.sync.wish; w == nil || w.asked || c.sync.view.Peek().Step != syncReading {
			t.Fatal(name, w)
		}
		puts, codes, link := c.cloud.sent(http.MethodPut), c.data.Codes(), c.data.Link
		drop(c)
		release()
		c.run()
		c.notTaken(name, codes, link)
		if c.cloud.sent(http.MethodPut) != puts {
			t.Error(name, c.cloud.asked)
		}
	}
}

func TestQuittingTakesNothingForAWish(t *testing.T) {
	for _, fetch := range []bool{true, false} {
		for _, sent := range []bool{false, true} {
			c := bare(t)
			codes := c.data.Codes()
			if err := c.beginSync(fetch); err != nil {
				t.Fatal(err)
			}
			release := func() {}
			if sent {
				release = c.send()
			}
			c.stopSync()
			release()
			c.run()
			if s := c.status(); s.Mode == syncer.On || c.data.Link != "" || !slices.Equal(c.data.Codes(), codes) {
				t.Error(fetch, sent, s, c.cloud.asked)
			}
		}
	}
}

// unsure is an app that cannot tell whether its account's list was deleted.
func unsure(t *testing.T) *synced { return unsureOf(t, shownDelete(t)) }

// unsureOf is c with such a deletion, from one shown.
func unsureOf(t *testing.T, c *synced) *synced {
	t.Helper()
	c.cloud.srv.Next(http.MethodDelete, syncfake.Fault{Drop: true})
	if err := c.confirmSyncDelete(c.sync.view.Peek().Delete); err != nil {
		t.Fatal(err)
	}
	c.closeSyncDelete()
	c.run()
	c.is(syncer.Off, syncer.Unsure)
	// Past the wait its failure brought.
	c.clock = c.clock.Add(2 * time.Minute)
	return c
}

func TestAPreviewThatCameToNothingIsSaidSo(t *testing.T) {
	c := bare(t)
	c.cloud.fail = account.ErrSession
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	if v := c.sync.view.Peek(); v.Step != syncIdle || v.Status.Asked || v.Err != errSyncLost || c.sync.wish != nil {
		t.Fatalf("%+v", v)
	}
	// Once only, and the next yes starts clean.
	c.pass(31 * time.Minute)
	if n := c.cloud.requests(); n != 1 {
		t.Fatal(c.cloud.asked)
	}
	if err := c.beginSync(false); err != nil || c.sync.view.Peek().Err != nil {
		t.Fatal(err, c.sync.view.Peek().Err)
	}
	c.run()
	if c.status().Preview == nil {
		t.Fatal(c.status())
	}
}

// Every way of getting no answer is to be seen to have ended, or to be waiting
// still.
func TestNoAnswerIsToldApartFromWaiting(t *testing.T) {
	for name, tc := range map[string]struct {
		fault   *syncfake.Fault
		fail    error
		failed  syncer.Why
		err     error
		waiting bool
	}{
		"session":     {fail: account.ErrSession, err: errSyncLost},
		"network":     {fault: &syncfake.Fault{Drop: true}, failed: syncer.Failed},
		"limited":     {fault: &syncfake.Fault{Status: 429, RetryAfter: "90"}, failed: syncer.Limited},
		"refused":     {fault: &syncfake.Fault{Status: 401}, failed: syncer.Refused},
		"bad data":    {fault: &syncfake.Fault{Status: 200}, failed: syncer.Failed},
		"unreadable":  {fail: errors.New("locked"), failed: syncer.Failed},
		"backing off": {fault: &syncfake.Fault{Status: 429, RetryAfter: "90"}, waiting: true},
	} {
		c := bare(t)
		if tc.fault != nil {
			c.cloud.srv.Next(http.MethodGet, *tc.fault)
		}
		c.cloud.fail = tc.fail
		if name == "unreadable" {
			c.cloud.once = func(st *account.Status) { *st = account.Status{State: account.Unreadable} }
		}
		if err := c.beginSync(false); err != nil {
			t.Fatal(name, err)
		}
		c.run()
		if tc.waiting {
			if err := c.beginSync(false); err != nil {
				t.Fatal(name, err)
			}
			if v := c.sync.view.Peek(); v.Step != syncReading || !v.Status.Asked || v.Status.Working || v.Err != nil {
				t.Errorf("%s: %+v", name, v)
			}
			c.pass(2 * time.Minute)
			if v := c.sync.view.Peek(); v.Step != syncIdle || v.Status.Preview == nil {
				t.Errorf("%s: %+v", name, v)
			}
			continue
		}
		if v := c.sync.view.Peek(); v.Step != syncIdle || v.Status.Asked || c.sync.wish != nil ||
			v.Err != tc.err || v.Status.Failed != tc.failed {
			t.Errorf("%s: %+v %v", name, v, c.cloud.asked)
		}
	}
}

// denial is a way to come to a 403, from an app signed in with leave by way
// of the browser: ask has the request made, and again makes what it was after
// once signed in anew.
type denial struct {
	from   func(t *testing.T) *synced
	method string
	ask    func(c *synced) error
	again  func(c *synced) error
	done   func(c *synced) bool
}

func neverOn(t *testing.T) *synced { return signedInToSync(t) }

func turnedOn(t *testing.T) *synced {
	t.Helper()
	c := signedInToSync(t)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
	c.pass(time.Minute)
	return c
}

func turnedOff(t *testing.T) *synced {
	t.Helper()
	c := turnedOn(t)
	if _, err := c.disableSync(); err != nil {
		t.Fatal(err)
	}
	c.run()
	return c
}

func toConfirm(t *testing.T) *synced {
	t.Helper()
	c := turnedOn(t)
	c.syncReplacing()
	c.run()
	c.is(syncer.Confirm, syncer.Restored)
	return c
}

func askedToDelete(c *synced) error { return c.askSyncDelete() }

func previewed(c *synced) bool { return c.status().Preview != nil }

func deletionShown(c *synced) bool {
	d := c.status().Delete
	return d != nil && d.Stage == syncer.DeleteShown
}

func TestAForbiddenRequestLeadsToLeaveAskedAgain(t *testing.T) {
	preview := func(c *synced) error { return c.beginSync(false) }
	fetch := func(c *synced) error { return c.beginSync(true) }
	again := func(c *synced) error { c.signInToSync(); c.signInAnswers(); return c.askSyncDelete() }
	for name, tc := range map[string]denial{
		"preview, never on":    {from: neverOn, method: "GET", ask: preview, done: func(c *synced) bool { return c.status().Mode == syncer.On }},
		"fetch, never on":      {from: neverOn, method: "GET", ask: fetch, done: previewed},
		"preview, off":         {from: turnedOff, method: "GET", ask: preview, done: previewed},
		"fetch, off":           {from: turnedOff, method: "GET", ask: fetch, done: previewed},
		"fetch, to confirm":    {from: toConfirm, method: "GET", ask: fetch, done: previewed},
		"preview, to confirm":  {from: toConfirm, method: "GET", ask: preview, done: previewed},
		"deletion, never on":   {from: neverOn, method: "GET", ask: askedToDelete, again: again, done: deletionShown},
		"deletion, off":        {from: turnedOff, method: "GET", ask: askedToDelete, again: again, done: deletionShown},
		"deletion, to confirm": {from: toConfirm, method: "GET", ask: askedToDelete, again: again, done: deletionShown},
		"deletion, on":         {from: turnedOn, method: "GET", ask: askedToDelete, again: again, done: deletionShown},
		"a deletion itself": {from: turnedOn, method: "DELETE", ask: func(c *synced) error {
			if err := c.askSyncDelete(); err != nil {
				return err
			}
			c.run()
			return c.confirmSyncDelete(c.sync.view.Peek().Delete)
		}, again: again, done: deletionShown},
		"a read on its own": {from: turnedOn, method: "GET", ask: func(c *synced) error { c.clock = c.clock.Add(31 * time.Minute); c.syncSoon(); return nil },
			again: preview, done: previewed},
		"a write on its own": {from: turnedOn, method: "PUT", ask: func(c *synced) error {
			c.change(func(d *store.Data) error { return d.AddStock("sh600004") })
			c.clock = c.clock.Add(6 * time.Second)
			return nil
		}, again: preview, done: previewed},
	} {
		c := tc.from(t)
		c.cloud.srv.Next(tc.method, syncfake.Fault{Status: 403})
		if err := tc.ask(c); err != nil {
			t.Fatal(name, err)
		}
		c.run()
		if !c.sync.view.Peek().NeedsLeave {
			t.Errorf("%s: %+v %v", name, c.status(), c.cloud.asked)
			continue
		}
		n := c.cloud.requests()
		if tc.again != nil && c.askSyncDelete() != errSyncLeave {
			t.Error(name, "a deletion was asked for without leave")
		}
		again := tc.again
		if again == nil {
			again = func(c *synced) error {
				if err := tc.ask(c); err != nil {
					return err
				}
				if !c.account.view.Peek().Waiting {
					t.Error(name, "not signed in again")
				}
				c.signInAnswers()
				return nil
			}
		} else if name == "a read on its own" || name == "a write on its own" {
			again = func(c *synced) error {
				if err := tc.again(c); err != nil {
					return err
				}
				c.signInAnswers()
				return nil
			}
		}
		c.run()
		if c.cloud.requests() != n {
			t.Error(name, "asked without leave", c.cloud.asked)
		}
		if err := again(c); err != nil {
			t.Fatal(name, err)
		}
		c.run()
		if v := c.sync.view.Peek(); v.NeedsLeave || !tc.done(c) || c.cloud.requests() != n+1 && name != "preview, never on" {
			t.Errorf("%s: %+v %v, %d asked before", name, v, c.cloud.asked, n)
		}
	}
}

func TestAForbiddenCheckLeadsToLeaveAskedAgain(t *testing.T) {
	c := turnedOn(t)
	if err := c.askSyncDelete(); err != nil {
		t.Fatal(err)
	}
	c.run()
	c = unsureOf(t, c)
	c.signInToSync()
	c.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: 403})
	c.signInAnswers()
	if !c.sync.view.Peek().NeedsLeave {
		t.Fatalf("%+v %v", c.status(), c.cloud.asked)
	}
	n := c.cloud.requests()
	if err := c.verifySync(); err != errSyncLeave || c.cloud.requests() != n {
		t.Fatal(err, c.cloud.asked)
	}
	c.signInToSync()
	c.signInAnswers()
	c.run()
	if v := c.sync.view.Peek(); v.NeedsLeave || v.Status.Why == syncer.Unsure || c.cloud.requests() != n+1 {
		t.Fatalf("%+v %v", v, c.cloud.asked)
	}
}

// unwritable has nothing saved from here on.
func (c *synced) unwritable() {
	c.t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		c.t.Skip("a folder that cannot be written to is not to be had")
	}
	dir := c.data.Dir()
	if err := os.Chmod(dir, 0o500); err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { os.Chmod(dir, 0o700) })
}

func TestWhyItWasNotTurnedOnIsShown(t *testing.T) {
	for name, fetch := range map[string]bool{"agreed, with nothing at the account": false, "fetched": true} {
		var c *synced
		if fetch {
			c = bare(t)
		} else {
			c = newSynced(t)
			c.signedIn(true)
		}
		if err := c.beginSync(fetch); err != nil {
			t.Fatal(name, err)
		}
		c.unwritable()
		c.run()
		v := c.sync.view.Peek()
		if v.Status.Mode == syncer.On || !errors.Is(v.Err, syncer.ErrNotSaved) || v.Step != syncIdle {
			t.Errorf("%s: %+v", name, v)
		}
		n := c.cloud.requests()
		c.pass(time.Hour)
		if c.cloud.requests() != n || c.status().Mode == syncer.On {
			t.Error(name, "tried again", c.cloud.asked)
		}
		c.abandonSync()
		if c.sync.view.Peek().Err != nil {
			t.Error(name, "kept")
		}
		os.Chmod(c.data.Dir(), 0o700)
	}
}

func TestFetchingWhereTheAccountNeverHadAListWaitsForTheUser(t *testing.T) {
	c := newSynced(t)
	c.data.Stocks, c.data.FundGroups, c.data.MenuBar = []string{}, []store.Group{}, ""
	c.write()
	c.signedIn(true)
	if err := c.beginSync(true); err != nil {
		t.Fatal(err)
	}
	c.run()
	v := c.sync.view.Peek()
	if v.Status.Mode == syncer.On || v.Status.Preview == nil || v.Status.Preview.Cloud != syncer.Never ||
		v.Step != syncIdle || v.Err != nil {
		t.Fatalf("%+v", v)
	}
	if err := c.confirmSync(v.Preview, false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
}

func TestOneTimerIsKept(t *testing.T) {
	c := on(t)
	live := 0
	c.sync.after = func(time.Duration, func()) func() {
		live++
		return func() { live-- }
	}
	c.sync.stop = nil
	for range 5 {
		c.syncSoon()
	}
	if live != 1 {
		t.Fatal(live)
	}
	c.stopSync()
	if live != 0 {
		t.Fatal(live)
	}
}

// settles is that the app is ready a second after what was done.
func (c *synced) settles(name string) {
	c.t.Helper()
	c.clock = c.clock.Add(2 * time.Second)
	if !(syncHost{c.app}).Ready() {
		c.t.Errorf("%s: %v %v %v", name, c.sort.held, c.sort.pressed, c.side.pressed)
	}
}

func (c *synced) busyFor(name string) {
	c.t.Helper()
	c.clock = c.clock.Add(2 * time.Second)
	if (syncHost{c.app}).Ready() {
		c.t.Error(name, "was let go")
	}
}

// unlist takes code off the list, the question of it answered.
func (c *synced) unlist(code string) {
	c.t.Helper()
	c.change(func(d *store.Data) error { return removeFrom(d, "all", code) })
}

func TestARowThatGoesLetsGoOfWhatItHeld(t *testing.T) {
	const pressed, other = "hk00700", "sh600519"
	for name, end := range map[string]func(c *synced){
		"veiled":   func(c *synced) { c.toggleLook() },
		"removed":  func(c *synced) { c.unlist(pressed) },
		"sorted":   func(c *synced) { c.setSort("hand") },
		"filtered": func(c *synced) { c.edit.filter.Set("g0") },
	} {
		c, tt := windowed(t)
		tt.Press(row(t, tt, pressed), 0)
		c.busyFor(name)
		end(c)
		tt.Advance(time.Second)
		c.settles(name + ", in the list")
	}

	for name, end := range map[string]func(c *synced){
		"veiled":  func(c *synced) { c.toggleLook() },
		"removed": func(c *synced) { c.unlist(pressed) },
	} {
		c := on(t)
		c.closeDetail()
		pt := ui.NewTester(c.panelView, panelWidth, panelHeight)
		pt.Advance(time.Second)
		c.clock = c.clock.Add(time.Minute)
		pt.Press(row(t, pt, pressed), 0)
		c.busyFor(name)
		end(c)
		pt.Advance(time.Second)
		c.settles(name + ", in the panel")
	}

}

// A change of the lists remakes every row of the app's own views, so that only
// rows kept apart show that one going leaves another's hold.
func TestARowGoingLeavesAnothersHold(t *testing.T) {
	c := newSynced(t)
	rows := ui.NewSignalFunc([]string{"one", "two"}, slices.Equal[[]string])
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			ui.For(rows.Get, func(k string) string { return k }, func(k string) {
				press := c.rowHold(&c.sort.pressed, &c.sort.presser)
				b := ui.ButtonBase().Key(k)
				b.OnPress(press)
				b.Children(func() { ui.Text(k) })
			})
		})
	}, 200, 200)
	tt.Press(row(t, tt, "one"), 0)
	rows.Set([]string{"one"})
	tt.Advance(time.Second)
	if !c.sort.pressed {
		t.Fatal("let go as another row went")
	}
	rows.Set(nil)
	tt.Advance(time.Second)
	if c.sort.pressed {
		t.Fatal("held by a row that has gone")
	}
}

func TestARowDraggedThatGoesLetsGo(t *testing.T) {
	c, tt := windowed(t)
	c.setSort("hand")
	tt.Advance(time.Second)
	at := row(t, tt, "hk00700")
	tt.Press(at, 0)
	tt.MoveTo(ui.Point{X: at.X, Y: at.Y + 40})
	tt.Advance(100 * time.Millisecond)
	if !c.sort.held {
		t.Fatal("not dragged")
	}
	c.unlist("hk00700")
	tt.Advance(time.Second)
	c.settles("the row dragged went")
}
