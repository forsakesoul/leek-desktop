package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

// cloud carries the engine's requests to the fake service, answering for how
// the sign-in stands as account.Client would.
type cloud struct {
	srv *syncfake.Server

	mu     sync.Mutex
	status account.Status
	asked  []string // the methods
	// once changes how the sign-in stands as the next request returns, and
	// fail what it returns with.
	once func(*account.Status)
	fail error
	// With hold set, a request says so on reached and waits.
	hold, reached chan struct{}
	// deaf does not give a held request up, as a renewal sent cannot be.
	deaf bool
}

func (c *cloud) Do(ctx context.Context, _ string, _ uint64, req account.Request) (account.Response, account.Status, error) {
	c.mu.Lock()
	c.asked = append(c.asked, req.Method)
	status, fail, hold := c.status, c.fail, c.hold
	c.fail = nil
	gone := ctx.Done()
	if c.deaf {
		gone = nil
	}
	c.mu.Unlock()
	if hold != nil {
		c.reached <- struct{}{}
		select {
		case <-hold:
		case <-gone:
			return account.Response{Sent: true}, status, ctx.Err()
		}
	}
	c.mu.Lock()
	once := c.once
	c.once = nil
	c.mu.Unlock()
	if once != nil {
		once(&status)
	}
	if fail != nil {
		return account.Response{}, status, fail
	}
	r := httptest.NewRequest(req.Method, req.Path, bytes.NewReader(req.Body))
	for name, v := range req.Header {
		r.Header[name] = v
	}
	r.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	if dropped := func() (dropped bool) {
		defer func() {
			if v := recover(); v != nil {
				if v != http.ErrAbortHandler {
					panic(v)
				}
				dropped = true
			}
		}()
		c.srv.ServeHTTP(rec, r)
		return false
	}(); dropped {
		return account.Response{Sent: true}, status, errors.New("connection dropped")
	}
	res := rec.Result()
	out := account.Response{Sent: true, Status: res.StatusCode, ETag: res.Header.Get("ETag"),
		Generation: res.Header.Get("Watchlist-Generation"), Body: rec.Body.Bytes()}
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
		out.RetryAfter = time.Duration(n) * time.Second
	}
	return out, status, nil
}

func (c *cloud) requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.asked)
}

func (c *cloud) sent(method string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.asked {
		if m == method {
			n++
		}
	}
	return n
}

func (c *cloud) stall() (release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hold, c.reached = make(chan struct{}), make(chan struct{}, 8)
	hold := c.hold
	return func() {
		c.mu.Lock()
		c.hold = nil
		c.mu.Unlock()
		close(hold)
	}
}

type timed struct {
	due time.Time
	fn  func()
}

// synced is an app with accounts whose sync runs on a clock of the test's.
type synced struct {
	*withAccounts
	cloud  *cloud
	clock  time.Time
	timers []timed
	delays []time.Duration
	turn   uint64
}

const syncMark = "mark-me"

func newSynced(t *testing.T) *synced {
	t.Helper()
	s, k := newAccountService(t), &keychain{held: map[string]string{}}
	c := &synced{withAccounts: accountApp(t, s, k), clock: time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)}
	c.cloud = &cloud{srv: syncfake.New()}
	c.cloud.srv.Admit("token", syncMark)
	c.sync.doer = c.cloud
	c.sync.after = func(d time.Duration, fn func()) func() {
		c.delays = append(c.delays, d)
		stopped := false
		c.timers = append(c.timers, timed{c.clock.Add(d), func() {
			if !stopped {
				fn()
			}
		}})
		return func() { stopped = true }
	}
	c.now = func() time.Time { return c.clock }
	// The app was touched as it was made, by the clock of the machine.
	c.sort.touched = time.Time{}
	return c
}

// answered is an action with the account answered with st.
func (c *synced) answered(st account.Status) {
	c.cloud.mu.Lock()
	c.cloud.status = st
	c.cloud.mu.Unlock()
	u := &c.account
	u.last++
	u.running++
	c.accountDone(u.last, st)
}

// signedIn is a new sign-in, with leave to sync or without.
func (c *synced) signedIn(leave bool) account.Status {
	c.turn += 100
	st := account.Status{State: account.SignedIn, Account: syncMark, Turn: c.turn, Grant: "grant-" + strconv.FormatUint(c.turn, 10),
		Sync: leave, Renewed: time.Now()}
	c.answered(st)
	return st
}

// signedInToSync is an app signed in with leave by way of the browser, whose
// sign-in the keychain holds.
func signedInToSync(t *testing.T) *synced {
	t.Helper()
	c := newSynced(t)
	c.signInToSync()
	c.signInAnswers()
	if st := c.account.view.Peek().Status; st.State != account.SignedIn || !st.Sync {
		t.Fatalf("%+v", st)
	}
	return c
}

// signInAnswers sees a sign-in at the browser through.
func (c *synced) signInAnswers() {
	c.t.Helper()
	c.posting() // the opening of the browser
	for c.account.running > 0 {
		c.posting()
	}
	c.cloud.mu.Lock()
	c.cloud.status = c.account.view.Peek().Status
	c.cloud.mu.Unlock()
	c.run()
}

func (c *synced) fire() (ran bool) {
	due := c.timers
	c.timers = nil
	for _, x := range due {
		if x.due.After(c.clock) {
			c.timers = append(c.timers, x)
			continue
		}
		x.fn()
		ran = true
	}
	return ran
}

