package syncer

// The counterexamples of the review of this package, each of which once lost,
// brought back or sent what it should not have.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

func TestDataLostAsTheStateCannotBeWritten(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	for _, f := range []string{"data.json", "data.json.bak"} {
		if err := os.Remove(filepath.Join(a.dir, f)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	down := true
	failing(t, func() bool { return down })
	a.open()
	down = false
	a.open()
	a.run()
	w.cloud("a", "b")
}

func TestSignOutAfterAnExpiryThatCannotBeWritten(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	a.e.Account(signedOut(account.Expired), w.now)
	down := true
	failing(t, func() bool { return down })
	a.signIn(me)
	a.e.SignOut()
	a.e.Account(signedOut(account.NoFailure), w.now)
	down = false
	a.open()
	a.e.Account(signedOut(account.NoFailure), w.now)
	a.add("x")
	a.signIn(me)
	a.run()
	w.cloud("a", "b")
}

func TestApprovedAndThenNotWritten(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b", "c", "d", "e", "f")
	a.set("a")
	a.later()
	if err := a.e.Approve(w.now); err != nil {
		t.Fatal(err)
	}
	down := true
	failing(t, func() bool { return down })
	a.run()
	a.set("a", "b", "c", "d", "e", "f")
	down = false
	a.later()
	w.cloud("a", "b", "c", "d", "e", "f")
}

func TestOneOfTwoBaselinesTooBig(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a")
	// Two codes of this length are more than a list may take.
	long, other := "usr_"+strings.Repeat("x", 9000), "usr_"+strings.Repeat("y", 9000)
	x := func(d *store.Data) { add(d, long) }
	a.edit(x)
	a.enable()
	w.cloud("a", long)
	a.set("a")
	lose(w)
	w.now = w.now.Add(batch)
	a.run()
	if a.e.s.Send == nil {
		t.Fatal("nothing pending")
	}
	a.edit(x)
	b, err := watch.Encode(watch.List{Stocks: []string{full("a"), other}})
	if err != nil {
		t.Fatal(err)
	}
	w.srv.Store(me, b)
	a.later()
	a.has("a", long)
	if s := a.e.Status(); s.Why != TooBig || a.e.s.Send == nil {
		t.Errorf("%+v", s)
	}
}

func TestAskedWhileAReadIsOut(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	w.now = w.now.Add(every)
	job, _ := a.next()
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.e.Done(job.Run(t.Context(), a.d), w.now)
	a.run()
	if a.e.Status().Delete == nil {
		t.Fatal("the question was lost")
	}
}

func TestSendNamingNoVersionOverABase(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	s := a.e.s
	s.Send = &sending{Body: s.Base}
	if err := save(a.dir, s); err != nil {
		t.Fatal(err)
	}
	w.srv = syncfake.New()
	w.srv.Admit("token-me", me)
	a.d.srv = w.srv
	a.open()
	a.later()
	if _, st := w.list(); st == syncfake.Present || a.e.Status().Why != Damaged {
		t.Fatal("made again", a.e.Status())
	}
}

func TestPreviewOutAsADamagedStateIsRestoredOver(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	if err := os.WriteFile(filepath.Join(a.dir, File), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.open()
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	job, _ := a.next()
	a.restore("x")
	a.e.Done(job.Run(t.Context(), a.d), w.now)
	if a.e.Status().Preview != nil {
		t.Fatal("a preview from before the restore")
	}
}

func TestWaitOutlastsAPause(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	w.now = w.now.Add(every)
	job, _ := a.next()
	w.srv.Next("GET", syncfake.Fault{Status: 429, RetryAfter: "7200"})
	result := job.Run(t.Context(), a.d)
	a.e.Account(account.Status{State: account.Unreadable}, w.now)
	a.e.Done(result, w.now)
	a.resume()
	if job, _ := a.next(); job != nil {
		t.Fatal("asked within the two hours")
	}
	// It is the one account's: another is not held by it, nor frees it.
	a.signIn(other)
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	if job, _ := a.next(); job == nil {
		t.Fatal("another account held")
	} else {
		a.e.Done(job.Run(t.Context(), a.d), w.now)
	}
	a.signIn(me)
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	if job, _ := a.next(); job != nil {
		t.Fatal("asked within the two hours")
	}
}

func TestFailuresCountUntilBothAgree(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	a.add("x")
	a.d.cut, a.d.cutting = 3, "PUT"
	w.now = w.now.Add(batch)
	a.run()
	w.now = w.now.Add(shortest)
	a.run()
	if got := a.e.Status().Wait.Sub(w.now); got < 2*shortest {
		t.Fatalf("the second wait is %v", got)
	}
}

// What is kept and cannot be written is not claimed, and a code deleted and
// added again meanwhile is the user's own.
func TestKeptWhileOwed(t *testing.T) {
	w, a, b := held(t)
	written := 0
	down := false
	failing(t, func() bool { written++; down = down || written == 2; return down })
	a.run()
	if s := a.e.Status(); len(s.Kept) != 0 || s.Why != NotSaved || !s.Unsent {
		t.Fatalf("%+v", s)
	}
	a.del("h")
	a.add("h")
	down = false
	a.later()
	a.confirm()
	a.later()
	b.later()
	w.cloud("a", "d", "e", "h")
}
