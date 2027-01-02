package syncer

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
)

func (w *world) puts() (n int) {
	for _, r := range w.srv.Seen() {
		if r.Method == http.MethodPut {
			n++
		}
	}
	return n
}

// soon does what falls due within one batch.
func (c *pc) soon() {
	c.w.t.Helper()
	c.w.now = c.w.now.Add(batch)
	c.run()
}

// idle asks what is due many times over, as time passes.
func (c *pc) idle() {
	c.w.t.Helper()
	for range 10 {
		c.later()
	}
}

func many(from, n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("sh%06d", from+i))
	}
	return out
}

func TestOverALimitHere(t *testing.T) {
	groups := func(n int, name string) func(*store.Data) {
		return func(d *store.Data) {
			for i := range n {
				d.FundGroups = append(d.FundGroups, store.Group{Name: fmt.Sprint(name, i), Codes: []string{}})
			}
		}
	}
	for name, c := range map[string]struct {
		grow func(*store.Data)
		why  Why
	}{
		"codes":   {func(d *store.Data) { d.Stocks = append(d.Stocks, many(100000, 500)...) }, TooMany},
		"groups":  {groups(31, "g"), TooManyGroups},
		"name":    {groups(1, strings.Repeat("长", 20)), NameTooLong},
		"bytes":   {func(d *store.Data) { add(d, "usr_"+strings.Repeat("x", 1<<14)) }, TooBig},
		"control": {groups(1, "a\tb"), LocalInvalid},
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.edit(c.grow)
		held := len(a.s.Codes()) + len(a.s.FundGroups)
		before := w.puts()
		a.soon()
		a.idle()
		if s := a.e.Status(); s.Why != c.why || s.Mode != On || !s.Unsent || s.Ask != nil || w.puts() != before {
			t.Errorf("%s: %+v, %d", name, s, w.puts()-before)
		}
		if len(a.s.Codes())+len(a.s.FundGroups) != held {
			t.Error(name, "cut short")
		}
		w.cloud("a")
		a.edit(func(d *store.Data) { d.Stocks, d.FundGroups = []string{full("a"), full("b")}, []store.Group{} })
		a.soon()
		if s := a.e.Status(); s.Why != "" || s.Unsent {
			t.Errorf("%s, trimmed: %+v", name, s)
		}
		w.cloud("a", "b")
	}
}

// Each side is within the limits and the two together are not.
func TestOverALimitTogether(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.put(many(100000, 300)...)
	a.set(many(200000, 300)...)
	w.now = w.now.Add(every)
	a.run()
	if s := a.e.Status(); s.Why != TooMany || len(a.s.Codes()) != 300 {
		t.Fatalf("%+v", s)
	}
	before := w.puts()
	// A save that does not help: put together again, and still too much.
	a.add("b")
	a.soon()
	if s := a.e.Status(); s.Why != TooMany || w.puts() != before {
		t.Fatalf("%+v", s)
	}
	a.set(many(200000, 100)...)
	a.soon()
	l, _ := w.list()
	if s := a.e.Status(); s.Why != "" || s.Unsent || len(l.Stocks) != 400 || len(a.s.Codes()) != 400 {
		t.Fatalf("%+v %d %d", s, len(l.Stocks), len(a.s.Codes()))
	}
}