// posting runs the next thing sent to the main thread.
func (c *synced) posting() {
	c.t.Helper()
	select {
	case f := <-c.posted:
		f()
	case <-time.After(10 * time.Second):
		c.t.Fatal("nothing came")
	}
}

// run does all that is due by now.
func (c *synced) run() {
	c.t.Helper()
	for range 200 {
		ran := c.fire()
		switch {
		case c.sync.cancel != nil:
			c.posting()
		case !ran:
			select {
			case f := <-c.posted:
				f()
			default:
				return
			}
		}
	}
	c.t.Fatal("never done", c.cloud.asked)
}

func (c *synced) pass(d time.Duration) {
	c.t.Helper()
	c.clock = c.clock.Add(d)
	c.run()
}

func (c *synced) status() syncer.Status { return c.sync.view.Peek().Status }

func (c *synced) is(mode syncer.Mode, why syncer.Why) {
	c.t.Helper()
	if s := c.status(); s.Mode != mode || s.Why != why {
		c.t.Fatalf("%+v %v, want %q %q", s, c.cloud.asked, mode, why)
	}
}

// list is what the account has.
func (c *synced) list() watch.List {
	c.t.Helper()
	body, _, state := c.cloud.srv.Stored(syncMark)
	if state != syncfake.Present {
		return watch.List{}
	}
	l, err := watch.Decode(body)
	if err != nil {
		c.t.Fatal(err)
	}
	return l
}

// elsewhere stores what another computer made of the account's list.
func (c *synced) elsewhere(change func(*watch.List)) {
	c.t.Helper()
	l := c.list()
	change(&l)
	b, err := watch.Encode(l)
	if err != nil {
		c.t.Fatal(err)
	}
	c.cloud.srv.Store(syncMark, b)
}

// on is an app whose lists have gone to an account that had none.
func on(t *testing.T) *synced {
	t.Helper()
	c := newSynced(t)
	c.signedIn(true)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
	if c.cloud.sent(http.MethodPut) != 1 {
		t.Fatal(c.cloud.asked)
	}
	return c
}

// read has the next read made.
func (c *synced) read() {
	c.t.Helper()
	c.pass(31 * time.Minute)
}

func TestWithNoIssuerNothingIsSynced(t *testing.T) {
	was := accountIssuer
	accountIssuer = ""
	t.Cleanup(func() { accountIssuer = was })
	a := newTestApp(t)
	a.sync.after = func(time.Duration, func()) func() { t.Error("a timer"); return nil }
	a.startAccount()
	a.change(func(d *store.Data) error { return d.AddStock("sh600000") })
	a.tick()
	a.syncOpened()
	a.syncReplacing()
	a.quit()
	for _, err := range []error{a.beginSync(false), a.askSyncDelete(), a.verifySync(), a.declineSync()} {
		if err == nil {
			t.Error("done without accounts")
		}
	}
	a.closeSyncDelete()
	if _, err := os.Stat(filepath.Join(a.data.Dir(), syncer.File)); !os.IsNotExist(err) || a.sync.engine != nil {
		t.Error(err)
	}
}

// The engine calls the app while it is being called: the app saves and leaves
// all else for after.
func TestTheEngineIsNotEnteredAgain(t *testing.T) {
	c := on(t)
	// A code with no name, which showing it gives one and saves.
	c.elsewhere(func(l *watch.List) { l.Stocks = append(l.Stocks, "usr_msft") })
	c.read()
	if !slices.Contains(c.saved.Get().Stocks, "usr_msft") || c.saved.Get().Aliases["usr_msft"] == "" {
		t.Fatal(c.saved.Get().Stocks, c.saved.Get().Aliases)
	}
	c.is(syncer.On, "")
	if c.status().Unsent {
		t.Error("unsent", c.status())
	}
	defer func() {
		if recover() == nil {
			t.Error("entered again unnoticed")
		}
	}()
	c.engine(func(*syncer.Engine) { c.engine(func(*syncer.Engine) {}) })
}

// A save asks for nothing until what saved is over.
func TestASaveIsSentAfterwards(t *testing.T) {
	c := on(t)
	n := c.cloud.requests()
	c.change(func(d *store.Data) error { return d.AddStock("sh600000") })
	if c.cloud.requests() != n || c.sync.cancel != nil || !c.status().Unsent {
		t.Fatal("sent from within the save", c.status())
	}
	c.run()
	c.pass(6 * time.Second)
	if !slices.Contains(c.list().Stocks, "sh600000") {
		t.Fatal(c.cloud.asked, c.status())
	}
}

func TestOnlyTheLatestTimerStartsAnything(t *testing.T) {
	c := on(t)
	c.change(func(d *store.Data) error { return d.AddStock("sh600000") })
	c.clock = c.clock.Add(time.Hour)
	c.timers = nil
	c.syncSoon()
	old := c.timers[0].fn
	c.syncSoon()
	old()
	if c.sync.cancel != nil {
		t.Fatal("an old timer")
	}
	release := c.cloud.stall()
	c.fire()
	<-c.cloud.reached
	n := c.cloud.requests()
	c.syncSoon()
	c.fire()
	if c.cloud.requests() != n {
		t.Fatal("two at once")
	}
	release()
	c.run()
	// A time gone by is not asked about again at once.
	for _, d := range c.delays {
		if d != 0 && d < time.Second {
			t.Error("spinning", d)
		}
	}
	// Nothing to wait for, and no timer.
	c.timers = nil
	if err := c.declineSync(); err != nil {
		t.Fatal(err)
	}
	c.run()
	if len(c.timers) != 0 {
		t.Error("a timer for nothing", c.delays[len(c.delays)-1])
	}
	c.stopSync()
	c.timers = nil
	c.syncSoon()
	if len(c.timers) != 0 {
		t.Error("a timer on the way out")
	}
}

