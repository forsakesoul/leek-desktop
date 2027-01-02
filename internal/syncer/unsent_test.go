package syncer

import (
	"context"
	"net/http"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncfake"
)

// both is what the two changes come to, put together without asking.
func both(w *world, a *pc) {
	w.t.Helper()
	a.later()
	a.later()
	a.has("a", "x", "y")
	w.cloud("a", "x", "y")
	if s := a.e.Status(); s.Mode != On || s.Unsent {
		w.t.Errorf("%+v", s)
	}
}

// changed is a with x added and not yet sent, and another computer's y stored.
func changed(t *testing.T) (*world, *pc) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	w.now = w.now.Add(batch)
	return w, a
}

func stillUnsent(a *pc) {
	a.w.t.Helper()
	if s := a.e.Status(); s.Mode != On || !s.Unsent {
		a.w.t.Errorf("%+v", s)
	}
}

func TestOfflineChangeIsNotUncertain(t *testing.T) {
	w, a := changed(t)
	a.d.cut = 1 << 20
	a.run()
	stillUnsent(a)
	w.put("a", "y")
	a.later()
	stillUnsent(a)
	// Closed and opened meanwhile, it is still to go.
	a.open()
	a.run()
	stillUnsent(a)
	a.d.cut = 0
	both(w, a)
}

func TestNotDoneIsNotUncertain(t *testing.T) {
	for name, c := range map[string]struct {
		fault syncfake.Fault
		mode  Mode
	}{
		"401":                    {syncfake.Fault{Status: 401}, On},
		"429":                    {syncfake.Fault{Status: 429}, On},
		"503 with Retry-After":   {syncfake.Fault{Status: 503, RetryAfter: "90"}, On},
		"503 without":            {syncfake.Fault{Status: 503}, Confirm},
		"500":                    {syncfake.Fault{Status: 500}, Confirm},
		"the connection is lost": {syncfake.Fault{Drop: true}, Confirm},
	} {
		t.Run(name, func(t *testing.T) {
			w, a := changed(t)
			w.srv.Next(http.MethodPut, c.fault)
			a.run()
			w.put("a", "y")
			stillUnsent(a)
			if c.mode == On {
				a.w.now = a.w.now.Add(2 * time.Hour)
				both(w, a)
				return
			}
			a.later()
			a.later()
			if s := a.e.Status(); s.Mode != Confirm {
				t.Errorf("%+v", s)
			}
		})
	}
}

// What was sent once with no telling stays uncertain, whatever comes of sending
// it again.
func TestResendNotThroughStaysUncertain(t *testing.T) {
	w, a := changed(t)
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	a.run()
	a.d.cut, a.d.cutting = 1, http.MethodPut
	a.later() // read as it was, send again, not through
	if a.d.cut != 0 {
		t.Fatal("not sent again")
	}
	w.put("a", "y")
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Uncertain {
		t.Errorf("%+v", s)
	}
}

func TestFirstUploadNotThrough(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a", "x")
	a.d.cut, a.d.cutting = 1, http.MethodPut
	a.enable()
	stillUnsent(a)
	// Where there was nothing there is a list now, which was not seen.
	w.put("a", "y")
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Changed {
		t.Fatalf("%+v", s)
	}
	a.has("a", "x")
	w.cloud("a", "y")
	a.enable()
	both(w, a)
}

// The sign-in runs out under the first sending, which never left.
func TestSignInRunsOutBeforeSending(t *testing.T) {
	w, a := changed(t)
	job, _ := a.next()
	if job == nil || job.req.Method != http.MethodPut {
		t.Fatalf("%+v", job)
	}
	a.e.Account(signedOut(account.Expired), w.now)
	a.e.Done(job.Run(context.Background(), ran{account.Expired}), w.now)
	if a.e.s.Send != nil {
		t.Error("taken for sent")
	}
}

func TestNoWakingInThePast(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	w.now = w.now.Add(batch)
	a.run()
	w.srv.Next(http.MethodGet, syncfake.Fault{Body: []byte(`{}`)})
	a.later()
	if s := a.e.Status(); s.Why != RemoteInvalid {
		t.Fatalf("%+v", s)
	}
	a.add("z")
	w.now = w.now.Add(2 * batch)
	a.run()
}

// A deletion waiting its turn is not to be taken over.
func TestQueuedDeletionStays(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	// Confirmed and not yet sent.
	if err := a.e.Delete(a.w.now); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"Preview": a.e.Preview(), "Fetch": a.e.Fetch(), "AskDelete": a.e.AskDelete(), "Decline": a.e.Decline(),
	} {
		if err != ErrNotNow {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := a.e.Disable(); err != ErrNotNow {
		t.Error("Disable", err)
	}
	for range 5 {
		a.later()
	}
	if _, _, state := w.srv.Stored(me); state != syncfake.Deleted || a.e.Status().Mode != Deleted {
		t.Errorf("%v %+v", state, a.e.Status())
	}
}

// Data replaced, the deletion still waiting is given up.
func TestQueuedDeletionIsGivenUp(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if err := a.e.Delete(a.w.now); err != nil {
		t.Fatal(err)
	}
	a.restore("a")
	a.later()
	if s := a.e.Status(); s.Mode != Off || s.Why != "" {
		t.Errorf("%+v", s)
	}
	w.cloud("a")
}
