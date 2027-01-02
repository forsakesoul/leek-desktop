package syncer

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"leek-desktop/internal/syncfake"
)

// headers are the conditions of the uploads made from the nth request on.
func (w *world) headers(from int) (out []string) {
	for _, r := range w.srv.Seen()[from:] {
		if r.Method == http.MethodPut {
			switch {
			case r.IfNoneMatch != "":
				out = append(out, "none "+r.IfNoneMatch)
			default:
				out = append(out, "match "+r.IfMatch)
			}
		}
	}
	return out
}

// waiting is a computer that has turned the sync on and has no base yet, by
// what it saw at the account. With send, an upload of it is not answered.
func waiting(t *testing.T, cloud CloudState, send bool) (w *world, a *pc, tomb string) {
	t.Helper()
	w = newWorld(t)
	a = w.pc()
	a.set("a")
	switch cloud {
	case Gone:
		w.put("c")
		tomb = w.srv.Delete(me)
	case Present:
		w.put("c")
		a.busy = true // what was seen cannot be taken in yet
	}
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if err := a.e.Enable(cloud == Gone, w.now); err != nil {
		t.Fatal(err)
	}
	if send {
		w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
		a.run()
		if a.e.s.Send == nil {
			t.Fatal("nothing pending")
		}
	}
	if s := a.e.s; s.Start == nil || s.Start.Cloud != cloud || s.Base != "" {
		t.Fatalf("%+v", s)
	}
	return w, a, tomb
}