// held is an app with a request of the sync's under way.
func held(t *testing.T) (c *synced, release func()) {
	t.Helper()
	c = on(t)
	c.clock = c.clock.Add(31 * time.Minute)
	release = c.cloud.stall()
	c.syncSoon()
	c.fire()
	<-c.cloud.reached
	return c, release
}

func TestTheSignInIsUsedByOneAtATime(t *testing.T) {
	t.Run("no renewal beside a request", func(t *testing.T) {
		c, release := held(t)
		v := c.account.view.Peek()
		v.Status.Renewed = time.Now().Add(-48 * time.Hour)
		c.account.view.Set(v)
		c.checkAccount(time.Now())
		if c.account.running != 0 {
			t.Fatal("renewing")
		}
		release()
		c.run()
	})
	t.Run("no request beside an action", func(t *testing.T) {
		c := on(t)
		c.clock = c.clock.Add(31 * time.Minute)
		c.account.running++
		n := c.cloud.requests()
		c.syncSoon()
		c.fire()
		if c.cloud.requests() != n || c.sync.cancel != nil {
			t.Fatal("asked")
		}
	})
	for name, act := range map[string]func(c *synced){
		"retry":   func(c *synced) { c.retryAccount() },
		"sign in": func(c *synced) { c.signInToSync() },
	} {
		t.Run(name+" waits", func(t *testing.T) {
			c, release := held(t)
			act(c)
			v := c.account.view.Peek()
			if len(c.sync.queued) != 1 || c.account.running != 1 || !v.Retrying && !v.Waiting {
				t.Fatalf("%+v", v)
			}
			release()
			c.posting()
			if len(c.sync.queued) != 0 {
				t.Fatal("still queued")
			}
			for c.account.running > 0 {
				c.posting()
			}
		})
	}
	t.Run("signing out shows at once and goes after", func(t *testing.T) {
		c, _ := held(t)
		c.signOut()
		if !c.account.view.Peek().Leaving || len(c.sync.queued) != 1 {
			t.Fatalf("%+v", c.account.view.Peek())
		}
		c.is(syncer.Unasked, "")
		// The request is given up on, not waited for.
		for c.account.running > 0 {
			c.posting()
		}
		if c.account.view.Peek().Status.State != account.SignedOut {
			t.Fatalf("%+v", c.account.view.Peek())
		}
		c.run()
		c.is(syncer.Unasked, "")
	})
	t.Run("quitting makes the sign-out", func(t *testing.T) {
		c, _ := held(t)
		c.keys.held["account "+c.s.URL] = `{"sub":"s","refresh_token":"r"}`
		c.signOut()
		c.quit()
		if strings.Contains(c.keys.stored(), `"refresh_token":"r"`) {
			t.Fatal("still signed in")
		}
	})
	t.Run("quitting drops what else waits", func(t *testing.T) {
		c, _ := held(t)
		c.retryAccount()
		gets := c.keys.gets
		c.quit()
		if c.keys.gets != gets || len(c.sync.queued) != 0 {
			t.Fatal("read the keychain on the way out")
		}
	})
}

func TestARequestTellsHowTheSignInStands(t *testing.T) {
	t.Run("cleared", func(t *testing.T) {
		c := on(t)
		c.cloud.once = func(st *account.Status) { *st = account.Status{State: account.SignedOut, Failure: account.Expired} }
		c.cloud.fail = account.ErrSession
		c.read()
		if v := c.account.view.Peek(); v.Status.State != account.SignedOut || v.Status.Failure != account.Expired {
			t.Fatalf("%+v", v)
		}
		c.is(syncer.On, "")
		n := c.cloud.requests()
		c.read()
		if c.cloud.requests() != n {
			t.Error("asked signed out")
		}
	})
	t.Run("renewed", func(t *testing.T) {
		c := on(t)
		v := c.account.view.Peek()
		v.Status.Failure = account.Unconfirmed
		c.account.view.Set(v)
		later := time.Now().Add(time.Hour)
		c.cloud.once = func(st *account.Status) { st.Renewed = later }
		c.read()
		if v := c.account.view.Peek(); !v.Status.Renewed.Equal(later) || v.Status.Failure != account.Unconfirmed {
			t.Fatalf("%+v", v)
		}
	})
	for name, back := range map[string]bool{"unreadable for a moment": true, "unreadable for good": false} {
		t.Run(name, func(t *testing.T) {
			c := signedInToSync(t)
			if err := c.beginSync(false); err != nil {
				t.Fatal(err)
			}
			c.run()
			c.cloud.once = func(st *account.Status) { *st = account.Status{State: account.Unreadable} }
			c.cloud.fail = account.ErrNotNow
			c.keys.lost = !back
			c.read()
			if v := c.account.view.Peek(); v.Status.State != account.SignedIn {
				t.Fatalf("shown at once: %+v", v)
			}
			n := c.cloud.requests()
			c.clock = c.clock.Add(time.Minute)
			c.fire()
			for c.account.running > 0 {
				c.posting()
			}
			want := account.SignedIn
			if !back {
				want = account.Unreadable
			}
			if v := c.account.view.Peek(); v.Status.State != want {
				t.Fatalf("%+v", v)
			}
			c.read()
			if back == (c.cloud.requests() == n) {
				t.Error(c.cloud.requests() - n)
			}
		})
	}
}

