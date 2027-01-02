package syncer

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
)

func TestLargeDeletionsAsk(t *testing.T) {
	six := []string{"a", "b", "c", "d", "e", "f"}
	for name, c := range map[string]struct {
		start, then []string
		ask         bool
	}{
		"six for six":   {six, []string{"g", "h", "i", "j", "k", "l"}, true},
		"emptied":       {[]string{"a", "b"}, []string{}, true},
		"four of five":  {six[:5], []string{"a"}, true},
		"half of six":   {six, []string{"a", "b", "c"}, false},
		"three of four": {six[:4], []string{"a"}, false},
	} {
		for _, side := range []string{"the account's", "here"} {
			t.Run(name+", "+side, func(t *testing.T) {
				w := newWorld(t)
				a, b := w.pair(c.start...)
				b.set(c.then...)
				// What this computer sends takes from the account; what it
				// reads takes from here.
				if side == "the account's" {
					b.later()
					if got := b.e.Status().Ask != nil; got != c.ask {
						t.Fatalf("%+v", b.e.Status())
					}
					if c.ask {
						w.cloud(c.start...)
						if err := b.e.Approve(w.now); err != nil {
							t.Fatal(err)
						}
						b.run()
					}
					w.cloud(c.then...)
					return
				}
				w.put(c.then...)
				a.later()
				if got := a.e.Status().Ask != nil; got != c.ask {
					t.Fatalf("%+v", a.e.Status())
				}
				if !c.ask {
					a.has(c.then...)
					return
				}
				a.has(c.start...)
				// Nothing else gets past it.
				before := requests(w)
				a.e.Opened(w.now.Add(time.Hour))
				a.add("z")
				a.later()
				a.later()
				if requests(w) != before || a.e.Status().Ask == nil {
					t.Fatalf("%d, %+v", requests(w)-before, a.e.Status())
				}
				a.del("z")
				if err := a.e.Approve(w.now); err != nil {
					t.Fatal(err)
				}
				a.run()
				a.has(c.then...)
			})
		}
	}
}

func TestApprovalIsForWhatWasShown(t *testing.T) {
	six := []string{"a", "b", "c", "d", "e", "f"}
	for name, change := range map[string]func(w *world, a *pc){
		"the account":    func(w *world, _ *pc) { w.put("a", "b") },
		"the same again": func(w *world, _ *pc) { w.put("a") },
		"the lists here": func(_ *world, a *pc) { a.add("z") },
		"a holding": func(_ *world, a *pc) {
			a.edit(func(d *store.Data) { d.SetHolding(full("b"), store.Holding{Quantity: 1, Cost: 1}) })
		},
		"the sort": func(_ *world, a *pc) { a.edit(func(d *store.Data) { d.Sort = "low" }) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			a, _ := w.pair(six...)
			w.put("a")
			a.later()
			if a.e.Status().Ask == nil {
				t.Fatal("not asked")
			}
			change(w, a)
			if err := a.e.Approve(w.now); err != nil {
				t.Fatal(err)
			}
			a.run()
			if a.e.Status().Ask == nil {
				t.Fatalf("not asked again: %+v", a.e.Status())
			}
			if !slices.Contains(a.s.Stocks, full("f")) {
				t.Error("deleted")
			}
		})
	}
}

func TestRefused(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	w.put()
	a.later()
	if err := a.e.Refuse(); err != nil {
		t.Fatal(err)
	}
	a.later()
	a.has("a", "b")
	if s := a.e.Status(); s.Mode != Off || s.Ask != nil {
		t.Errorf("%+v", s)
	}
}

func TestReplacedDataStopsFirst(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	a.restore("a")
	before := requests(w)
	a.later()
	a.open()
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Restored || requests(w) != before {
		t.Fatalf("%d, %+v", requests(w)-before, s)
	}
	// Looked at and confirmed, the two are put together.
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if p := a.e.Status().Preview; p == nil || p.Here != 1 || p.There != 2 || p.AfterTogether != 2 {
		t.Fatalf("%+v", p)
	}
	if err := a.e.Enable(false, w.now); err != nil {
		t.Fatal(err)
	}
	a.run()
	a.has("a", "b")
}