// Every cell of what a read calls for while there is no base, read for itself
// and read before a deletion.
func TestFirstReads(t *testing.T) {
	const (
		onStart = iota // still waiting
		onBase
	)
	// as the account is when read
	fault404 := func(w *world, _ *pc) { w.srv.Next(http.MethodGet, syncfake.Fault{Status: 404}) }
	as := func(*world, *pc) {}
	others := func(w *world, _ *pc) { w.put("q") }
	echo := func(w *world, a *pc) { w.srv.Store(me, []byte(a.e.s.Send.Body)) }
	gone := func(w *world, _ *pc) { w.srv.Delete(me) }
	again := func(w *world, _ *pc) { w.put("c"); w.srv.Delete(me) }
	anew := func(w *world, _ *pc) { w.reopen("q") }

	type after struct {
		mode  Mode
		why   Why
		at    int // of On
		here  string
		cloud string // "" for none
		puts  []string
	}
	for _, c := range []struct {
		name  string
		start CloudState
		send  bool
		then  func(*world, *pc)
		read  after
		// Of a read before a deletion: what it shows, or where it shows nothing
		// and no upload is pending, how things stand after it. One with an upload
		// pending shows nothing and leaves all as it was, and once either is over
		// the sync reads for itself.
		look after
		ask  *DeleteAsk
	}{
		{name: "never, 404", start: Never, then: as,
			read: after{mode: On, at: onBase, here: "a", cloud: "a", puts: []string{"none *"}},
			ask:  &DeleteAsk{Stage: DeleteShown, Cancel: true, Cloud: Never}},
		{name: "never, 404, sent", start: Never, send: true, then: as,
			read: after{mode: On, at: onBase, here: "a", cloud: "a", puts: []string{"none *"}}},
		{name: "never, 200", start: Never, then: others,
			read: after{mode: Confirm, why: Changed, here: "a", cloud: "q"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "never, 200 other than sent", start: Never, send: true, then: others,
			read: after{mode: Confirm, why: Changed, here: "a", cloud: "q"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "never, 200 as sent", start: Never, send: true, then: echo,
			read: after{mode: On, at: onBase, here: "a", cloud: "a"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "never, 410", start: Never, then: again,
			read: after{mode: Deleted, here: "a"}, look: after{mode: Deleted, here: "a"}},
		{name: "never, 410, sent", start: Never, send: true, then: again,
			read: after{mode: Deleted, here: "a"}},

		{name: "gone, the same mark", start: Gone, then: as,
			read: after{mode: On, at: onBase, here: "a", cloud: "a", puts: []string{"match TOMB"}},
			look: after{mode: Deleted, here: "a"}},
		{name: "gone, the same mark, sent", start: Gone, send: true, then: as,
			read: after{mode: On, at: onBase, here: "a", cloud: "a", puts: []string{"match TOMB"}}},
		{name: "gone, another mark", start: Gone, then: again,
			read: after{mode: Deleted, here: "a"}, look: after{mode: Deleted, here: "a"}},
		{name: "gone, another mark, sent", start: Gone, send: true, then: again,
			read: after{mode: Deleted, here: "a"}},
		{name: "gone, 200", start: Gone, then: anew,
			read: after{mode: Confirm, why: Changed, here: "a", cloud: "q"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "gone, 200 other than sent", start: Gone, send: true, then: anew,
			read: after{mode: Confirm, why: Changed, here: "a", cloud: "q"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "gone, 200 as sent", start: Gone, send: true, then: echo,
			read: after{mode: On, at: onBase, here: "a", cloud: "a"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "gone, 404", start: Gone, then: fault404,
			read: after{mode: Confirm, why: Missing, here: "a"},
			look: after{mode: Confirm, why: Missing, here: "a"}},
		{name: "gone, 404, sent", start: Gone, send: true, then: fault404,
			read: after{mode: Confirm, why: Missing, here: "a"}},

		{name: "present, the same generation", start: Present, then: func(w *world, _ *pc) { w.put("c", "q") },
			read: after{mode: On, at: onBase, here: "a c q", cloud: "a c q", puts: []string{"match ETAG"}},
			ask:  &DeleteAsk{DeleteShown, true, Present, 2}},
		{name: "present, another generation", start: Present, then: anew,
			read: after{mode: Confirm, why: Reopened, here: "a", cloud: "q"},
			ask:  &DeleteAsk{DeleteShown, true, Present, 1}},
		{name: "present, 410", start: Present, then: gone,
			read: after{mode: Deleted, here: "a"}, look: after{mode: Deleted, here: "a"}},
		{name: "present, 404", start: Present, then: fault404,
			read: after{mode: Confirm, why: Missing, here: "a", cloud: "c"},
			look: after{mode: Confirm, why: Missing, here: "a", cloud: "c"}},
	} {
		for _, look := range []bool{false, true} {
			name := c.name + ", read"
			if look {
				name = c.name + ", before deleting"
			}
			t.Run(name, func(t *testing.T) {
				w, a, tomb := waiting(t, c.start, c.send)
				c.then(w, a)
				_, etag, _ := w.srv.Stored(me)
				a.busy = false
				w.now = w.now.Add(every)
				from := len(w.srv.Seen())
				check := func(want after) {
					t.Helper()
					s := a.e.Status()
					if s.Mode != want.mode || s.Why != want.why {
						t.Errorf("%+v", s)
					}
					a.has(words(want.here)...)
					if l, _ := w.list(); sorted(codes(l)) != wantCodes(want.cloud) {
						t.Errorf("account: %v, want %s", codes(l), want.cloud)
					}
					puts := slices.Clone(want.puts)
					for i := range puts {
						switch puts[i] {
						case "match TOMB":
							puts[i] = "match " + tomb
						case "match ETAG":
							puts[i] = "match " + etag
						}
					}
					if got := w.headers(from); !slices.Equal(got, puts) {
						t.Errorf("sent %v, want %v", got, puts)
					}
					kept, bad := load(a.dir)
					if bad != "" || kept.Mode != want.mode ||
						(kept.Start != nil) != (want.mode == On && want.at == onStart) ||
						(kept.Base != "") != (want.mode == On && want.at == onBase) {
						t.Errorf("on disk: %q %+v", bad, kept)
					}
				}
				if !look {
					a.one()
					a.run()
					check(c.read)
					return
				}
				there, _ := w.list()
				if err := a.e.AskDelete(); err != nil {
					t.Fatal(err)
				}
				a.one()
				waits := after{mode: On, at: onStart, here: "a", cloud: strings.Join(codes(there), " ")}
				// What became of the unanswered upload is still told.
				if c.send {
					waits.why = Failed
				}
				switch s := a.e.Status(); {
				case c.ask != nil:
					if s.Delete == nil || *s.Delete != *c.ask {
						t.Errorf("shown %+v, want %+v", s.Delete, c.ask)
					}
					check(waits)
				case c.send:
					if s.Delete != nil || s.Failed != Uncertain {
						t.Errorf("%+v", s)
					}
					check(waits)
				default:
					if s.Delete != nil {
						t.Errorf("shown %+v", s.Delete)
					}
					check(c.look)
					return
				}
				a.e.CancelDelete()
				// The answer that was made up is made up again.
				if strings.HasPrefix(c.name, "gone, 404") {
					c.then(w, a)
				}
				a.run()
				check(c.read)
			})
		}
	}
}

func words(s string) []string { return strings.Fields(s) }

func wantCodes(s string) string { return want(words(s)...) }