func TestSigningInAloneSendsNothing(t *testing.T) {
	for _, leave := range []bool{false, true} {
		c := newSynced(t)
		c.signedIn(leave)
		c.run()
		c.syncOpened()
		c.change(func(d *store.Data) error { return d.AddStock("sh600000") })
		c.read()
		if n := c.cloud.requests(); n != 0 {
			t.Error(leave, c.cloud.asked)
		}
	}
}

func TestWithoutLeaveNothingIsAsked(t *testing.T) {
	c := on(t)
	if err := c.askSyncDelete(); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.cloud.srv.Next(http.MethodDelete, syncfake.Fault{Status: 500})
	if err := c.confirmSyncDelete(c.sync.view.Peek().Delete); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.Off, syncer.Unsure)
	// A sign-in without leave, as by the settings: the engine would check.
	n := c.cloud.requests()
	c.signedIn(false)
	c.run()
	c.read()
	if c.cloud.requests() != n || !c.sync.view.Peek().NeedsLeave {
		t.Fatal(c.cloud.asked)
	}
	if err := c.verifySync(); err != errSyncLeave {
		t.Error(err)
	}
	if err := c.askSyncDelete(); err != errSyncLeave {
		t.Error(err)
	}
}

// asking is an app signed in without leave whose user has just said yes.
func asking(t *testing.T) (c *synced, st account.Status) {
	t.Helper()
	c = newSynced(t)
	st = c.signedIn(false)
	c.run()
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	if v := c.sync.view.Peek(); v.Step != syncAuthorizing || !c.account.view.Peek().Waiting {
		t.Fatalf("%+v", v)
	}
	return c, st
}

func TestTheWishGoesWithWhatBroughtIt(t *testing.T) {
	// Signed out: the one yes signs in with leave, and turns the sync on.
	c := newSynced(t)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.signInAnswers()
	c.is(syncer.On, "")
	if c.cloud.sent(http.MethodPut) != 1 || c.sync.wish != nil {
		t.Fatal(c.cloud.asked)
	}

	for name, end := range map[string]func(c *synced){
		"given up":  func(c *synced) { c.abandonSync() },
		"cancelled": func(c *synced) { c.cancelSignIn() },
		"veiled":    func(c *synced) { c.data.Plain = false; c.applyLook() },
		"restored":  func(c *synced) { c.syncReplacing() },
		"signed out": func(c *synced) {
			v := c.account.view.Peek()
			v.Waiting = false
			c.account.view.Set(v)
			c.signOut()
		},
	} {
		c, st := asking(t)
		action := c.account.last
		end(c)
		// The sign-in comes all the same.
		st.Turn, st.Sync = st.Turn+1, true
		c.cloud.status = st
		c.accountDone(action, st)
		c.run()
		if c.cloud.requests() != 0 || c.sync.wish != nil {
			t.Error(name, c.cloud.asked)
		}
	}

	for name, change := range map[string]func(st *account.Status){
		"failed":          func(st *account.Status) { st.Failure = account.NotCompleted },
		"another account": func(st *account.Status) { st.Account = "mark-other" },
		"without leave":   func(st *account.Status) { st.Sync = false },
	} {
		c, st := asking(t)
		st.Turn, st.Sync = st.Turn+1, true
		change(&st)
		c.cloud.status = st
		c.accountDone(c.account.last, st)
		c.run()
		if c.cloud.requests() != 0 || c.sync.wish != nil {
			t.Error(name, c.cloud.asked)
		}
	}
}

func TestLeaveTakenBackIsAskedForAgain(t *testing.T) {
	c := signedInToSync(t)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
	c.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: 403})
	c.read()
	c.is(syncer.Confirm, syncer.Unpermitted)
	if !c.sync.view.Peek().NeedsLeave {
		t.Fatal(c.sync.view.Peek())
	}
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	if !c.account.view.Peek().Waiting {
		t.Fatal("did not sign in again")
	}
	c.signInAnswers()
	p := c.status().Preview
	if p == nil || p.Cloud != syncer.Present {
		t.Fatalf("%+v %v", c.status(), c.cloud.asked)
	}
	// Present is the user's to confirm. The new sign-in is not the one refused.
	c.is(syncer.Confirm, syncer.SignedInAgain)
	if err := c.confirmSync(c.sync.view.Peek().Preview, false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
}

func TestFetchingTakesTheAccountsList(t *testing.T) {
	c := newSynced(t)
	c.data.Stocks, c.data.FundGroups, c.data.MenuBar = []string{}, []store.Group{}, ""
	c.write()
	c.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh600000"} })
	c.signedIn(true)
	if err := c.beginSync(true); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
	if !slices.Equal(c.saved.Get().Stocks, []string{"sh600000"}) || c.sync.wish != nil {
		t.Fatal(c.saved.Get().Stocks)
	}
}