// The state cannot be written as the data is replaced: the Link gone with the
// data stops the sync all the same.
func TestRestoreThatCannotBeRecorded(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	down := false
	failing(t, func() bool { return down })
	down = true
	a.restore("a")
	down = false
	a.open() // without what was owed
	before := requests(w)
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Restored || requests(w) != before {
		t.Fatalf("%d, %+v", requests(w)-before, s)
	}
	w.cloud("a", "b")
}

func TestDataFileGone(t *testing.T) {
	for _, backup := range []bool{false, true} {
		w := newWorld(t)
		a, _ := w.pair("a", "b")
		a.add("c") // so that there is a backup
		a.later()
		gone := []string{"data.json"}
		if !backup {
			gone = append(gone, "data.json.bak")
		}
		for _, f := range gone {
			if err := os.Remove(filepath.Join(a.dir, f)); err != nil {
				t.Fatal(err)
			}
		}
		// Closed and opened twice over with nothing written down.
		down := true
		failing(t, func() bool { return down })
		a.open()
		down = false
		a.open()
		before := requests(w)
		a.later()
		want := Confirm
		if backup {
			want = On // and waiting: the file is yet to be dealt with
		}
		if s := a.e.Status(); s.Mode != want || requests(w) != before {
			t.Fatalf("%v: %+v", backup, s)
		}
		if backup {
			a.e.Invalidate()
			if err := a.s.Restore(); err != nil {
				t.Fatal(err)
			}
			a.later()
			if s := a.e.Status(); s.Mode != Confirm || requests(w) != before {
				t.Fatalf("%+v", s)
			}
		}
		w.cloud("a", "b", "c")
	}
}

func signedOut(f account.Failure) account.Status {
	return account.Status{State: account.SignedOut, Failure: f}
}

func TestSignInRunsOut(t *testing.T) {
	w := newWorld(t)
	a, b := w.pair("a")
	a.e.Account(signedOut(account.Expired), w.now)
	before := requests(w)
	a.add("b")
	a.later()
	// The same account again is still another sign-in.
	a.signIn(me)
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != SignedInAgain || requests(w) != before {
		t.Fatalf("%d, %+v", requests(w)-before, s)
	}
	a.enable()
	w.cloud("a", "b")
	b.later()
	b.has("a", "b")
}

func TestSignedOut(t *testing.T) {
	for name, c := range map[string]struct {
		state, link bool // which of the two cannot be written
		mode        Mode
	}{
		"recorded":      {mode: Unasked},
		"state lost":    {state: true, mode: Confirm},
		"link lost":     {link: true, mode: Unasked},
		"neither write": {state: true, link: true, mode: Confirm},
	} {
		w := newWorld(t)
		a, _ := w.pair("a", "b")
		down := c.state
		failing(t, func() bool { return down })
		a.nolink = c.link
		a.e.SignOut()
		a.e.Account(signedOut(account.NoFailure), w.now)
		down, a.nolink = false, false
		before := requests(w)
		a.open()
		a.e.Account(signedOut(account.NoFailure), w.now)
		a.del("b")
		a.signIn(me)
		a.later()
		if s := a.e.Status(); s.Mode != c.mode || requests(w) != before {
			t.Errorf("%s: %+v, %d", name, s, requests(w)-before)
		}
		w.cloud("a", "b")
	}
}

// Closing is done once either the state or the data says so.
func TestClosingThatCannotBeRecorded(t *testing.T) {
	for name, c := range map[string]struct{ state, link, closed bool }{
		"state":   {state: true, closed: true},
		"link":    {link: true, closed: true},
		"neither": {state: true, link: true},
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		down := c.state
		failing(t, func() bool { return down })
		a.nolink = c.link
		_, err := a.e.Disable()
		if c.closed != (err == nil) || !c.closed && !errors.Is(err, ErrNotSaved) {
			t.Fatal(name, err)
		}
		// Closed or not, this run does no more.
		before := requests(w)
		a.add("q")
		a.later()
		if s := a.e.Status(); s.Mode != Off || requests(w) != before {
			t.Errorf("%s: %+v", name, s)
		}
		down, a.nolink = false, false
		if !c.closed {
			if _, err := a.e.Disable(); err != nil {
				t.Fatal(name, err)
			}
		}
		a.open()
		a.later()
		if requests(w) != before {
			t.Errorf("%s: on again: %+v", name, a.e.Status())
		}
		w.cloud("a")
	}
}

