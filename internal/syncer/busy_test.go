package syncer

import (
	"fmt"
	"net/http"
	"testing"

	"leek-desktop/internal/store"
)

// A dialog or a drag is no edit unsaved: a refusal is weighed against what is
// saved however busy the app is, and stands over what is not.
func TestRefusalWhileBusy(t *testing.T) {
	// away changes what is to be sent, saved or not.
	away := func(a *pc, saved bool, change func()) {
		a.busy = true
		if !saved {
			a.disk = func() bool { return true }
		}
		change()
		a.busy, a.disk = false, nil
	}
	sites := map[string]func(t *testing.T, w *world, a *pc, saved bool){
		"saved": func(_ *testing.T, _ *world, a *pc, saved bool) {
			away(a, saved, func() { a.del("x") })
		},
		"the sign-in told again": func(t *testing.T, _ *world, a *pc, saved bool) {
			a.busy, a.dirty = true, !saved
			a.s.RemoveStock(full("x")) // with no Saved to weigh it
			if saved {
				if err := a.s.Save(); err != nil {
					t.Fatal(err)
				}
			}
			a.resume()
			a.busy = false
		},
		"nothing found to send": func(t *testing.T, w *world, a *pc, saved bool) {
			a.busy, a.dirty = true, !saved
			a.s.RemoveStock(full("x")) // with no Saved to weigh it
			if saved {
				if err := a.s.Save(); err != nil {
					t.Fatal(err)
				}
			}
			w.now = w.now.Add(batch)
			if j, _ := a.e.Next(w.now); j != nil {
				a.e.Done(j.Run(t.Context(), a.d), w.now)
				a.run()
			}
			a.busy = false
		},
	}
	for _, status := range []int{400, 413, 415, 422, 428} {
		for _, saved := range []bool{true, false} {
			for name, site := range sites {
				t.Run(fmt.Sprintf("%d/%s/saved=%v", status, name, saved), func(t *testing.T) {
					w := newWorld(t)
					a, _ := w.pair("a")
					a.add("x")
					w.srv.Next(http.MethodPut, fault(status))
					a.soon()
					if len(a.e.rejected) != 1 {
						t.Fatalf("%+v", a.e.Status())
					}
					site(t, w, a, saved)
					if got := len(a.e.rejected) == 0; got != saved {
						t.Fatalf("forgotten: %v", got)
					}
					if !saved {
						return
					}
					a.dirty = false
					a.add("x")
					a.soon()
					a.later()
					w.cloud("a", "x")
				})
			}
			t.Run(fmt.Sprintf("%d/answered late/saved=%v", status, saved), func(t *testing.T) {
				w := newWorld(t)
				a, _ := w.pair("a")
				a.add("x")
				w.srv.Next(http.MethodPut, fault(status))
				w.now = w.now.Add(batch)
				j, _ := a.next()
				r := j.Run(t.Context(), a.d)
				away(a, saved, func() { a.del("x") })
				a.busy, a.dirty = true, !saved
				a.e.Done(r, w.now)
				if got := len(a.e.rejected) == 0; got != saved {
					t.Fatalf("forgotten: %v", got)
				}
			})
			t.Run(fmt.Sprintf("%d/taken up again/saved=%v", status, saved), func(t *testing.T) {
				w, a, _ := held(t)
				w.srv.Next(http.MethodPut, fault(status))
				a.run()
				a.soon()
				if len(a.e.rejected) != 1 {
					t.Fatalf("%+v", a.e.Status())
				}
				a.busy, a.dirty = true, !saved
				if err := a.e.Resume(full("h"), w.now); err != nil {
					t.Fatal(err)
				}
				if got := len(a.e.rejected) == 0; got != saved {
					t.Fatalf("forgotten: %v", got)
				}
				a.edit(func(d *store.Data) {})
			})
		}
	}
}