func TestWhenTheListsMayBeChanged(t *testing.T) {
	c := newSynced(t)
	ready := func() bool { return syncHost{c.app}.Ready() }
	for name, set := range map[string]struct{ on, off func() }{
		"unsaved":              {func() { c.unsaved = true }, func() { c.unsaved = false }},
		"broken":               {func() { c.data.Broken = store.ErrDamaged }, func() { c.data.Broken = nil }},
		"a file":               {func() { c.picking = true }, func() { c.picking = false }},
		"a drag":               {func() { c.sort.held = true }, func() { c.sort.held = false }},
		"a press":              {func() { c.sort.pressed = true }, func() { c.sort.pressed = false }},
		"a press in the panel": {func() { c.side.pressed = true }, func() { c.side.pressed = false }},
		"just touched":         {func() { c.touch() }, func() { c.clock = c.clock.Add(time.Second) }},
		"panel just touched":   {func() { c.side.touched = c.clock }, func() { c.clock = c.clock.Add(time.Second) }},
		"a question":           {func() { c.edit.asking.Set(true) }, func() { c.edit.asking.Set(false) }},
		"naming":               {func() { c.edit.naming.Set(true) }, func() { c.edit.naming.Set(false) }},
		"a holding":            {func() { c.edit.holding.Set(true) }, func() { c.edit.holding.Set(false) }},
		"an import":            {func() { c.edit.importing.Set(true) }, func() { c.edit.importing.Set(false) }},
		"a restore":            {func() { c.edit.restoring.Set(true) }, func() { c.edit.restoring.Set(false) }},
		"a rule":               {func() { c.edit.ruling.Set(true) }, func() { c.edit.ruling.Set(false) }},
		"choosing":             {func() { c.edit.choosing.Set(true) }, func() { c.edit.choosing.Set(false) }},
		"a review":             {func() { c.reviews.open.Set(true) }, func() { c.reviews.open.Set(false) }},
	} {
		c.clock = c.clock.Add(time.Minute)
		set.on()
		if ready() {
			t.Error(name)
		}
		set.off()
		if !ready() {
			t.Error(name, "after")
		}
	}
	c.clock = c.clock.Add(time.Minute)
	c.edit.settings.Set(true)
	c.sort.inside = true
	c.edit.query.Set("abc")
	if !ready() {
		t.Error("settings, a pointer and a search are not busy")
	}
}

// groups has two empty groups, synced, with the window open.
func groups(t *testing.T) (*synced, *ui.Tester) {
	t.Helper()
	c := on(t)
	c.change(func(d *store.Data) error {
		d.FundGroups = []store.Group{{Name: "甲", Codes: []string{}}, {Name: "乙", Codes: []string{}}}
		return nil
	})
	c.run()
	c.pass(6 * time.Second)
	c.closeDetail()
	c.data.Plain = true
	c.write()
	tt := ui.NewTester(c.mainView, 980, 900)
	tt.Advance(time.Second)
	c.clock = c.clock.Add(time.Minute)
	return c, tt
}

func swapGroups(l *watch.List) { slices.Reverse(l.Groups) }

func names(d store.Data) (out []string) {
	for _, g := range d.FundGroups {
		out = append(out, g.Name)
	}
	return out
}

func TestAMenuOpenAcrossASyncDoesNothing(t *testing.T) {
	c, tt := groups(t)
	if err := tt.RightClick("甲"); err != nil {
		t.Fatal(err)
	}
	c.elsewhere(swapGroups)
	c.read()
	if !slices.Equal(names(c.data.Data), []string{"乙", "甲"}) {
		t.Fatal(names(c.data.Data), c.status())
	}
	if err := tt.Click(c.look().Words().DeleteGroup); err != nil {
		t.Log("the menu went with the lists:", err)
	}
	tt.Advance(time.Second)
	if len(c.data.FundGroups) != 2 {
		t.Fatal("a group was deleted", names(c.data.Data))
	}
}

func TestWhatWasMadeBeforeASyncIsNotRun(t *testing.T) {
	c := on(t)
	n := 0
	old := c.current(func() { n++ })
	c.current(func() { n += 10 })()
	c.elsewhere(func(l *watch.List) { l.Stocks = append(l.Stocks, "sh600000") })
	c.read()
	old()
	c.current(func() { n += 100 })()
	if n != 110 {
		t.Fatal(n)
	}
}

func TestTheViewsFollowTheListsPutInPlace(t *testing.T) {
	c := on(t)
	c.change(func(d *store.Data) error {
		d.FundGroups = []store.Group{{Name: "甲", Codes: []string{"110022"}}, {Name: "乙", Codes: []string{"161725"}}}
		return nil
	})
	c.run()
	c.pass(6 * time.Second)
	c.edit.filter.Set("g1")
	c.openCode("161725")
	c.dragged.Set(c.beforeDrag())
	c.edit.hover.Set(3)
	c.clock = c.clock.Add(time.Minute)
	c.elsewhere(swapGroups)
	c.read()
	if f, code := c.edit.filter.Peek(), c.edit.opened.Peek(); f != "g0" || code != "161725" || c.edit.selected.Peek() != code {
		t.Fatal(f, code)
	}
	if c.dragged.Peek() != nil || c.edit.hover.Peek() != -1 {
		t.Error("the drag or the hover is left")
	}
	// Out of the group shown, though still listed.
	c.clock = c.clock.Add(time.Minute)
	c.elsewhere(func(l *watch.List) {
		l.Groups[0].Codes, l.Groups[1].Codes = []string{}, []string{"110022", "161725"}
	})
	c.read()
	if code := c.edit.opened.Peek(); code != "" || !slices.Contains(c.data.Codes(), "161725") {
		t.Fatal(code, c.data.Codes())
	}
	// The group gone.
	c.clock = c.clock.Add(time.Minute)
	c.elsewhere(func(l *watch.List) { l.Groups = l.Groups[1:] })
	c.read()
	if f := c.edit.filter.Peek(); f != "all" {
		t.Fatal(f, names(c.data.Data))
	}
}

