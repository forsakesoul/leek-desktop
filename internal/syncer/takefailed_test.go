package syncer

import (
	"errors"
	"testing"

	"leek-desktop/internal/store"
)

// What came of the Enable that Fetch makes by itself is told by the engine
// alone: its error, or nothing where it went through or was not tried.
func TestWhyAFetchedListWasNotTaken(t *testing.T) {
	accounts := map[string]string{
		"an empty group": `{"version":1,"stocks":[],"top":[],"groups":[{"name":"g","codes":[]}],"sort":""}`,
		"stocks":         stocks,
	}
	datas := map[string]struct {
		set      func(a *pc)
		loseable bool // something here could be lost, so nothing is tried
	}{
		"untouched": {func(*pc) {}, false},
		"empty":     {func(a *pc) { a.set() }, false},
		"only kept": {func(a *pc) {
			a.set("a")
			a.e.s.Kept.Codes = a.s.Codes()
		}, false},
		"with lists of its own": {func(a *pc) { a.set("a") }, true},
	}
	type fault struct {
		arrange func(a *pc) // as the request is out
		want    error
	}
	faults := map[string]fault{
		"none":             {func(*pc) {}, nil},
		"data not written": {func(a *pc) { a.nolink = true }, ErrNotSaved},
		"state not written": {func(*pc) {
			writeFile = func(string, []byte) error { return errors.New("disk") }
		}, ErrNotSaved},
		"data damaged": {func(a *pc) { a.s.Broken = store.ErrDamaged }, ErrNotNow},
	}
	was := writeFile
	t.Cleanup(func() { writeFile = was })
	for account, body := range accounts {
		for data, d := range datas {
			for name, f := range faults {
				writeFile = was
				w := newWorld(t)
				w.srv.Store(me, []byte(body))
				a := w.pc()
				a.signIn(me)
				d.set(a)
				label := account + ", " + data + ", " + name
				if err := a.e.Fetch(); err != nil {
					t.Fatal(label, err)
				}
				job, _ := a.next()
				f.arrange(a)
				a.e.Done(job.Run(t.Context(), a.d), w.now)
				s := a.e.Status()
				switch {
				case d.loseable:
					if s.TakeFailed != nil || s.Mode == On || s.Preview == nil {
						t.Errorf("%s: %+v", label, s)
					}
				case f.want == nil:
					if s.TakeFailed != nil || s.Mode != On || s.Preview != nil {
						t.Errorf("%s: %+v", label, s)
					}
				default:
					if !errors.Is(s.TakeFailed, f.want) || s.Mode == On || s.Preview == nil {
						t.Errorf("%s: %v %+v", label, s.TakeFailed, s)
					}
				}
			}
		}
	}
}

const stocks = `{"version":1,"stocks":["sh600000"],"top":[],"groups":[],"sort":""}`

func TestWhatIsNotTakenSaysSoOnlyWhereTried(t *testing.T) {
	long := `{"version":1,"stocks":[],"top":[],"groups":[{"name":"nnnnnnnnnnnnnnnnnnnnn","codes":[]}],"sort":""}`
	for name, x := range map[string]struct {
		cloud func(w *world)
		grant bool
		mode  Mode
		why   Why
		want  error
	}{
		"never there":    {func(*world) {}, true, Unasked, "", nil},
		"deleted":        {func(w *world) { w.srv.Delete(me) }, true, Unasked, "", nil},
		"cannot be kept": {func(w *world) { w.srv.Store(me, []byte(long)) }, true, On, NameTooLong, nil},
		"an old sign-in": {func(w *world) { w.srv.Store(me, []byte(stocks)) }, false, Unasked, "", ErrSignInAgain},
	} {
		w := newWorld(t)
		x.cloud(w)
		a := w.pc()
		a.signIn(me)
		if !x.grant {
			a.grant = ""
			a.resume()
		}
		if err := a.e.Fetch(); err != nil {
			t.Fatal(name, err)
		}
		a.run()
		if s := a.e.Status(); s.Mode != x.mode || s.Why != x.why || s.TakeFailed != x.want {
			t.Errorf("%s: %v %+v", name, s.TakeFailed, s)
		}
	}
}

func TestWhatWasNotTakenIsForgotten(t *testing.T) {
	for name, then := range map[string]func(a *pc){
		"withdrawn": func(a *pc) { a.e.Withdraw() },
		"asked again": func(a *pc) {
			if err := a.e.Preview(); err != nil {
				a.w.t.Fatal(err)
			}
		},
		"enabled": func(a *pc) {
			a.nolink = false
			if err := a.e.Enable(false, a.w.now); err != nil {
				a.w.t.Fatal(err)
			}
		},
		"a deletion asked for": func(a *pc) {
			if err := a.e.AskDelete(); err != nil {
				a.w.t.Fatal(err)
			}
		},
		"restored":        func(a *pc) { a.e.Invalidate() },
		"another sign-in": func(a *pc) { a.signIn(me) },
	} {
		w := newWorld(t)
		w.srv.Store(me, []byte(stocks))
		a := w.pc()
		a.signIn(me)
		a.nolink = true
		if err := a.e.Fetch(); err != nil {
			t.Fatal(name, err)
		}
		a.run()
		if a.e.Status().TakeFailed == nil {
			t.Fatal(name, "not failed")
		}
		then(a)
		if s := a.e.Status(); s.TakeFailed != nil {
			t.Error(name, s.TakeFailed)
		}
	}
}