func TestStoreThatDoesNotSay(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	for _, state := range []account.State{account.Unreadable, account.Uncleared} {
		a.e.Account(account.Status{State: state}, w.now)
		before := requests(w)
		a.later()
		if requests(w) != before || a.e.Status().Mode != On {
			t.Fatalf("%+v", a.e.Status())
		}
	}
	a.resume()
	a.add("b")
	a.later()
	w.cloud("a", "b")
}

func TestAnotherAccount(t *testing.T) {
	w, a, _ := held(t)
	a.run()
	if !a.e.Kept(full("h")) {
		t.Fatal("not kept")
	}
	a.signIn(other)
	before := requests(w)
	a.later()
	if s := a.e.Status(); s.Mode != Unasked || a.e.Kept(full("h")) || requests(w) != before {
		t.Fatalf("%+v", s)
	}
	a.signIn(me)
	a.later()
	if a.e.Status().Mode != Unasked || requests(w) != before {
		t.Error("what was the first account's is back")
	}
}

// A request is still out when the same account signs in again.
func TestLateAnswers(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		w := newWorld(t)
		a, b := w.pair("a")
		if method == http.MethodPut {
			a.add("x")
			w.now = w.now.Add(batch)
		} else {
			b.add("y")
			b.later()
			w.now = w.now.Add(31 * time.Minute)
		}
		job, _ := a.next()
		if job == nil || job.req.Method != method {
			t.Fatalf("%+v", job)
		}
		result := job.Run(t.Context(), a.d)
		a.signIn(me)
		a.e.Done(result, w.now)
		if method == http.MethodGet && slices.Contains(a.s.Stocks, full("y")) {
			t.Error("a late answer was taken in")
		}
		before := requests(w)
		a.later()
		if s := a.e.Status(); s.Mode != Confirm || requests(w) != before {
			t.Errorf("%s: %+v", method, s)
		}
		a.enable()
		b.later()
		a.has(b.s.Codes()...)
	}
}

func TestNoRequestUnlessTurnedOn(t *testing.T) {
	w := newWorld(t)
	never := w.pc()
	declined := w.pc()
	if err := declined.e.Decline(); err != nil {
		t.Fatal(err)
	}
	off, _ := w.pair("a")
	if _, err := off.e.Disable(); err != nil {
		t.Fatal(err)
	}
	before := requests(w)
	for _, c := range []*pc{never, declined, off} {
		c.add("q")
		c.e.Opened(w.now.Add(time.Hour))
		c.later()
		c.open()
		c.later()
	}
	if requests(w) != before {
		t.Error(w.srv.Seen()[before:])
	}
}

func TestTimes(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	count := func(f func()) int {
		before := requests(w)
		f()
		a.run()
		return requests(w) - before
	}
	if n := count(func() { w.now = w.now.Add(4 * time.Minute); a.e.Opened(w.now) }); n != 0 {
		t.Error("read on opening within 5 minutes")
	}
	if n := count(func() { w.now = w.now.Add(2 * time.Minute); a.e.Opened(w.now) }); n != 1 {
		t.Error("no read on opening", n)
	}
	if n := count(func() { w.now = w.now.Add(30 * time.Minute) }); n != 1 {
		t.Error("no read every 30 minutes", n)
	}
	a.add("b")
	a.add("c")
	if n := count(func() { w.now = w.now.Add(batch - time.Second) }); n != 0 {
		t.Error("sent before the batch")
	}
	if n := count(func() { w.now = w.now.Add(time.Second) }); n != 1 {
		t.Error("one upload", n)
	}
	// Saved with nothing of the lists changed.
	a.edit(func(d *store.Data) { d.Theme = "x" })
	if n := count(func() { w.now = w.now.Add(batch) }); n != 0 {
		t.Error("sent the same", n)
	}
}

