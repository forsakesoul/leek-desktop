package syncer

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncfake"
)

// A request that got nowhere counts once against the account that made it,
// whatever has become of what it was for, and otherwise changes nothing once
// stale.
func TestAFailureCountsThoughTheRequestIsStale(t *testing.T) {
	signOut := func(a *pc) { a.e.SignOut() }
	stale := map[string]func(a *pc){
		"nothing":      func(*pc) {},
		"withdrawn":    func(a *pc) { a.e.Withdraw() },
		"declined":     func(a *pc) { _ = a.e.Decline() },
		"disabled":     func(a *pc) { _, _ = a.e.Disable() },
		"restored":     func(a *pc) { a.e.Invalidate() },
		"another turn": func(a *pc) { a.resume() },
		"another grant": func(a *pc) {
			a.grant = "grant-new"
			a.resume()
		},
		"another account": func(a *pc) { a.signIn(other) },
		"signed out":      signOut,
	}
	// As the app does it: what was asked for is withdrawn first.
	for _, name := range []string{"declined", "disabled", "restored", "signed out"} {
		then := stale[name]
		stale["withdrawn and "+name] = func(a *pc) {
			a.e.Withdraw()
			then(a)
		}
	}
	const none, counted, held = 0, 1, 2
	status := func(code int) func(j *Job) Result {
		return func(j *Job) Result {
			return Result{job: j, res: account.Response{Sent: true, Status: code}}
		}
	}
	failed := func(err error) func(j *Job) Result {
		return func(j *Job) Result { return Result{job: j, res: account.Response{Sent: true}, err: err} }
	}
	results := map[string]struct {
		result      func(j *Job) Result
		read, write int // what a GET and another request get of it
	}{
		"disconnected": {failed(account.ErrNoAnswer), counted, counted},
		"500":          {status(500), counted, counted},
		"503":          {status(503), held, held},
		"503 with a time": {func(j *Job) Result {
			r := status(503)(j)
			r.res.RetryAfter = 2 * time.Minute
			return r
		}, held, held},
		"429": {status(429), held, held},
		"401": {status(401), held, held},
		"403": {status(403), none, none},
		"404": {status(404), none, none},
		"412": {status(412), none, none},
		"204": {func(j *Job) Result {
			r := status(204)(j)
			r.res.ETag, r.res.Generation = `"e"`, "g"
			return r
		}, counted, none},
		"session over": {failed(account.ErrSession), none, none},
		"no access":    {failed(account.ErrNoAccess), held, held},
		"called off":   {failed(context.Canceled), counted, counted},
	}
	cells := 0
	defer func() { t.Log("cells", cells) }()
	for kind, start := range kinds6 {
		for end, make := range stale {
			for name, x := range results {
				label := kind + ", " + end + ", " + name
				cells++
				w, a, job := start(t)
				was := a.e.gen
				make(a)
				old := a.e.gen != was || job.withdrawn
				before := a.e.Status()
				fails := a.e.fails[me]
				a.e.Done(x.result(job), w.now)
				want := x.write
				if job.req.Method == http.MethodGet {
					want = x.read
				}
				// Nothing waits for a request called off once it is stale.
				if name == "called off" && old {
					want = none
				}
				if n := a.e.fails[me] - fails; n != b2i(want == counted) {
					t.Errorf("%s: counted %d times", label, n)
				}
				if waits := a.e.wait[me].After(w.now); waits != (want != none) {
					t.Errorf("%s: waits %v", label, waits)
				}
				if !a.e.wait[other].IsZero() || a.e.fails[other] != 0 {
					t.Error(label, "counted against another account")
				}
				// What forbids going on with a consent that still stands holds
				// however stale the request; all else stale changes nothing.
				halts := before.Mode == On && (name == "403" || name == "404")
				// So does a 403 for the sign-in there still is.
				refuses := name == "403" && job.account == a.e.account && job.signed == a.e.grant
				after := a.e.Status()
				switch {
				case !old || halts:
				case after.Mode != before.Mode || after.Why != before.Why || after.Preview != nil || after.Delete != nil:
					t.Errorf("%s: %+v, was %+v", label, after, before)
				case refuses && (after.Failed != Unpermitted || after.Asked):
					t.Errorf("%s: not told: %+v", label, after)
				case !refuses && after.Failed != before.Failed:
					t.Errorf("%s: %+v, was %+v", label, after, before)
				}
				if want == none {
					continue
				}
				if j, _ := a.next(); j != nil {
					t.Error(label, "asked while waiting")
				}
				a.e.SignOut()
				a.signIn(me)
				if err := a.e.Preview(); err == nil {
					if j, _ := a.next(); j != nil {
						t.Error(label, "asked while waiting, signed in anew")
					}
				} else if !errors.Is(err, ErrNotNow) {
					t.Fatal(label, err)
				}
			}
		}
		// Called off by signing out, the account can be used again at once.
		w, a, job := start(t)
		signOut(a)
		a.e.Done(failed(context.Canceled)(job), w.now)
		a.signIn(me)
		_ = a.e.Preview()
		if j, _ := a.next(); j == nil && kind != "check" {
			t.Errorf("%s: not usable: %+v", kind, a.e.Status())
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// due is the request that is to go out now.
func due(a *pc) *Job {
	a.w.t.Helper()
	j, _ := a.next()
	if j == nil {
		a.w.t.Fatalf("nothing due: %+v", a.e.Status())
	}
	return j
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// kinds6 bring a request of each kind to where it is out.
var kinds6 = map[string]func(t *testing.T) (*world, *pc, *Job){
	"preview": func(t *testing.T) (*world, *pc, *Job) {
		w := newWorld(t)
		a := w.pc()
		a.signIn(me)
		must(t, a.e.Preview())
		return w, a, due(a)
	},
	"check": func(t *testing.T) (*world, *pc, *Job) {
		w := newWorld(t)
		a := unsureAt(t, w)
		must(t, a.e.Verify())
		return w, a, due(a)
	},
	"read before deleting": func(t *testing.T) (*world, *pc, *Job) {
		w := newWorld(t)
		a, _ := w.pair("a")
		must(t, a.e.AskDelete())
		return w, a, due(a)
	},
	"read": func(t *testing.T) (*world, *pc, *Job) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.now = w.now.Add(every + time.Minute)
		return w, a, due(a)
	},
	"upload": func(t *testing.T) (*world, *pc, *Job) {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("b")
		w.now = w.now.Add(2 * batch)
		return w, a, due(a)
	},
	"deletion": func(t *testing.T) (*world, *pc, *Job) {
		w := newWorld(t)
		a, _ := w.pair("a")
		must(t, a.e.AskDelete())
		a.run()
		must(t, a.e.Delete(w.now))
		return w, a, due(a)
	},
}

// unsureAt is a computer that cannot tell whether the list was deleted, past
// the wait that brought.
func unsureAt(t *testing.T, w *world) *pc {
	t.Helper()
	a, _ := w.pair("a")
	must(t, a.e.AskDelete())
	a.run()
	must(t, a.e.Delete(w.now))
	w.srv.Next(http.MethodDelete, syncfake.Fault{Drop: true})
	a.run()
	w.now = w.now.Add(time.Hour)
	return a
}