// What the account holds may be more than it would take now: it is read, and
// said why it cannot be saved.
func TestOverALimitAtTheAccount(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Store(me, []byte(`{"version":1,"stocks":[],"top":[],"groups":[{"name":"`+strings.Repeat("n", 21)+`","codes":[]}],"sort":""}`))
	w.now = w.now.Add(every)
	a.run()
	if s := a.e.Status(); s.Why != NameTooLong || s.Mode != On || len(a.s.FundGroups) != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestRefusedBodyIsNotSentAgain(t *testing.T) {
	for status, why := range map[int]Why{400: Rejected, 413: TooBig, 415: Rejected, 422: OverLimit, 428: Rejected} {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("b")
		w.srv.Next(http.MethodPut, syncfake.Fault{Status: status})
		before := w.puts()
		a.soon()
		a.idle()
		if s := a.e.Status(); s.Why != why || s.Mode != On || !s.Unsent || w.puts() != before+1 || a.e.s.Send != nil {
			t.Errorf("%d: %+v, %d", status, s, w.puts()-before)
		}
		a.has("a", "b")
		w.cloud("a")
		a.add("c")
		a.soon()
		if s := a.e.Status(); s.Why != "" || s.Unsent {
			t.Errorf("%d, changed: %+v", status, s)
		}
		w.cloud("a", "b", "c")
	}
}

// A body refused when sent again was not taken the first time either.
func TestRefusedBodySentAgain(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("b")
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	a.soon()
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 422})
	before := w.puts()
	a.idle()
	if s := a.e.Status(); s.Why != OverLimit || a.e.s.Send != nil || w.puts() > before+2 {
		t.Fatalf("%+v, %d", s, w.puts()-before)
	}
}

// reopen is another computer deleting the list and making it again.
func (w *world) reopen(codes ...string) {
	w.srv.Delete(me)
	w.put(codes...)
}

func TestMadeAgainElsewhere(t *testing.T) {
	for name, before := range map[string]func(w *world, b *pc){
		"nothing unsent":  func(*world, *pc) {},
		"a change unsent": func(_ *world, b *pc) { b.add("c") },
		"a Send of unknown outcome": func(w *world, b *pc) {
			b.add("c")
			w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
			b.soon()
			if b.e.s.Send == nil {
				w.t.Fatal("nothing pending")
			}
		},
	} {
		w := newWorld(t)
		_, b := w.pair("a", "h")
		before(w, b)
		was := sorted(b.s.Codes())
		w.reopen("d")
		sent := w.puts()
		b.idle()
		if s := b.e.Status(); s.Mode != Confirm || s.Why != Reopened || w.puts() > sent+1 {
			t.Errorf("%s: %+v, %d", name, s, w.puts()-sent)
		}
		if got := sorted(b.s.Codes()); got != was {
			t.Error(name, "changed here", got)
		}
		w.cloud("d")
		b.open()
		b.later()
		if s := b.e.Status(); s.Why != Reopened {
			t.Errorf("%s, opened again: %+v", name, s)
		}
		b.enable()
		if s := b.e.Status(); s.Mode != On || s.Why != "" {
			t.Errorf("%s, agreed again: %+v", name, s)
		}
	}
}

func TestGenerations(t *testing.T) {
	none, comma, other := "", "a,b", "another"
	for name, c := range map[string]struct {
		method string
		bad    *string
		mode   Mode
		why    Why
	}{
		"none on a read":    {http.MethodGet, &none, On, Failed},
		"not one":           {http.MethodGet, &comma, On, Failed},
		"another on a read": {http.MethodGet, &other, Confirm, Reopened},
		"none on a save":    {http.MethodPut, &none, On, Failed},
		"another on a save": {http.MethodPut, &other, Confirm, Reopened},
	} {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("b")
		w.srv.Next(c.method, syncfake.Fault{Generation: c.bad})
		if c.method == http.MethodGet {
			w.now = w.now.Add(every)
			a.run()
		} else {
			a.soon()
		}
		if s := a.e.Status(); s.Mode != c.mode || s.Why != c.why {
			t.Errorf("%s: %+v", name, s)
		}
		a.has("a", "b")
	}
}

