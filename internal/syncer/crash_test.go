package syncer

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"leek-desktop/internal/store"
)

// The app ends right after one of its writes, another computer deletes the list
// and makes it again, and the app is opened: none of what that computer put
// there has been seen, so none of it is taken in, and nothing is sent over it.
func TestEndedAfterAnyWrite(t *testing.T) {
	was := writeFile
	t.Cleanup(func() { writeFile = was })
	for name, account := range map[string]func(w *world){
		"nothing there": func(*world) {},
		"a list there":  func(w *world) { w.put("d") },
		"a deleted one": func(w *world) { w.put("d"); w.srv.Delete(me) },
	} {
		for n := 1; ; n++ {
			written := 0
			wrote := func() {
				if written++; written == n {
					panic(crash{})
				}
			}
			w := newWorld(t)
			account(w)
			a := w.pc()
			a.set("x")
			writeFile = func(path string, b []byte) error {
				err := was(path, b)
				wrote()
				return err
			}
			a.replaced = wrote
			ended := crashes(func() {
				// Turning on, a first agreement, a change of it, and leaving.
				if err := a.e.Preview(); err != nil {
					t.Fatal(err)
				}
				a.run()
				if err := a.e.Enable(true, w.now); err != nil {
					t.Fatal(err)
				}
				a.run()
				a.add("y")
				a.later()
				if _, err := a.e.Disable(); err != nil {
					t.Fatal(err)
				}
			})
			writeFile, a.replaced = was, nil
			if !ended {
				if n < 5 {
					t.Fatalf("%s: only %d writes", name, n-1)
				}
				break
			}
			t.Run(fmt.Sprintf("%s, write %d", name, n), func(t *testing.T) {
				w.t, a.w = t, w
				w.srv.Delete(me)
				w.put("r")
				a.open()
				a.later()
				a.later()
				if slices.Contains(a.s.Codes(), full("r")) {
					t.Errorf("taken in unseen: %v %+v", a.s.Codes(), a.e.Status())
				}
				w.cloud("r")
			})
			w.t = t
		}
	}
}

// Nothing is sent, and what was seen is read again less and less often, while it
// cannot be taken in: not ready, the record of it not written, or the data not.
func TestNothingSentBeforeWhatWasSeenIsTakenIn(t *testing.T) {
	for name, hinder := range map[string]func(t *testing.T, a *pc) func(){
		"not ready": func(_ *testing.T, a *pc) func() { a.busy = true; return func() { a.busy = false } },
		"not saved": func(_ *testing.T, a *pc) func() { a.unsaved = true; return func() { a.unsaved = false } },
		"not recorded": func(t *testing.T, a *pc) func() {
			down := false
			failing(t, func() bool { return down })
			a.replaced = nil
			down = false
			a.busy = true
			return func() { down = false; a.busy = false }
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.put("d")
			a := w.pc()
			a.set("x")
			release := hinder(t, a)
			a.enable()
			before := requests(w)
			for range 120 {
				w.now = w.now.Add(shortest)
				a.run()
			}
			a.add("y")
			a.soon()
			if n := requests(w) - before; n > 10 || w.puts() != 0 {
				t.Errorf("%d requests, %d puts", n, w.puts())
			}
			release()
			a.add("z")
			a.soon()
			a.soon()
			a.has("d", "x", "y", "z")
			w.cloud("d", "x", "y", "z")
		})
	}
}

// What was sent and is read back has been taken, whatever is here by then.
func TestTakenBeforeAnythingElse(t *testing.T) {
	for name, over := range map[string]bool{"with a base": false, "first": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			a := w.pc()
			a.set("a")
			if !over {
				a.enable()
			}
			a.set("a", "b")
			lose(w)
			if over {
				a.enable()
			} else {
				a.soon()
			}
			a.edit(func(d *store.Data) { d.Stocks = append(d.Stocks, many(100000, 500)...) })
			a.busy = true
			a.later()
			if s := a.e.s; s.Send != nil || s.Start != nil || s.Base == "" {
				t.Fatalf("%+v", s)
			}
			if s := a.e.Status(); !s.Unsent || s.Why != TooMany || s.Over != OverHere || a.e.fails[me] == 0 {
				t.Errorf("%+v, %d", s, a.e.fails[me])
			}
		})
	}
}

// Refused an upload, the sync is left in one write: it is never on with nothing
// pending, as if nothing had been sent.
func TestRefusalLeavesAtOnce(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		w := newWorld(t)
		a := w.pc()
		a.set("a")
		was := writeFile
		var seen []state
		writeFile = func(path string, b []byte) error {
			err := was(path, b)
			s, _ := load(a.dir)
			seen = append(seen, s)
			return err
		}
		w.srv.Next(http.MethodPut, fault(status))
		a.enable()
		writeFile = was
		sent := false
		for _, s := range seen {
			sent = sent || s.Send != nil
			if sent && s.Mode == On && s.Send == nil {
				t.Errorf("%d: on and unsent: %+v", status, s)
			}
		}
		if s := a.e.Status(); s.Mode != Confirm || !sent {
			t.Errorf("%d: %+v", status, s)
		}
	}
}

func TestResendRefusedForItsVersionStaysPending(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a")
	w.srv.Next(http.MethodPut, fault(http.StatusInternalServerError))
	a.enable()
	w.srv.Next(http.MethodPut, fault(http.StatusPreconditionFailed))
	w.now = w.now.Add(every)
	a.one()
	a.one()
	if a.e.s.Send == nil {
		t.Fatalf("%+v", a.e.s)
	}
}

