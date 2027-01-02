package syncer

import (
	"errors"
	"net/http"
	"os"
	"regexp"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
)

func (c *pc) unreadable() {
	c.e.Account(account.Status{State: account.Unreadable}, c.w.now)
}

func TestReviewRefusedWhileSignInUnread(t *testing.T) {
	for _, status := range []int{403, 404} {
		for _, first := range []bool{true, false} {
			w := newWorld(t)
			a, _ := w.pair("a")
			a.add("x")
			w.now = w.now.Add(batch)
			if !first {
				w.srv.Next(http.MethodPut, fault(500))
				a.one()
				w.now = w.now.Add(shortest)
				a.one() // the read that finds it did not arrive
			}
			w.srv.Next(http.MethodPut, fault(status))
			j, _ := a.next()
			r := j.Run(t.Context(), a.d)
			a.unreadable()
			a.e.Done(r, w.now)
			n := w.puts()
			a.resume()
			a.later()
			if s := a.e.Status(); s.Mode != Confirm || w.puts() != n {
				t.Errorf("%d %v: puts %d -> %d, %+v", status, first, n, w.puts(), s)
			}
		}
	}
}

// A late refusal stops the consent it was given under, and no later one.
func TestReviewLateRefusalSparesANewConsent(t *testing.T) {
	for name, renew := range map[string]func(w *world, a *pc){
		"signed in anew": func(_ *world, a *pc) {
			a.signIn(me)
			a.enable()
		},
		"turned on anew": func(w *world, a *pc) {
			if _, err := a.e.Disable(); err != nil {
				w.t.Fatal(err)
			}
			if err := a.e.Preview(); err != nil {
				w.t.Fatal(err)
			}
			p, _ := a.next()
			a.e.Done(p.Run(w.t.Context(), a.d), w.now)
			if err := a.e.Enable(false, w.now); err != nil {
				w.t.Fatal(err)
			}
		},
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.now = w.now.Add(batch)
		w.srv.Next(http.MethodPut, fault(403))
		j, _ := a.next()
		r := j.Run(t.Context(), a.d)
		// The Job is put aside, for another to be made meanwhile.
		a.e.turned()
		a.e.flying = nil
		renew(w, a)
		a.e.flying = j
		a.e.Done(r, w.now)
		if s := a.e.Status(); s.Mode != On {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestReviewRefusalEndsAQueuedDeletion(t *testing.T) {
	w, a, _ := waiting(t, Never, false)
	w.srv.Next(http.MethodPut, fault(403))
	j, _ := a.next()
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.e.Done(j.Run(t.Context(), a.d), w.now)
	n := requests(w)
	a.run()
	if s := a.e.Status(); requests(w) != n || s.Delete != nil || s.Why != Unpermitted {
		t.Errorf("%+v", s)
	}
}

// Nothing is decided by the read before a deletion: the sync settles what is
// pending, and the deletion is asked for again.
func TestReviewDeletionBesideAPendingUpload(t *testing.T) {
	for _, cloud := range []CloudState{Never, Gone} {
		w, a, _ := waiting(t, cloud, true)
		w.now = w.now.Add(every)
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.one()
		if s := a.e.Status(); s.Delete != nil || s.Failed != Uncertain {
			t.Fatalf("%s: %+v", cloud, s)
		}
		w.put("q")
		a.run()
		if s := a.e.Status(); s.Why != Changed || s.Failed != "" {
			t.Errorf("%s: %+v", cloud, s)
		}
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if d := a.e.Status().Delete; d == nil || d.Codes != 1 {
			t.Errorf("%s: %+v", cloud, a.e.Status())
		}
	}
}

func TestReviewNothingIsCreatedWhileNeverIsShown(t *testing.T) {
	w, a, _ := waiting(t, Never, false)
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if d := a.e.Status().Delete; d == nil || d.Cloud != Never || w.puts() != 0 {
		t.Fatalf("%+v", a.e.Status())
	}
	a.e.CancelDelete()
	a.run()
	w.cloud("a")
}

// Applied and uploaded both unrecorded: a deletion asked for first does not get
// past the check of what was applied.
func TestReviewDeletionDoesNotSkipTheCheckOfAnApply(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b")
	a.add("x")
	lose(w)
	a.soon()
	p := a.e.s.Send.Body
	w.put("a", "b", "x", "d")
	a.replaced = func() { panic(crash{}) }
	if !crashes(a.later) {
		t.Fatal("no crash")
	}
	a.replaced = nil
	a.s = store.Open(a.dir)
	a.s.RemoveStock(full("b"))
	if err := a.s.Save(); err != nil {
		t.Fatal(err)
	}
	a.open()
	if a.e.s.Apply == nil || a.e.s.Send == nil {
		t.Fatal("no pending")
	}
	w.srv.Store(me, []byte(p))
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	n := w.puts()
	a.run()
	if s := a.e.Status(); s.Delete == nil || w.puts() != n {
		t.Fatalf("%+v", s)
	}
	a.e.CancelDelete()
	a.run()
	if s := a.e.Status(); s.Why != Uncertain || w.puts() != n {
		t.Errorf("%+v", s)
	}
}

func TestReviewMissingStartIsDamage(t *testing.T) {
	for _, as := range []string{`{}`, `{"cloud": null}`, `{"cloud": ""}`, `{"cloud": "soon"}`, `{"cloud": 1}`} {
		w, a, _ := waiting(t, Present, false)
		path := a.dir + "/" + File
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		at := regexp.MustCompile(`(?s)"start": \{.*?\}`)
		if !at.Match(b) {
			t.Fatal("no start")
		}
		if err := os.WriteFile(path, at.ReplaceAll(b, []byte(`"start": `+as)), 0o600); err != nil {
			t.Fatal(err)
		}
		a.busy = false
		a.open()
		a.later()
		if s := a.e.Status(); s.Why != Damaged || w.puts() != 0 {
			t.Errorf("%s: %+v", as, s)
		}
	}
}

func TestReviewNextOperationClearsTheLastFailure(t *testing.T) {
	for name, op := range map[string]func(a *pc) error{
		"disable":    func(a *pc) error { _, err := a.e.Disable(); return err },
		"ask again":  func(a *pc) error { return a.e.AskDelete() },
		"on by hand": func(a *pc) error { a.e.Disable(); return a.e.Preview() },
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		w.srv.Next(http.MethodGet, fault(400))
		a.run()
		if s := a.e.Status(); s.Failed == "" || s.Delete != nil {
			t.Fatalf("%+v", s)
		}
		// Closing the view of it says nothing of why it failed.
		a.e.CancelDelete()
		if a.e.Status().Failed == "" {
			t.Fatal("cleared by closing")
		}
		if err := op(a); err != nil {
			t.Fatal(err)
		}
		if s := a.e.Status(); s.Failed != "" {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// A refusal holds for that body while it is what is to be sent, and no longer.
func TestReviewRefusalLastsAsLongAsItsBody(t *testing.T) {
	for name, asked := range map[string]bool{"Status never asked": false, "Status asked": true} {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.srv.Next(http.MethodPut, fault(422))
		a.soon()
		if asked && a.e.Status().Why != OverLimit {
			t.Fatalf("%+v", a.e.Status())
		}
		// Read again, another field changed, and the sign-in unread a while.
		a.edit(func(d *store.Data) { d.SetHolding(full("a"), store.Holding{Quantity: 1, Cost: 1}) })
		a.unreadable()
		a.resume()
		a.later()
		if w.puts() != 2 || a.e.Status().Why != OverLimit {
			t.Errorf("%s: %d %+v", name, w.puts(), a.e.Status())
		}
		a.del("x")
		if s := a.e.Status(); asked && s.Why != "" {
			t.Errorf("%s: %+v", name, s)
		}
		a.add("x")
		a.soon()
		w.cloud("a", "x")
	}
}

func TestReviewOverIsNotHidden(t *testing.T) {
	for _, refuse := range []syncfake.Fault{fault(422), fault(500)} {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.srv.Next(http.MethodPut, refuse)
		a.soon()
		a.add(many(100000, 500)...)
		a.later()
		if s := a.e.Status(); s.Why != TooMany || s.Over != OverHere {
			t.Errorf("%d: %+v", refuse.Status, s)
		}
	}
}

func TestReviewShownDeletionRunsOut(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	_, wake := a.next()
	if !wake.Equal(w.now.Add(asking)) {
		t.Fatalf("wake %v", wake.Sub(w.now))
	}
	a.add("x")
	n := requests(w)
	w.now = w.now.Add(asking - time.Second)
	a.run()
	if requests(w) != n {
		t.Fatal("synced while shown")
	}
	for name, err := range map[string]error{"Preview": a.e.Preview(), "Verify": a.e.Verify(), "Approve": a.e.Approve(w.now)} {
		if !errors.Is(err, ErrNotNow) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.now = wake
	a.run()
	if err := a.e.Delete(a.w.now); !errors.Is(err, ErrNotNow) || a.e.Status().Delete != nil {
		t.Errorf("%v %+v", err, a.e.Status())
	}
	w.cloud("a", "x")
}

func TestReviewCalledOffAndAskedAgain(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	ask := func() {
		t.Helper()
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
	}
	ask()
	old, _ := a.next()
	if s := a.e.Status().Delete; s.Stage != DeleteReading || !s.Cancel {
		t.Fatalf("%+v", s)
	}
	a.e.CancelDelete()
	a.e.CancelDelete()
	ask()
	// The old read's answer is not this one's, though what it asks holds.
	w.srv.Next(http.MethodGet, syncfake.Fault{Status: 429, RetryAfter: "600"})
	a.e.Done(old.Run(t.Context(), a.d), w.now)
	if s := a.e.Status(); s.Delete == nil || s.Delete.Stage != DeleteQueued || s.Failed != "" {
		t.Fatalf("%+v", s)
	}
	if j, wake := a.next(); j != nil || !wake.Equal(w.now.Add(10*time.Minute)) {
		t.Fatalf("%v %v", j, wake)
	}
	// Called off while held up, with the disk failing.
	down := true
	failing(t, func() bool { return down })
	a.e.CancelDelete()
	if s := a.e.Status(); s.Delete != nil {
		t.Fatalf("%+v", s)
	}
	down = false
	ask()
	w.now = w.now.Add(10 * time.Minute)
	a.run()
	if s := a.e.Status().Delete; s == nil || s.Stage != DeleteShown || s.Codes != 1 {
		t.Fatalf("%+v", a.e.Status())
	}
}

func TestReviewFailedReadEndsTheDeletion(t *testing.T) {
	empty := ""
	for name, f := range map[string]syncfake.Fault{
		"lost":        {Drop: true},
		"bad headers": {ETag: &empty},
		"bad body":    {Body: []byte("{")},
		"401":         fault(401),
		"422":         fault(422),
		"429":         fault(429),
		"503":         fault(503),
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		w.srv.Next(http.MethodGet, f)
		a.run()
		if s := a.e.Status(); s.Delete != nil || s.Failed == "" || s.Mode != On {
			t.Errorf("%s: %+v", name, s)
		}
		a.later()
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.later()
		if s := a.e.Status(); s.Failed != "" {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// The app ends with its data naming a consent that was never written.
func TestReviewEndedBetweenLinkAndState(t *testing.T) {
	for _, cloud := range []bool{false, true} {
		w := newWorld(t)
		if cloud {
			w.put("d")
		}
		a := w.pc()
		a.set("x")
		if err := a.e.Preview(); err != nil {
			t.Fatal(err)
		}
		a.run()
		old := writeFile
		writeFile = func(string, []byte) error { panic(crash{}) }
		ended := crashes(func() { _ = a.e.Enable(false, w.now) })
		writeFile = old
		if !ended || a.s.Data.Link == "" {
			t.Fatal("not between")
		}
		a.open()
		a.later()
		if s := a.e.Status(); s.Mode == On || w.puts() != 0 {
			t.Errorf("%+v", s)
		}
		a.enable()
		if s := a.e.Status(); s.Mode != On || s.Unsent {
			t.Errorf("%+v", s)
		}
		if cloud {
			a.has("d", "x")
		} else {
			a.has("x")
		}
	}
}

// A read on its way when a deletion is asked for is taken in as ever, but what
// it would ask about waits until the deletion is over.
func TestReviewNoQuestionBesideADeletion(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b", "c", "d", "e", "f")
	w.put("a")
	w.now = w.now.Add(every)
	j, _ := a.next()
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.e.Done(j.Run(t.Context(), a.d), w.now)
	if s := a.e.Status(); s.Ask != nil || s.Delete == nil {
		t.Fatalf("%+v", s)
	}
	if err := a.e.Approve(w.now); !errors.Is(err, ErrNotNow) {
		t.Fatal(err)
	}
	a.run()
	a.e.CancelDelete()
	a.run()
	if s := a.e.Status(); s.Ask == nil {
		t.Errorf("%+v", s)
	}
	a.has("a", "b", "c", "d", "e", "f")
}