// An upload of the link takes what had not reached the disk with it.
func TestTurningOnSavesWhatWasUnsaved(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	c.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh600000"} })
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.unsaved = true
	c.problem.Set(saying(os.ErrPermission))
	if err := c.confirmSync(c.sync.view.Peek().Preview, false); err != nil {
		t.Fatal(err)
	}
	if c.unsaved || c.problem.Peek() != nil {
		t.Fatal("still unsaved")
	}
}

func TestReplacingTheDataStopsTheSync(t *testing.T) {
	backup := func(c *synced) {
		c.change(func(d *store.Data) error { return d.AddStock("sh600000") })
	}
	for name, do := range map[string]func(c *synced){
		"a restore of the damaged file": func(c *synced) { backup(c); c.data.Broken = store.ErrDamaged; c.restore() },
		"an import": func(c *synced) {
			if err := c.replace("import", func(d *store.Data) { d.Stocks = []string{"sh600000"} }); err != nil {
				t.Fatal(err)
			}
		},
		"one that fails": func(c *synced) {
			c.data.Broken = store.ErrDamaged
			was := c.data.Codes()
			if err := c.replace("import", func(d *store.Data) { d.Stocks = nil }); err == nil || !slices.Equal(was, c.data.Codes()) {
				t.Fatal(err)
			}
			c.data.Broken = nil
		},
	} {
		c := on(t)
		do(c)
		c.run()
		if s := c.status(); s.Mode != syncer.Confirm || s.Why != syncer.Restored {
			t.Error(name, s)
		}
		n := c.cloud.requests()
		c.read()
		if c.cloud.requests() != n {
			t.Error(name, "asked", c.cloud.asked)
		}
	}
}

func TestAConfirmationIsOfWhatWasShown(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	c.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh600000", "sh600001"} })
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	first := c.sync.view.Peek()
	// As many, and others: asked again.
	c.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh600002", "sh600003"} })
	if err := c.syncAsk((*syncer.Engine).Preview); err != nil {
		t.Fatal(err)
	}
	c.run()
	second := c.sync.view.Peek()
	if *first.Status.Preview != *second.Status.Preview || first.Preview == second.Preview {
		t.Fatalf("%+v %+v", first, second)
	}
	if err := c.confirmSync(first.Preview, false); err == nil {
		t.Fatal("an old button worked")
	}
	// The lists here change: counted anew.
	c.change(func(d *store.Data) error { return d.AddStock("sh600004") })
	if err := c.confirmSync(second.Preview, false); err == nil {
		t.Fatal("a preview of other lists was confirmed")
	}
	c.run()
	if p := c.status().Preview; p == nil || p.Here != second.Status.Preview.Here+1 {
		t.Fatalf("%+v", c.status())
	}
	if err := c.confirmSync(c.sync.view.Peek().Preview, false); err != nil {
		t.Fatal(err)
	}
}

// shown is an app with a deletion to confirm.
func shownDelete(t *testing.T) *synced {
	t.Helper()
	c := on(t)
	if err := c.askSyncDelete(); err != nil {
		t.Fatal(err)
	}
	c.run()
	if d := c.status().Delete; d == nil || d.Stage != syncer.DeleteShown {
		t.Fatalf("%+v", c.status())
	}
	return c
}

func TestDeletingTheAccountsList(t *testing.T) {
	c := shownDelete(t)
	n := c.sync.view.Peek().Delete
	if err := c.confirmSyncDelete(n); err != nil {
		t.Fatal(err)
	}
	if err := c.confirmSyncDelete(n); err == nil {
		t.Fatal("confirmed twice")
	}
	c.closeSyncDelete()
	c.run()
	if _, _, state := c.cloud.srv.Stored(syncMark); state != syncfake.Deleted {
		t.Fatal(state, c.cloud.asked)
	}
	c.is(syncer.Deleted, "")

	// Not written down: nothing is sent, and it stays to be confirmed.
	c = shownDelete(t)
	dir := c.data.Dir()
	state := filepath.Join(dir, syncer.File)
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	n = c.sync.view.Peek().Delete
	if err := c.confirmSyncDelete(n); err == nil {
		t.Fatal("deleted unrecorded")
	}
	if v := c.sync.view.Peek(); v.Delete == n || c.cloud.sent(http.MethodDelete) != 0 {
		t.Fatal(v, c.cloud.asked)
	}
	if err := c.confirmSyncDelete(n); err == nil {
		t.Fatal("the old button")
	}

	for name, watching := range map[string]bool{"looked at": true, "closed": false} {
		c = shownDelete(t)
		release := c.cloud.stall()
		if err := c.confirmSyncDelete(c.sync.view.Peek().Delete); err != nil {
			t.Fatal(err)
		}
		c.fire()
		<-c.cloud.reached
		c.elsewhere(func(l *watch.List) { l.Stocks = append(l.Stocks, "sh600000") })
		if !watching {
			c.closeSyncDelete()
		}
		release()
		c.run()
		d := c.status().Delete
		if watching != (d != nil && d.Stage == syncer.DeleteShown) {
			t.Error(name, d)
		}
		c.is(syncer.Off, "")
	}

	c = shownDelete(t)
	n = c.sync.view.Peek().Delete
	c.pass(5 * time.Minute)
	if c.status().Delete != nil || c.confirmSyncDelete(n) == nil {
		t.Fatal("outlived its time", c.status())
	}

	for name, end := range map[string]func(c *synced){
		"closed": func(c *synced) { c.closeSyncDelete() },
		"veiled": func(c *synced) { c.data.Plain = false; c.applyLook() },
	} {
		c = shownDelete(t)
		end(c)
		c.run()
		if c.status().Delete != nil {
			t.Error(name)
		}
	}
}