func TestNoLeave(t *testing.T) {
	denied := syncfake.Fault{Status: http.StatusForbidden}
	// stopped is a computer told it has no leave, and nothing else of it.
	stopped := func(t *testing.T, w *world, a *pc, mode Mode) {
		t.Helper()
		before := requests(w)
		a.idle()
		if s := a.e.Status(); s.Mode != mode || s.Why != Unpermitted || !s.Wait.IsZero() || requests(w) != before || a.e.account != me {
			t.Errorf("%+v, %d", s, requests(w)-before)
		}
		a.enable()
		if s := a.e.Status(); mode == Confirm && (s.Mode != On || s.Why != "") {
			t.Errorf("agreed again: %+v", s)
		}
	}
	t.Run("a read", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.srv.Next(http.MethodGet, denied)
		w.now = w.now.Add(every)
		a.run()
		stopped(t, w, a, Confirm)
	})
	t.Run("a save", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("b")
		w.srv.Next(http.MethodPut, denied)
		a.soon()
		stopped(t, w, a, Confirm)
		w.cloud("a", "b")
	})
	t.Run("a deletion", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		w.srv.Next(http.MethodDelete, denied)
		if err := a.e.Delete(a.w.now); err != nil {
			t.Fatal(err)
		}
		a.run()
		stopped(t, w, a, Confirm)
	})
	t.Run("a preview", func(t *testing.T) {
		w := newWorld(t)
		a := w.pc()
		w.srv.AdmitPlain("token-me", me)
		if err := a.e.Preview(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if s := a.e.Status(); s.Why != "" || s.Failed != Unpermitted || s.Preview != nil || !s.Wait.IsZero() {
			t.Fatalf("%+v", s)
		}
		w.srv.Admit("token-me", me)
		a.enable()
		if s := a.e.Status(); s.Mode != On || s.Why != "" {
			t.Fatalf("%+v", s)
		}
	})
	t.Run("before a deletion", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.srv.Next(http.MethodGet, denied)
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if s := a.e.Status(); s.Why != Unpermitted || s.Failed != Unpermitted || s.Delete != nil {
			t.Fatalf("%+v", s)
		}
	})
}

func TestServiceOff(t *testing.T) {
	// stops is that nothing more is asked, however long it is left.
	stops := func(t *testing.T, w *world, a *pc, mode Mode, why Why) {
		t.Helper()
		before := requests(w)
		a.idle()
		if s := a.e.Status(); s.Mode != mode || s.Why != why || requests(w) != before {
			t.Errorf("%+v, %d", s, requests(w)-before)
		}
	}
	t.Run("turning on for the first time", func(t *testing.T) {
		w := newWorld(t)
		w.srv.Shut(true)
		a := w.pc()
		a.set("a")
		a.enable()
		a.soon()
		stops(t, w, a, Confirm, Missing)
		w.srv.Shut(false)
		a.enable()
		a.soon()
		w.cloud("a")
	})
	t.Run("synced, and reading", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.srv.Shut(true)
		w.now = w.now.Add(every)
		a.run()
		stops(t, w, a, Confirm, Missing)
		w.srv.Shut(false)
		a.enable()
		w.cloud("a")
	})
	t.Run("synced, and saving", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.srv.Shut(true)
		a.add("b")
		a.soon()
		stops(t, w, a, Confirm, Missing)
		w.srv.Shut(false)
		a.enable()
		w.cloud("a", "b")
	})
	t.Run("asked what to delete", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.srv.Shut(true)
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if a.e.Status().Delete != nil {
			t.Error("said to have nothing")
		}
		stops(t, w, a, Confirm, Missing)
	})
	t.Run("deleting", func(t *testing.T) {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		w.srv.Shut(true)
		if err := a.e.Delete(a.w.now); err != nil {
			t.Fatal(err)
		}
		a.run()
		stops(t, w, a, Off, Missing)
		a.open()
		stops(t, w, a, Off, Missing)
		w.srv.Shut(false)
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if err := a.e.Delete(a.w.now); err != nil {
			t.Fatal(err)
		}
		a.run()
		if s := a.e.Status(); s.Mode != Deleted {
			t.Errorf("%+v", s)
		}
	})
}
