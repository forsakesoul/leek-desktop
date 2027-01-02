package syncer

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// A preview given up is neither shown nor taken, whenever it is given up, and
// the next one asked for is a request of its own.
func TestAWithdrawnPreviewComesToNothing(t *testing.T) {
	for name, ask := range map[string]func(e *Engine) error{"preview": (*Engine).Preview, "fetch": (*Engine).Fetch} {
		for _, stage := range []string{"queued", "on the way", "shown"} {
			// Fetched onto an empty computer, there is nothing shown.
			if name == "fetch" && stage == "shown" {
				continue
			}
			w := newWorld(t)
			w.srv.Store(me, []byte(`{"version":1,"stocks":["sh600000"],"top":[],"groups":[],"sort":""}`))
			a := w.pc()
			a.signIn(me)
			if err := ask(a.e); err != nil {
				t.Fatal(name, err)
			}
			if !a.e.Status().Asked {
				t.Fatal(name, "not asked")
			}
			var out *Job
			switch stage {
			case "on the way":
				out, _ = a.next()
			case "shown":
				a.run()
			}
			a.e.Withdraw()
			if s := a.e.Status(); s.Asked || s.Preview != nil {
				t.Fatalf("%s %s: %+v", name, stage, s)
			}
			if out != nil {
				// Asked anew, it waits for the one withdrawn and takes
				// nothing of it.
				if err := a.e.Preview(); err != nil {
					t.Fatal(name, err)
				}
				if j, _ := a.next(); j != nil {
					t.Fatal(name, "a second request at once")
				}
				a.e.Done(out.Run(context.Background(), a.d), w.now)
				if s := a.e.Status(); !s.Asked || s.Preview != nil || s.Mode == On {
					t.Fatalf("%s %s: %+v", name, stage, s)
				}
				a.run()
				if s := a.e.Status(); s.Asked || s.Preview == nil {
					t.Fatalf("%s %s: %+v", name, stage, s)
				}
				continue
			}
			n := requests(w)
			a.run()
			if s := a.e.Status(); s.Mode == On || s.Preview != nil || requests(w) != n {
				t.Fatalf("%s %s: %+v", name, stage, s)
			}
			if err := a.e.Enable(false, w.now); !errors.Is(err, ErrNotNow) {
				t.Fatal(name, stage, err)
			}
		}
	}
}

// What the service asks for holds though the preview was given up.
func TestAWithdrawnPreviewStillCounts(t *testing.T) {
	for _, status := range []int{429, 500} {
		w := newWorld(t)
		a := w.pc()
		a.signIn(me)
		if err := a.e.Preview(); err != nil {
			t.Fatal(err)
		}
		w.srv.Next(http.MethodGet, fault(status))
		out, _ := a.next()
		a.e.Withdraw()
		a.e.Done(out.Run(context.Background(), a.d), w.now)
		if s := a.e.Status(); !s.Wait.After(w.now) || s.Failed != "" || s.Why != "" {
			t.Fatalf("%d: %+v", status, s)
		}
	}
}

// A refusal is of the sign-in it was made to, across a restart too: another
// sign-in has it to be agreed to by none but itself.
func TestAnotherSignInIsNotTheOneRefused(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.signIn(me)
	a.enable()
	w.srv.Next(http.MethodGet, fault(403))
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Unpermitted {
		t.Fatalf("%+v", s)
	}
	a.open()
	if s := a.e.Status(); s.Why != Unpermitted {
		t.Fatalf("restarted: %+v", s)
	}
	a.signIn(me)
	if s := a.e.Status(); s.Mode != Confirm || s.Why != SignedInAgain {
		t.Fatalf("signed in anew: %+v", s)
	}
	// Refused where nothing was on, it is told as what was asked for, until
	// there is another sign-in.
	a.enable()
	if _, err := a.e.Disable(); err != nil {
		t.Fatal(err)
	}
	w.srv.Next(http.MethodGet, fault(403))
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if s := a.e.Status(); s.Failed != Unpermitted {
		t.Fatalf("%+v", s)
	}
	a.signIn(me)
	if s := a.e.Status(); s.Failed != "" {
		t.Fatalf("%+v", s)
	}
}