func TestCooldown(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Next(http.MethodGet, syncfake.Fault{Status: 429, RetryAfter: "7200"})
	a.later()
	if a.e.Status().Why != Limited {
		t.Error(a.e.Status())
	}
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	before := requests(w)
	a.signIn(me) // no way round it
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		a.later()
	}
	if requests(w) != before || !a.e.Status().Wait.After(w.now) {
		t.Fatalf("%d %+v", requests(w)-before, a.e.Status())
	}
	a.later()
	a.later()
	if requests(w) == before {
		t.Error("never again")
	}
}

func TestSecondRefusalAndNoAccess(t *testing.T) {
	for name, c := range map[string]func(w *world, a *pc){
		"401":       func(w *world, _ *pc) { w.srv.Next(http.MethodGet, syncfake.Fault{Status: 401}) },
		"no access": func(_ *world, a *pc) { a.d.err = account.ErrNoAccess },
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		c(w, a)
		a.later()
		a.d.err = nil
		before := requests(w)
		a.later()
		if requests(w) != before {
			t.Error(name, "asked within the hour")
		}
		a.later()
		if requests(w) == before {
			t.Error(name, "never again")
		}
	}
}

func TestFailuresWaitLonger(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.now = w.now.Add(time.Hour)
	a.d.err = account.ErrNoAnswer
	var waits []time.Duration
	for range 7 {
		a.one()
		_, wake := a.next()
		waits = append(waits, wake.Sub(w.now))
		w.now = wake
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
	for i := range want {
		want[i] *= time.Minute
	}
	if !slices.Equal(waits, want) {
		t.Error(waits)
	}
}

// An upload that keeps failing waits longer too, though the read before each
// goes well.
func TestResendingWaitsLonger(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("b")
	for range 4 {
		w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	}
	w.now = w.now.Add(batch)
	var waits []time.Duration
	for range 4 {
		a.run()
		wait := a.e.Status().Wait.Sub(w.now)
		waits = append(waits, wait)
		w.now = w.now.Add(wait)
	}
	if !slices.Equal(waits, []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute}) {
		t.Error(waits)
	}
	a.later()
	w.cloud("a", "b")
}

func TestPreconditionAlwaysFailing(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("b")
	for range 10 {
		w.srv.Next(http.MethodPut, syncfake.Fault{Status: 412})
	}
	before := requests(w)
	w.now = w.now.Add(batch)
	a.run()
	if n := requests(w) - before; n > 2*reads || a.e.Status().Wait.IsZero() {
		t.Fatal(n, a.e.Status())
	}
}

func TestBadAnswers(t *testing.T) {
	none, weak := "", `W/"x"`
	for name, c := range map[string]struct {
		method string
		fault  syncfake.Fault
		why    Why
	}{
		"no ETag":    {http.MethodGet, syncfake.Fault{ETag: &none}, Failed},
		"weak ETag":  {http.MethodGet, syncfake.Fault{ETag: &weak}, Failed},
		"newer":      {http.MethodGet, syncfake.Fault{Body: []byte(`{"version":2}`)}, RemoteNewer},
		"invalid":    {http.MethodGet, syncfake.Fault{Body: []byte(`{}`)}, RemoteInvalid},
		"too big":    {http.MethodGet, syncfake.Fault{Body: []byte(strings.Repeat(" ", 1<<16))}, RemoteTooBig},
		"upload tag": {http.MethodPut, syncfake.Fault{ETag: &none}, Failed},
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		if c.method == http.MethodPut {
			a.add("b")
		} else {
			w.put("a", "b")
		}
		w.srv.Next(c.method, c.fault)
		if c.method == http.MethodPut {
			w.now = w.now.Add(batch)
		} else {
			w.now = w.now.Add(31 * time.Minute)
		}
		before := requests(w)
		a.run()
		if s := a.e.Status(); s.Why != c.why || s.Mode != On || requests(w) != before+1 {
			t.Errorf("%s: %+v, %d", name, s, requests(w)-before)
		}
		a.later()
		a.has("a", "b")
		w.cloud("a", "b")
		if s := a.e.Status(); s.Why != "" || s.Unsent {
			t.Errorf("%s, after: %+v", name, s)
		}
	}
}