// A new install takes what it saw and nothing else: changed meanwhile, it asks.
func TestNewInstallChangedBeforeItTakes(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.enable() // nothing there, and nothing of its own to send
	w.put("d")
	a.busy = true
	a.later()
	a.add("x")
	a.busy = false
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Changed {
		t.Fatalf("%+v", s)
	}
	w.cloud("d")

	// One that has never had anything: it receives, and sends nothing of its own.
	w = newWorld(t)
	b := w.pc()
	b.enable()
	w.put("d")
	b.later()
	if l := b.s.Codes(); !slices.Equal(l, []string{full("d")}) || w.puts() != 0 {
		t.Fatalf("%v %d", l, w.puts())
	}
}

func TestReadBeforeDeletingPutsNothingOff(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	due := a.e.readAt
	w.now = w.now.Add(20 * 60e9)
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if !a.e.readAt.Equal(due) {
		t.Error(a.e.readAt, due)
	}
}

// Which is over is told, the account's before this computer's.
func TestWhoseListIsOver(t *testing.T) {
	long := `{"version":1,"stocks":[],"top":[],"groups":[{"name":"abcdefghijklmnopqrstu","codes":[]}],"sort":""}`
	w := newWorld(t)
	a, _ := w.pair("a")
	a.edit(func(d *store.Data) { d.Stocks = append(d.Stocks, many(100000, 500)...) })
	w.srv.Store(me, []byte(long))
	w.now = w.now.Add(every)
	a.run()
	if s := a.e.Status(); s.Why != NameTooLong || s.Over != OverAccount {
		t.Fatalf("%+v", s)
	}
	// Put right elsewhere, what is over here is what is left.
	w.put("a")
	a.later()
	if s := a.e.Status(); s.Why != TooMany || s.Over != OverHere {
		t.Fatalf("%+v", s)
	}
	// A deletion made elsewhere is made here too, and brings it within.
	a.set("a", "b")
	a.soon()
	w.cloud("a", "b")
	a.add(many(200000, 499)...)
	w.put("a")
	a.later()
	a.later()
	if s := a.e.Status(); s.Why != "" || s.Over != "" || slices.Contains(a.s.Codes(), full("b")) {
		t.Fatalf("%+v", s)
	}
}

func TestStateThatDoesNotHang(t *testing.T) {
	list := `{"version":1,"stocks":[],"top":[],"groups":[],"sort":""}`
	on := func(edit func(*state)) state {
		s := state{Version: version, Account: me, Mode: On, Start: &start{Cloud: Never}}
		edit(&s)
		return s
	}
	present := &start{Present, `"e"`, "g"}
	gone := &start{Gone, `"e"`, "g"}
	apply := &applying{Remote: list, ETag: `"e"`, Generation: "other", Before: "b", After: "a"}
	for name, s := range map[string]state{
		"neither":               on(func(s *state) { s.Start = nil }),
		"both":                  on(func(s *state) { s.Base, s.ETag, s.Generation = list, `"e"`, "g" }),
		"never with a version":  on(func(s *state) { s.Start = &start{Never, `"e"`, "g"} }),
		"gone with none":        on(func(s *state) { s.Start = &start{Cloud: Gone} }),
		"no such start":         on(func(s *state) { s.Start = &start{"soon", `"e"`, "g"} }),
		"an empty tag":          on(func(s *state) { s.Start = &start{Gone, `""`, "g"} }),
		"never, sent over one":  on(func(s *state) { s.Send = &sending{list, `"e"`} }),
		"gone, sent over other": on(func(s *state) { s.Start, s.Send = gone, &sending{list, `"f"`} }),
		"present, sent":         on(func(s *state) { s.Start, s.Send = present, &sending{Body: list} }),
		"present, applying":     on(func(s *state) { s.Start, s.Apply = present, apply }),
		"off with a start":      on(func(s *state) { s.Mode = Off }),
	} {
		if s.sound() {
			t.Error(name)
		}
	}
}

// Why the last thing asked for was not done goes once it is.
func TestFailedGoesOnSuccess(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	w.srv.Next(http.MethodGet, fault(http.StatusInternalServerError))
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if s := a.e.Status(); s.Failed != Failed || s.Why != "" {
		t.Fatalf("%+v", s)
	}
	a.later()
	a.enable()
	if s := a.e.Status(); s.Failed != "" {
		t.Fatalf("%+v", s)
	}
}

// A deletion answered in any way is no longer under way.
func TestDeletingEnds(t *testing.T) {
	none := ""
	for name, f := range map[string]struct {
		status int
		bad    *string
		why    Why
	}{"412": {status: 412}, "a bad 204": {bad: &none, why: Unsure}, "400": {status: 400}} {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		x := fault(f.status)
		x.ETag = f.bad
		w.srv.Next(http.MethodDelete, x)
		if err := a.e.Delete(a.w.now); err != nil {
			t.Fatal(err)
		}
		a.one()
		if s := a.e.Status(); s.Why != f.why || s.Mode != Off {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// A body is refused for the account that sent it, whether or not the answer is
// still wanted by the time it comes.
func TestRefusedLate(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	w.srv.Next(http.MethodPut, fault(http.StatusUnprocessableEntity))
	w.now = w.now.Add(batch)
	job, _ := a.next()
	result := job.Run(t.Context(), a.d)
	a.e.Account(signedOut(0), w.now)
	a.e.Done(result, w.now)
	a.resume()
	a.later()
	if w.puts() != 2 {
		t.Fatal("sent again", w.puts())
	}
}
