package syncer

import (
	"errors"
	"net/http"
	"testing"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncfake"
)

// previewing is a computer listing x that has seen a at the account.
func previewing(t *testing.T) (*world, *pc) {
	t.Helper()
	w := newWorld(t)
	w.put("a")
	a := w.pc()
	a.set("x")
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	return w, a
}

// unsure is a deletion of unknown outcome, with a preview made since.
func unsure(t *testing.T) (*world, *pc) {
	t.Helper()
	w := newWorld(t)
	a, _ := w.pair("a")
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if err := a.e.Delete(w.now); err != nil {
		t.Fatal(err)
	}
	w.srv.Next(http.MethodDelete, fault(500))
	a.run()
	w.now = w.now.Add(every)
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if s := a.e.Status(); s.Why != Unsure || s.Preview == nil {
		t.Fatalf("%+v", s)
	}
	return w, a
}

// What is asked of the account next may find another: what was previewed before
// is not to be turned on by.
func TestReviewAPreviewLastsUntilTheNextInquiry(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(t *testing.T) (*world, *pc)
		then  func(w *world, a *pc) error
	}{
		"deleted since, then asked to delete": {previewing, func(w *world, a *pc) error {
			w.srv.Delete(me)
			return a.e.AskDelete()
		}},
		"made again, then a deletion called off": {previewing, func(w *world, a *pc) error {
			w.reopen("b", "c")
			err := a.e.AskDelete()
			a.run()
			a.e.CancelDelete()
			return err
		}},
		"called off before it was read": {previewing, func(_ *world, a *pc) error {
			err := a.e.AskDelete()
			a.e.CancelDelete()
			return err
		}},
		"deleted since, then verified": {unsure, func(w *world, a *pc) error {
			w.srv.Delete(me)
			return a.e.Verify()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, a := c.setup(t)
			here := a.s.Data.Codes()
			if err := c.then(w, a); err != nil {
				t.Fatal(err)
			}
			if a.e.Status().Preview != nil {
				t.Error("still shown once asked")
			}
			a.run()
			if err := a.e.Enable(true, w.now); !errors.Is(err, ErrNotNow) {
				t.Fatalf("%v: %+v", err, a.e.Status())
			}
			if got := a.s.Data.Codes(); len(got) != len(here) {
				t.Fatalf("%v, was %v", got, here)
			}
			// Previewed anew, it is turned on by what is there now.
			a.e.CancelDelete()
			if err := a.e.Preview(); err != nil {
				t.Fatal(err)
			}
			a.run()
			if err := a.e.Enable(true, w.now); err != nil {
				t.Fatal(err, a.e.Status())
			}
			a.run()
			if s := a.e.Status(); s.Mode != On || s.Unsent {
				t.Fatalf("%+v", s)
			}
		})
	}
}

// What is not taken up changes nothing.
func TestReviewARefusedInquiryLeavesThePreview(t *testing.T) {
	_, a := previewing(t)
	if err := a.e.Verify(); !errors.Is(err, ErrNotNow) {
		t.Fatal(err)
	}
	if a.e.Status().Preview == nil {
		t.Fatal("withdrawn")
	}
	_, a = unsure(t)
	if err := a.e.Verify(); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"Preview": a.e.Preview(), "AskDelete": a.e.AskDelete()} {
		if !errors.Is(err, ErrNotNow) {
			t.Error(name, err)
		}
	}
}

func TestReviewAFetchOutdatedIsNotTaken(t *testing.T) {
	w := newWorld(t)
	w.put("a")
	a := w.pc()
	if err := a.e.Fetch(); err != nil {
		t.Fatal(err)
	}
	// Refused while the first is on its way: it is still to be taken.
	if err := a.e.Preview(); !errors.Is(err, ErrNotNow) {
		t.Fatal(err)
	}
	a.run()
	if s := a.e.Status(); s.Mode != On {
		t.Fatalf("%+v", s)
	}
}

func TestReviewSigningOutEndsTheWaitOfTheSignIn(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		for _, limit := range []bool{true, false} {
			w := newWorld(t)
			a, _ := w.pair("a")
			a.add("x")
			w.now = w.now.Add(batch)
			if limit {
				w.srv.Next(http.MethodPut, syncfake.Fault{Status: 429, RetryAfter: "7200"})
				a.one()
			} else {
				j, _ := a.next()
				a.e.Done(j.Run(t.Context(), ran{account.Expired}), w.now)
			}
			if explicit {
				a.e.SignOut()
			} else {
				a.e.Account(signedOut(account.NoFailure), w.now)
			}
			if !a.e.lapsed.IsZero() {
				t.Error(explicit, limit, "still lapsed")
			}
			a.signIn(me)
			// What the account was told stays.
			if got := a.e.Status().Wait.IsZero(); got == limit {
				t.Error(explicit, limit, a.e.Status().Wait)
			}
		}
	}
}
