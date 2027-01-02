package syncer

import (
	"errors"
	"net/http"
	"testing"

	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
)

func TestTurningOn(t *testing.T) {
	preview := func(t *testing.T) (*world, *pc) {
		w := newWorld(t)
		a := w.pc()
		a.set("a")
		if err := a.e.Preview(); err != nil {
			t.Fatal(err)
		}
		a.run()
		return w, a
	}
	t.Run("the data first", func(t *testing.T) {
		w, a := preview(t)
		a.nolink = true
		if err := a.e.Enable(false, w.now); !errors.Is(err, ErrNotSaved) || a.e.Status().Mode != Unasked {
			t.Fatal(err, a.e.Status())
		}
	})
	t.Run("the state second", func(t *testing.T) {
		w, a := preview(t)
		down := true
		failing(t, func() bool { return down })
		if err := a.e.Enable(false, w.now); !errors.Is(err, ErrNotSaved) {
			t.Fatal(err)
		}
		down = false
		before := requests(w)
		a.add("y")
		a.open()
		a.later()
		if s := a.e.Status(); s.Mode != Unasked || requests(w) != before {
			t.Errorf("%+v", s)
		}
	})
	t.Run("a sign-in from before grants", func(t *testing.T) {
		w, a := preview(t)
		a.grant = ""
		a.resume()
		if err := a.e.Preview(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if err := a.e.Enable(false, w.now); !errors.Is(err, ErrSignInAgain) || a.s.Link != "" {
			t.Fatal(err, a.s.Link)
		}
	})
}

func TestOpenSettlesNothing(t *testing.T) {
	w, a, _ := held(t)
	a.replaced = func() { panic(crash{}) }
	crashes(a.run)
	a.replaced = nil
	a.s = store.Open(a.dir)
	a.e = Open(a.dir, a)
	a.e.Saved(w.now)
	if a.e.s.Apply == nil {
		t.Fatal("settled with no one signed in")
	}
	a.resume()
	a.run()
	if a.e.s.Apply != nil || !a.e.Kept(full("h")) {
		t.Errorf("%+v", a.e.Status())
	}
}

func TestNewGrantKeepsKept(t *testing.T) {
	w, a, _ := held(t)
	a.run()
	a.signIn(me)
	if s := a.e.Status(); s.Mode != Confirm || !a.e.Kept(full("h")) {
		t.Fatalf("%+v", s)
	}
	a.enable()
	w.cloud("a", "d", "e")
}

// restarted is a with an upload of which nothing is known, the account as it
// was, and the app opened again.
func restarted(t *testing.T, before, after []string) (*world, *pc) {
	w := newWorld(t)
	a, _ := w.pair(before...)
	a.set(after...)
	w.now = w.now.Add(batch)
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	a.run()
	if s := a.e.Status(); s.Ask != nil {
		if err := a.e.Approve(w.now); err != nil {
			t.Fatal(err)
		}
		a.run()
	}
	if a.e.s.Send == nil {
		t.Fatal("nothing pending", a.e.Status())
	}
	a.open()
	a.later()
	return w, a
}

func TestSendingAgainAfterARestart(t *testing.T) {
	six := []string{"a", "b", "c", "d", "e", "f"}
	w, a := restarted(t, six, []string{"a"})
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Uncertain {
		t.Errorf("%+v", s)
	}
	w.cloud(six...)
	w, a = restarted(t, six, six[:5])
	if s := a.e.Status(); s.Mode != On || s.Unsent {
		t.Errorf("%+v", s)
	}
	w.cloud(six[:5]...)
}

func TestSendingAgainWhatThisRunCleared(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b", "c", "d", "e", "f")
	a.set("a")
	a.later()
	if err := a.e.Approve(w.now); err != nil {
		t.Fatal(err)
	}
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	a.run()
	a.later()
	w.cloud("a")
}

// An approval is for a set, even one that has become small.
func TestApprovedSetChanged(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b", "c", "d", "e", "f")
	a.set("a")
	a.later()
	if a.e.Status().Ask == nil {
		t.Fatal("not asked")
	}
	if err := a.e.Approve(w.now); err != nil {
		t.Fatal(err)
	}
	a.add("b", "c", "d", "e")
	a.run()
	if s := a.e.Status(); s.Ask == nil || len(s.Ask.FromAccount) != 1 {
		t.Fatalf("%+v", s)
	}
	w.cloud("a", "b", "c", "d", "e", "f")
}

func TestQueuedOutlastsWhatHappensOnItsOwn(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.now = w.now.Add(every)
	job, _ := a.next()
	w.srv.Delete(me)
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.e.Done(job.Run(t.Context(), a.d), w.now)
	if a.e.Status().Mode != Deleted {
		t.Fatal(a.e.Status())
	}
	if job, _ := a.next(); job == nil || job.kind != jobLook {
		t.Fatalf("%+v", job)
	}
}

func TestSecondRequestOfTheUsers(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	w.put("a")
	if err := a.e.Fetch(); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"Preview": a.e.Preview(), "AskDelete": a.e.AskDelete()} {
		if !errors.Is(err, ErrNotNow) {
			t.Error(name, err)
		}
	}
	job, _ := a.next()
	if err := a.e.Preview(); !errors.Is(err, ErrNotNow) {
		t.Error("while out", err)
	}
	a.e.Done(job.Run(t.Context(), a.d), w.now)
	if a.e.Status().Mode != On {
		t.Error(a.e.Status())
	}
}

func TestDiscardedResultHoldsNothing(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.now = w.now.Add(every)
	job, _ := a.next()
	a.e.Account(signedOut(0), w.now)
	a.e.Done(job.Run(t.Context(), ran{}), w.now)
	if !a.e.Status().Wait.IsZero() {
		t.Error(a.e.Status())
	}
}

// Neither the state nor the data can take what would stop the sync: it stops in
// memory, and claims nothing.
func TestSavedWhileNothingCanBeWritten(t *testing.T) {
	w, a, _ := held(t)
	written, down := 0, false
	failing(t, func() bool { written++; down = down || written >= 2; return down })
	a.run()
	a.nolink = true
	before := requests(w)
	a.add("f")
	a.later()
	if s := a.e.Status(); s.Why != NotSaved || len(s.Kept) != 0 || !s.Unsent || requests(w) != before {
		t.Fatalf("%+v", s)
	}
}

func TestFetchInterruptedIsOnlyAPreview(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.put("a")
	down := false
	failing(t, func() bool { return down })
	down = true
	if _, err := a.e.Disable(); err != nil {
		t.Fatal(err)
	}
	down = false
	a.set()
	if err := a.e.Fetch(); err != nil {
		t.Fatal(err)
	}
	job, _ := a.next()
	a.e.stop() // as any turn of the sync on its own does
	a.e.Done(job.Run(t.Context(), a.d), w.now)
	if s := a.e.Status(); s.Mode == On || s.Preview == nil {
		t.Fatalf("%+v", s)
	}
}
