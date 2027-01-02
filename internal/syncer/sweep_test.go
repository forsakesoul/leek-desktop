package syncer

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"leek-desktop/internal/store"
)

// script has one computer go through what must not go wrong, closed and opened
// after each step, and checks that it did not. The writes of that computer may
// be failing.
func script(t *testing.T, w *world, a, b *pc) {
	t.Helper()
	keeps := func(step string, was []string) {
		t.Helper()
		for _, c := range was {
			if !slices.Contains(a.s.Codes(), c) {
				t.Errorf("%s: %s deleted unasked", step, c)
			}
		}
	}

	// Deleted elsewhere, what is held among it.
	b.del("h")
	b.add("g")
	b.later()
	a.add("e")
	a.later()
	a.open()
	a.later()

	// All but one deleted elsewhere, and no one says yes to it.
	cloud, _ := w.list()
	was := a.s.Codes()
	w.put("a")
	a.later()
	a.open()
	a.later()
	keeps("the account emptied", was)
	w.put(codes(cloud)...)
	a.open()

	// All but two deleted here, likewise.
	a.later()
	cloud, _ = w.list()
	was = a.s.Codes()
	a.set("a", "h")
	a.later()
	a.open()
	a.later()
	if l, _ := w.list(); sorted(codes(l)) != sorted(codes(cloud)) {
		t.Errorf("emptied here, and unasked at the account: %v, were %v", codes(l), codes(cloud))
	}
	a.edit(func(d *store.Data) {
		for _, c := range was {
			add(d, c)
		}
	})
	a.open()
	a.later()

	// Turned off: once that is said to be done, it stays done.
	_, err := a.e.Disable()
	a.open()
	before := requests(w)
	a.add("q")
	a.later()
	a.open()
	a.later()
	if err == nil && requests(w) != before {
		t.Errorf("turned off, and on again: %+v", a.e.Status())
	}
}

// consent is a computer turning the sync on: where that does not succeed,
// nothing of it is ever sent.
func consent(t *testing.T, w *world, c *pc) {
	t.Helper()
	c.set("z")
	if c.e.Preview() != nil {
		return
	}
	c.run()
	err := c.e.Enable(false, w.now)
	if err == nil {
		return
	}
	c.run()
	c.open()
	c.add("y")
	c.later()
	c.open()
	c.later()
	if l, _ := w.list(); slices.Contains(codes(l), full("z")) || slices.Contains(codes(l), full("y")) {
		t.Errorf("sent without consent, after %v: %v", err, codes(l))
	}
}

func TestEveryWriteFailing(t *testing.T) {
	was := writeFile
	t.Cleanup(func() { writeFile = was })
	// sweep fails the nth write of one file, that one alone or all from it on,
	// for each n that is reached.
	sweep := func(name string, run func(t *testing.T, fail func() bool, arm func(w *world, c *pc, fail func() bool))) {
		for _, from := range []bool{false, true} {
			for n := 1; ; n++ {
				written := 0
				fail := func() bool { written++; return written == n || from && written > n }
				ok := t.Run(fmt.Sprintf("%s %d %v", name, n, from), func(t *testing.T) { run(t, fail, nil) })
				writeFile = was
				if !ok || written < n {
					break
				}
			}
		}
	}
	// Both files counted as one: turning off fails only where neither takes it.
	for _, file := range []string{"state", "data", "both"} {
		arm := func(c *pc, fail func() bool) {
			if file != "state" {
				c.disk = fail
			}
			if file == "data" {
				return
			}
			writeFile = func(path string, b []byte) error {
				if strings.HasPrefix(path, c.dir+string(filepath.Separator)) && fail() {
					return errDisk
				}
				return was(path, b)
			}
		}
		sweep(file+" while syncing", func(t *testing.T, fail func() bool, _ func(*world, *pc, func() bool)) {
			w := newWorld(t)
			a, b := w.pair("a", "b", "c", "d", "f", "h")
			a.edit(func(d *store.Data) { d.SetHolding(full("h"), store.Holding{Quantity: 1, Cost: 1}) })
			a.later()
			arm(a, fail)
			script(t, w, a, b)
			if !slices.Contains(a.s.Codes(), full("h")) || len(a.s.Holdings) != 1 {
				t.Errorf("what is held is gone: %v %v", a.s.Codes(), a.s.Holdings)
			}
		})
		sweep(file+" while turning on", func(t *testing.T, fail func() bool, _ func(*world, *pc, func() bool)) {
			w := newWorld(t)
			w.put("a")
			c := w.pc()
			arm(c, fail)
			consent(t, w, c)
		})
	}
}