func TestConflictHere(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.edit(func(d *store.Data) { d.Stocks = append(d.Stocks, d.Stocks[0]) })
	before := requests(w)
	a.later()
	if s := a.e.Status(); s.Mode != On || s.Why != LocalInvalid || requests(w) > before+1 {
		t.Errorf("%+v", s)
	}
	w.cloud("a")
	a.set("a", "b")
	a.later()
	w.cloud("a", "b")
}

func TestListGoneFromTheAccount(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Next(http.MethodGet, syncfake.Fault{Status: 404})
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Missing {
		t.Fatalf("%+v", s)
	}
	before := requests(w)
	a.later()
	if requests(w) != before {
		t.Error("filled back in")
	}
}

func TestDeletedElsewhere(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	w.srv.Delete(me)
	a.later()
	if s := a.e.Status(); s.Mode != Deleted {
		t.Fatalf("%+v", s)
	}
	a.has("a", "b")
	// Made again only by a yes to it, over the mark that was shown.
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if err := a.e.Enable(false, w.now); !errors.Is(err, ErrNotNow) {
		t.Fatal(err)
	}
	w.srv.Delete(me) // another mark
	if err := a.e.Enable(true, w.now); err != nil {
		t.Fatal(err)
	}
	a.run()
	if _, _, state := w.srv.Stored(me); state != syncfake.Deleted || a.e.Status().Mode != Deleted {
		t.Fatal(state, a.e.Status())
	}
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if err := a.e.Enable(true, w.now); err != nil {
		t.Fatal(err)
	}
	a.run()
	w.cloud("a", "b")
}

func TestDelete(t *testing.T) {
	start := func(t *testing.T) (*world, *pc) {
		w := newWorld(t)
		a, _ := w.pair("a", "b")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if d := a.e.Status().Delete; d == nil || d.Codes != 2 {
			t.Fatalf("%+v", a.e.Status())
		}
		return w, a
	}
	state := func(w *world) syncfake.State { _, _, s := w.srv.Stored(me); return s }
	do := func(a *pc) {
		if err := a.e.Delete(a.w.now); err != nil {
			a.w.t.Fatal(err)
		}
		a.run()
	}
	t.Run("done", func(t *testing.T) {
		w, a := start(t)
		do(a)
		if a.e.Status().Mode != Deleted || state(w) != syncfake.Deleted {
			t.Errorf("%+v", a.e.Status())
		}
		a.has("a", "b")
	})
	t.Run("changed meanwhile", func(t *testing.T) {
		w, a := start(t)
		w.put("c")
		do(a)
		s := a.e.Status()
		if s.Mode != Off || state(w) != syncfake.Present || s.Delete == nil || s.Delete.Codes != 1 {
			t.Fatalf("%+v", s)
		}
		do(a)
		if state(w) != syncfake.Deleted {
			t.Error("not deleted")
		}
	})
	for name, done := range map[string]bool{"answer lost, done": true, "answer lost, not done": false} {
		t.Run(name, func(t *testing.T) {
			w, a := start(t)
			f := syncfake.Fault{Drop: true}
			if !done {
				f = syncfake.Fault{Status: 500}
			}
			w.srv.Next(http.MethodDelete, f)
			do(a)
			if s := a.e.Status(); s.Why != Unsure {
				t.Fatalf("%+v", s)
			}
			a.open()
			a.later()
			a.later()
			deletes := 0
			for _, r := range w.srv.Seen() {
				if r.Method == http.MethodDelete {
					deletes++
				}
			}
			if s := a.e.Status(); deletes != 1 || (s.Mode == Deleted) != done || !done && s.Why != Unsure {
				t.Errorf("%d, %+v", deletes, s)
			}
		})
	}
	t.Run("not recorded", func(t *testing.T) {
		w, a := start(t)
		failing(t, func() bool { return true })
		before := requests(w)
		if err := a.e.Delete(a.w.now); !errors.Is(err, ErrNotSaved) {
			t.Fatal(err)
		}
		a.run()
		if requests(w) != before {
			t.Error("sent")
		}
	})
}

func TestNewInstall(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.enable()
	if _, _, state := w.srv.Stored(me); state != syncfake.Never || a.e.Status().Mode != On {
		t.Fatalf("defaults uploaded, or not on: %+v", a.e.Status())
	}
	a.later()
	if _, _, state := w.srv.Stored(me); state != syncfake.Never {
		t.Fatal("defaults uploaded later")
	}
	a.add("z")
	a.later()
	if l, _ := w.list(); len(codes(l)) != 10 {
		t.Error(codes(l))
	}
}

