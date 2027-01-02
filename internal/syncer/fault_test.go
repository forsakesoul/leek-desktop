package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"leek-desktop/internal/store"
)

type crash struct{}

// crashes runs f, and reports whether the process "ended" in it.
func crashes(f func()) (ended bool) {
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(crash); !ok {
				panic(v)
			}
			ended = true
		}
	}()
	f()
	return false
}

// held is two computers with h held on the first, which the second deletes
// while each adds one. A round on the first writes the state four times: what
// it means to apply, what it applied, what it sends and that it was taken. The
// data is written in between the first two.
func held(t *testing.T) (*world, *pc, *pc) {
	w := newWorld(t)
	a, b := w.pair("a", "h")
	a.edit(func(d *store.Data) { d.SetHolding(full("h"), store.Holding{Quantity: 1, Cost: 1}) })
	a.later()
	b.later()
	b.del("h")
	b.add("d")
	b.later()
	a.add("e")
	w.now = w.now.Add(31 * 60e9)
	return w, a, b
}

// confirm turns the sync on again where a write lost has stopped it.
func (c *pc) confirm() {
	c.w.t.Helper()
	if c.e.Status().Mode == Confirm {
		c.enable()
	}
}

func settle(w *world, a, b *pc) {
	w.t.Helper()
	for range 3 {
		a.later()
		b.later()
	}
	a.has("a", "d", "e", "h")
	b.has("a", "d", "e")
	w.cloud("a", "d", "e")
	if s := a.e.Status(); s.Mode != On || s.Unsent || !a.e.Kept(full("h")) {
		w.t.Errorf("%+v", s)
	}
	if len(a.s.Holdings) != 1 {
		w.t.Error("holding gone")
	}
}

func TestEveryStateWriteFailing(t *testing.T) {
	for n := 1; n <= 4; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			w, a, b := held(t)
			written, down, at := 0, false, n
			failing(t, func() bool {
				written++
				down = down || written == at
				return down
			})
			a.run()
			before := requests(w)
			// Nothing is asked while what happened cannot be recorded.
			if at == 2 || at == 4 {
				w.now = w.now.Add(31 * 60e9)
				a.add("f")
				a.run()
				if requests(w) != before || a.e.Status().Why != NotSaved {
					t.Fatalf("%d requests, %+v", requests(w)-before, a.e.Status())
				}
				a.del("f")
			}
			down, at = false, -1
			a.confirm()
			settle(w, a, b)
		})
		t.Run(fmt.Sprint(n, ", then closed"), func(t *testing.T) {
			w, a, b := held(t)
			written, down, at := 0, false, n
			failing(t, func() bool {
				written++
				down = down || written == at
				return down
			})
			a.run()
			down, at = false, -1
			a.open()
			a.run()
			a.confirm()
			settle(w, a, b)
		})
	}
}

func TestClosedAfterEveryWrite(t *testing.T) {
	for n := 1; n <= 4; n++ {
		t.Run(fmt.Sprint("state ", n), func(t *testing.T) {
			w, a, b := held(t)
			was := writeFile
			t.Cleanup(func() { writeFile = was })
			written := 0
			writeFile = func(path string, data []byte) error {
				err := was(path, data)
				if written++; written == n {
					panic(crash{})
				}
				return err
			}
			if !crashes(a.run) {
				t.Fatal("not reached")
			}
			writeFile = was
			a.open()
			settle(w, a, b)
		})
	}
	t.Run("data", func(t *testing.T) {
		w, a, b := held(t)
		a.replaced = func() { panic(crash{}) }
		if !crashes(a.run) {
			t.Fatal("not reached")
		}
		a.replaced = nil
		a.open()
		settle(w, a, b)
	})
}

func TestDataNotSaved(t *testing.T) {
	w, a, b := held(t)
	a.unsaved = true
	a.run()
	a.has("a", "e", "h")
	if a.e.Kept(full("h")) {
		t.Error("kept before it was")
	}
	w.cloud("a", "d")
	a.unsaved = false
	settle(w, a, b)
}

func TestNotReady(t *testing.T) {
	w, a, b := held(t)
	state := func() string {
		s, err := os.ReadFile(filepath.Join(a.dir, File))
		if err != nil {
			t.Fatal(err)
		}
		return string(s)
	}
	was := state()
	a.busy = true
	a.run()
	if state() != was {
		t.Error("written while busy")
	}
	a.has("a", "e", "h")
	a.busy = false
	settle(w, a, b)
}

// The data and the state changed by neither: what was meant is not known to
// have happened, and what it kept back stays back.
func TestApplyNeitherBeforeNorAfter(t *testing.T) {
	w, a, _ := held(t)
	a.replaced = func() { panic(crash{}) }
	crashes(a.run)
	a.replaced = nil
	a.s = store.Open(a.dir)
	a.s.RemoveStock(full("a"))
	if err := a.s.Save(); err != nil {
		t.Fatal(err)
	}
	a.open()
	a.run()
	if s := a.e.Status(); s.Mode != Confirm || s.Why != Uncertain || !a.e.Kept(full("h")) {
		t.Fatalf("%+v", s)
	}
	before := requests(w)
	a.later()
	if requests(w) != before {
		t.Error("asked")
	}
	a.enable()
	w.cloud("a", "d", "e")
}

func TestKeptStaysHere(t *testing.T) {
	w, a, b := held(t)
	a.run()
	settle(w, a, b)
	if s := a.e.Status(); len(s.Kept) != 1 {
		t.Fatalf("%+v", s)
	}
	if err := a.e.Told([]string{full("h")}); err != nil {
		t.Fatal(err)
	}
	a.open()
	a.later()
	if s := a.e.Status(); len(s.Kept) != 0 || !a.e.Kept(full("h")) {
		t.Errorf("%+v", s)
	}
	w.cloud("a", "d", "e")

	// Synced again on the user's word, as one added here.
	if err := a.e.Resume(full("h"), w.now); err != nil {
		t.Fatal(err)
	}
	a.run()
	w.cloud("a", "d", "e", "h")
	// And once deleted here, forgotten.
	b.later()
	b.del("h")
	b.later()
	a.later()
	if !a.e.Kept(full("h")) {
		t.Fatal("not kept again")
	}
	a.del("h")
	if a.e.Kept(full("h")) {
		t.Error("kept, and not listed")
	}
	a.later()
	w.cloud("a", "d", "e")
}
