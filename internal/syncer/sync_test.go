package syncer

import (
	"net/http"
	"testing"

	"leek-desktop/internal/syncfake"
)

func TestWhatBothAddedCanStillBeDeleted(t *testing.T) {
	w := newWorld(t)
	a, b := w.pair("a")
	a.add("b")
	b.add("b")
	a.later()
	b.later() // nothing to send, and yet agreed on
	a.del("b")
	a.later()
	b.later()
	b.has("a")
	w.cloud("a")
}

// lose has the next upload written and its answer lost.
func lose(w *world) { w.srv.Next(http.MethodPut, syncfake.Fault{Drop: true}) }

func TestAnswerLost(t *testing.T) {
	for name, c := range map[string]struct {
		after func(w *world, a *pc)
		here  []string
		mode  Mode
	}{
		"unchanged":                  {func(*world, *pc) {}, []string{"a", "b", "x"}, On},
		"the addition is taken back": {func(_ *world, a *pc) { a.del("x") }, []string{"a", "b"}, On},
		// Whether ours was taken first makes a difference: it is asked.
		"others deleted it and added": {func(w *world, _ *pc) { w.put("a", "b", "y") }, []string{"a", "b", "x"}, Confirm},
		"others added beside it":      {func(w *world, _ *pc) { w.put("a", "b", "x", "y") }, []string{"a", "b", "x", "y"}, On},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			a, _ := w.pair("a", "b")
			a.add("x")
			lose(w)
			a.w.now = a.w.now.Add(batch)
			a.run()
			c.after(w, a)
			a.later()
			a.has(c.here...)
			if s := a.e.Status(); s.Mode != c.mode {
				t.Errorf("%+v", s)
			}
			if c.mode == On {
				w.cloud(c.here...)
				if a.e.Status().Unsent {
					t.Error("unsent")
				}
			} else {
				w.cloud("a", "b", "y") // nothing sent of ours
				a.later()
				w.cloud("a", "b", "y")
			}
		})
		t.Run("first upload, "+name, func(t *testing.T) {
			w := newWorld(t)
			a := w.pc()
			a.set("a", "b", "x")
			lose(w)
			a.enable()
			w.cloud("a", "b", "x")
			c.after(w, a)
			a.later()
			// With nothing agreed on yet, whatever others have written is asked about.
			if name != "unchanged" && name != "the addition is taken back" {
				if s := a.e.Status(); s.Mode != Confirm || s.Why != Changed {
					t.Errorf("%+v", s)
				}
				a.has("a", "b", "x")
				return
			}
			if s := a.e.Status(); s.Mode != c.mode {
				t.Errorf("%+v", s)
			}
			a.has(c.here...)
			w.cloud(c.here...)
		})
	}
}

// The upload is still on its way when the next read is answered.
func TestUploadArrivesAfterTheRead(t *testing.T) {
	for _, first := range []bool{false, true} {
		w := newWorld(t)
		var a *pc
		if first {
			a = w.pc()
			a.set("a", "x")
			if err := a.e.Preview(); err != nil {
				t.Fatal(err)
			}
			a.run()
		} else {
			a, _ = w.pair("a")
			a.add("x")
		}
		reached, hold := make(chan struct{}, 1), make(chan struct{})
		w.srv.Next(http.MethodPut, syncfake.Fault{Reached: reached, Hold: hold})
		a.d.leave = reached
		if first {
			if err := a.e.Enable(false, w.now); err != nil {
				t.Fatal(err)
			}
		}
		w.now = w.now.Add(batch)
		a.run()
		a.del("x") // taken back while no one knows
		w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
		a.later() // the read shows it as it was: the same is sent again
		if !first {
			w.cloud("a")
		}
		close(hold)
		<-a.d.late[0]
		w.cloud("a", "x")
		a.later()
		a.later()
		// The late upload is recognized, and what was taken back goes after it.
		a.has("a")
		w.cloud("a")
		if s := a.e.Status(); s.Mode != On || s.Unsent {
			t.Errorf("first %v: %+v", first, s)
		}
	}
}

// Two that change at once put their changes together, without asking.
func TestChangedAtOnce(t *testing.T) {
	w := newWorld(t)
	a, b := w.pair("a")
	a.add("x")
	b.add("y")
	w.now = w.now.Add(batch)
	b.run()
	before := requests(w)
	a.run() // 412, read, send
	if seen := w.srv.Seen()[before:]; len(seen) != 3 || seen[0].Status != 412 {
		t.Fatal(seen)
	}
	a.has("a", "x", "y")
	w.cloud("a", "x", "y")
	if s := a.e.Status(); s.Mode != On {
		t.Errorf("%+v", s)
	}
}