func TestFetch(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(w *world, b *pc)
		taken   bool
	}{
		"new install":      {func(w *world, _ *pc) { w.put("a") }, true},
		"nothing listed":   {func(w *world, b *pc) { w.put("a"); b.set() }, true},
		"something listed": {func(w *world, b *pc) { w.put("a"); b.set("q") }, false},
		"a sort chosen":    {func(w *world, b *pc) { w.put("a"); b.set(); b.edit(func(d *store.Data) { d.Sort = "low" }) }, false},
		"an empty group":   {func(w *world, b *pc) { w.put("a"); b.set(); b.edit(func(d *store.Data) { _ = d.AddGroup("g") }) }, false},
		"account empty":    {func(w *world, _ *pc) { w.put() }, false},
		"account has none": {func(*world, *pc) {}, false},
		"account deleted":  {func(w *world, _ *pc) { w.put("a"); w.srv.Delete(me) }, false},
	} {
		w := newWorld(t)
		b := w.pc()
		c.prepare(w, b)
		was := sorted(b.s.Codes())
		if err := b.e.Fetch(); err != nil {
			t.Fatal(err)
		}
		b.run()
		s := b.e.Status()
		if got := s.Mode == On; got != c.taken {
			t.Errorf("%s: %+v", name, s)
		}
		if c.taken {
			b.has("a")
		} else if got := sorted(b.s.Codes()); got != was || s.Preview == nil {
			t.Errorf("%s: %s, %+v", name, got, s)
		}
	}
}

func TestStateFile(t *testing.T) {
	for name, c := range map[string]struct {
		content string
		why     Why
	}{
		"damaged":         {`{"version":1,`, Damaged},
		"newer":           {`{"version":2,"mode":[]}`, NewerState},
		"no such mode":    {`{"version":1,"account":"m","mode":"x"}`, Damaged},
		"on without whom": {`{"version":1,"mode":"on"}`, Damaged},
		"base alone":      {`{"version":1,"account":"m","mode":"on","base":"{}"}`, Damaged},
		"etag alone":      {`{"version":1,"account":"m","mode":"on","etag":"\"x\""}`, Damaged},
		"off with a send": {`{"version":1,"account":"m","mode":"off","send":{"body":""}}`, Damaged},
	} {
		w := newWorld(t)
		a := w.pc()
		path := filepath.Join(a.dir, File)
		if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		a.open()
		a.add("q")
		a.later()
		if s := a.e.Status(); s.Why != c.why || requests(w) != 0 {
			t.Errorf("%s: %+v", name, s)
		}
		if b, _ := os.ReadFile(path); string(b) != c.content {
			t.Errorf("%s: written over", name)
		}
		// Only a damaged one gives way, and only to the user.
		err := a.e.Preview()
		if c.why == NewerState {
			a.e.Invalidate() // which is in no one's way
			if !errors.Is(err, ErrNotNow) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		a.run()
		if err := a.e.Enable(false, w.now); err != nil {
			t.Fatal(name, err)
		}
		a.run()
		if s := a.e.Status(); s.Mode != On || s.Why != "" {
			t.Errorf("%s: %+v", name, s)
		}
	}

	// One that cannot be read.
	w := newWorld(t)
	a := w.pc()
	if err := os.Mkdir(filepath.Join(a.dir, File), 0o700); err != nil {
		t.Fatal(err)
	}
	a.open()
	if s := a.e.Status(); s.Why != Unreadable || a.e.Preview() == nil {
		t.Errorf("%+v", s)
	}

	b, _ := w.pair("a")
	path := filepath.Join(b.dir, File)
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Error(err, info.Mode())
	}
	export, err := b.s.Data.Export(w.now)
	if err != nil || strings.Contains(string(export), "mark-me") || strings.Contains(string(export), "etag") {
		t.Error(err, string(export))
	}
}

func TestPathAgrees(t *testing.T) {
	if path != syncfake.Path {
		t.Error("the two do not agree on the path")
	}
}