func TestNoSavedFileWritesOverTheData(t *testing.T) {
	c := newSynced(t)
	dir := c.data.Dir()
	c.write()
	out := t.TempDir()
	links := t.TempDir()
	alias := filepath.Join(links, "alias")
	var protected []string
	for _, name := range []string{"data.json", "data.json.bak", "DATA.JSON", "sync.json", "sync.json.123.tmp",
		"data.json.before-import-20270101-000000", "data.json.damaged-1"} {
		protected = append(protected, filepath.Join(dir, name))
	}
	if err := os.Symlink(dir, alias); err == nil {
		protected = append(protected, filepath.Join(alias, "data.json"), filepath.Join(alias, "sync.json"))
		// A link to a file not there yet.
		dangling := filepath.Join(out, "innocent.txt")
		if err := os.Symlink(filepath.Join(dir, "sync.json"), dangling); err != nil {
			t.Fatal(err)
		}
		protected = append(protected, dangling)
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	hard := filepath.Join(out, "other-name.json")
	if err := os.Link(filepath.Join(dir, "data.json"), hard); err != nil {
		t.Fatal(err)
	}
	for _, path := range append(protected, hard) {
		if !c.protectedSave(path) {
			t.Error("open:", path)
		}
	}
	for _, path := range []string{"", filepath.Join(out, "data.json"), filepath.Join(out, "probelet.json"),
		filepath.Join(dir, "probelet-config.json")} {
		if c.protectedSave(path) {
			t.Error("held:", path)
		}
	}
	// Opening is as it was: a copy kept aside may be picked.
	if c.protected(filepath.Join(dir, "data.json.damaged-1")) {
		t.Error("cannot be opened")
	}
	was, err := os.ReadFile(filepath.Join(dir, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	save := askSave
	t.Cleanup(func() { askSave = save })
	askSave = func(mygo.SaveDialogOptions) (string, error) { return filepath.Join(dir, "data.json"), nil }
	for _, export := range []func(){c.exportBackup, c.exportLogs} {
		export()
		c.posting()
	}
	if now, err := os.ReadFile(filepath.Join(dir, "data.json")); err != nil || !bytes.Equal(was, now) {
		t.Fatal("written over", err)
	}
}

func TestQuittingWaitsForTheRequestAndTakesNothing(t *testing.T) {
	for name, deaf := range map[string]bool{"one that is given up": false, "one that is not": true} {
		c, release := held(t)
		c.cloud.mu.Lock()
		c.cloud.deaf = deaf
		c.cloud.mu.Unlock()
		if deaf {
			// Held anew, as the first was before it was told to be deaf.
			release()
			c.run()
			c.clock = c.clock.Add(31 * time.Minute)
			release = c.cloud.stall()
			c.syncSoon()
			c.fire()
			<-c.cloud.reached
		}
		var let atomic.Bool
		free := release
		release = sync.OnceFunc(func() { let.Store(true); free() })
		if deaf {
			time.AfterFunc(100*time.Millisecond, release)
		}
		n := c.cloud.requests()
		c.quit()
		if deaf != let.Load() {
			t.Error(name, "waited", let.Load())
		}
		was := c.status()
		c.posting() // the answer, which comes too late
		c.sync.cancel = nil
		c.syncSoon()
		c.fire()
		if c.cloud.requests() != n || c.status().Mode != was.Mode {
			t.Error(name, c.cloud.asked)
		}
	}
}

// row is where the row of code is in the window.
func row(t *testing.T, tt *ui.Tester, code string) ui.Point {
	t.Helper()
	r, ok := tt.Find(code)
	if !ok {
		t.Fatal(tt.Texts())
	}
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

// windowed is a synced app with its window open, a minute after anything was
// touched.
func windowed(t *testing.T) (*synced, *ui.Tester) {
	t.Helper()
	c := on(t)
	c.closeDetail()
	tt := ui.NewTester(c.mainView, 980, 900)
	tt.Advance(time.Second)
	c.clock = c.clock.Add(time.Minute)
	return c, tt
}

func TestARowHeldDownIsNotMovedFromUnderThePointer(t *testing.T) {
	c, tt := windowed(t)
	at := row(t, tt, "hk00700")
	tt.Press(at, 0)
	c.elsewhere(func(l *watch.List) { slices.Reverse(l.Stocks) })
	c.read()
	was := c.data.Stocks[0]
	if was != "sh600519" {
		t.Fatal("moved while held", c.data.Stocks)
	}
	tt.Release(at)
	c.closeDetail()
	c.pass(2 * time.Minute)
	if c.data.Stocks[0] == was {
		t.Fatal("never moved", c.data.Stocks, c.status())
	}
}

func TestARowMenuDoesNotBringBackWhatASyncTookAway(t *testing.T) {
	c, tt := windowed(t)
	c.change(func(d *store.Data) error { d.Panel = []string{"sh600519"}; return nil })
	c.run()
	tt.Advance(time.Second)
	c.clock = c.clock.Add(time.Minute)
	if err := tt.RightClick("hk00700"); err != nil {
		t.Fatal(err)
	}
	c.clock = c.clock.Add(time.Minute)
	c.elsewhere(func(l *watch.List) {
		l.Stocks = slices.DeleteFunc(l.Stocks, func(code string) bool { return code == "hk00700" })
	})
	c.read()
	if slices.Contains(c.data.Codes(), "hk00700") {
		t.Fatal(c.data.Codes(), c.status())
	}
	if err := tt.Click(c.look().Words().ShowInPanel); err != nil {
		t.Log("the menu went with its row:", err)
	}
	tt.Advance(time.Second)
	if slices.Contains(c.data.Panel, "hk00700") {
		t.Fatal(c.data.Panel)
	}
}

func TestEnterAddsToTheGroupShownThoughItMoved(t *testing.T) {
	c, tt := groups(t)
	c.edit.filter.Set("g0")
	tt.Advance(time.Second)
	if err := tt.Click(c.look().Words().Search); err != nil {
		t.Fatal(err)
	}
	c.edit.query.Set("110011")
	c.edit.matches.Set([]quote.Match{{Code: "110011", Name: "基金", Fund: true}})
	tt.Advance(time.Second)
	c.elsewhere(swapGroups)
	c.read()
	if c.edit.query.Peek() != "110011" {
		t.Fatal("the search was lost")
	}
	tt.Advance(time.Second)
	tt.KeyPress(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if i := slices.IndexFunc(c.data.FundGroups, func(g store.Group) bool { return slices.Contains(g.Codes, "110011") }); i < 0 ||
		c.data.FundGroups[i].Name != "甲" {
		t.Fatal(c.data.FundGroups)
	}
}

func TestTheSettingsStayAsLeftThroughASync(t *testing.T) {
	c := on(t)
	c.openSettings()
	c.edit.mode.Set(1)
	c.edit.alerting.Set(false)
	c.clock = c.clock.Add(time.Minute)
	c.elsewhere(func(l *watch.List) { l.Stocks = append(l.Stocks, "sh600000") })
	c.read()
	if !slices.Contains(c.data.Stocks, "sh600000") || !c.edit.settings.Peek() || c.edit.alerting.Peek() {
		t.Fatal(c.data.Stocks, c.status())
	}
	c.applySettings()
	if !slices.Contains(c.data.Stocks, "sh600000") || !c.data.Alerts.Off {
		t.Fatal(c.data.Stocks)
	}
}

func TestASwapThatFailsChangesNothing(t *testing.T) {
	c := on(t)
	blocked := filepath.Join(c.data.Dir(), "data.json")
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	before := c.saved.Peek()
	was, shown, n := c.data.Codes(), before.Codes(), c.swapped.Peek()
	c.elsewhere(func(l *watch.List) { l.Stocks = append(l.Stocks, "sh600000") })
	c.read()
	after := c.saved.Peek()
	if !slices.Equal(c.data.Codes(), was) || !slices.Equal(after.Codes(), shown) || c.swapped.Peek() != n {
		t.Fatal(c.data.Codes())
	}
}

func TestUndoingARestoreStopsTheSyncToo(t *testing.T) {
	c := on(t)
	if err := c.replace("restore", func(d *store.Data) { d.Stocks = []string{"sh600000"} }); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.clock = c.clock.Add(time.Minute)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.run()
	if err := c.confirmSync(c.sync.view.Peek().Preview, false); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.is(syncer.On, "")
	c.undo.Set(&undone{store.Data{Stocks: []string{"sh600001"}}, editable(c.data.Data), c.clock})
	c.undoRestore()
	c.run()
	c.is(syncer.Confirm, syncer.Restored)
}

func TestALargeDeletionIsApprovedAsShown(t *testing.T) {
	c := on(t)
	c.elsewhere(func(l *watch.List) { l.Stocks, l.Top, l.Groups = []string{"sh600519"}, nil, nil })
	c.read()
	ask := c.status().Ask
	if ask == nil {
		t.Fatalf("%+v", c.status())
	}
	n := c.sync.view.Peek().Ask
	if c.approveSync(n-1) == nil || c.refuseSync(n-1) == nil {
		t.Fatal("another number worked")
	}
	if err := c.approveSync(n); err != nil {
		t.Fatal(err)
	}
	if c.approveSync(n) == nil {
		t.Fatal("approved twice")
	}
	c.run()
	if len(c.data.Stocks) != 1 {
		t.Fatal(c.data.Stocks, c.status())
	}
}

func TestWhatIsKeptIsToldAndSyncedAgain(t *testing.T) {
	c := on(t)
	c.change(func(d *store.Data) error { d.SetHolding("hk00700", store.Holding{Quantity: 1, Cost: 1}); return nil })
	c.run()
	c.elsewhere(func(l *watch.List) {
		l.Stocks = slices.DeleteFunc(l.Stocks, func(code string) bool { return code == "hk00700" })
	})
	c.read()
	if !c.keptCode("hk00700") || !slices.Equal(c.status().Kept, []string{"hk00700"}) {
		t.Fatalf("%+v", c.status())
	}
	if err := c.readKept([]string{"hk00700"}); err != nil {
		t.Fatal(err)
	}
	if len(c.status().Kept) != 0 || !c.keptCode("hk00700") {
		t.Fatalf("%+v", c.status())
	}
	if err := c.resumeKept("hk00700"); err != nil {
		t.Fatal(err)
	}
	c.run()
	c.pass(6 * time.Second)
	if !slices.Contains(c.list().Stocks, "hk00700") {
		t.Fatal(c.list(), c.status())
	}
	if underway, err := c.disableSync(); err != nil || underway {
		t.Fatal(underway, err)
	}
	c.run()
	c.is(syncer.Off, "")
}
