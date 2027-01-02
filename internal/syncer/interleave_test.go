package syncer

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

type scene struct {
	w *world
	a *pc
	// mend lets the state be written again, where it could not.
	mend func()
	// neverSaw is a consent given where the account had never had a list.
	neverSaw bool
	// mustAsk is that nothing may be sent before the sync has stopped for the
	// user, and shrinks that codes may rightly go from here.
	mustAsk, shrinks bool
}

// onDisk are the ways an engine may stand with something pending.
var onDisk = map[string]func(t *testing.T) scene{
	"aligned": func(t *testing.T) scene {
		w := newWorld(t)
		a, _ := w.pair("a")
		return scene{w: w, a: a}
	},
	"unsent": func(t *testing.T) scene {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		return scene{w: w, a: a}
	},
	"send": func(t *testing.T) scene {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.srv.Next(http.MethodPut, fault(500))
		a.soon()
		return pending(t, w, a, true, false)
	},
	"apply, data not replaced": func(t *testing.T) scene { return applied(t, false, "before") },
	"apply, data replaced":     func(t *testing.T) scene { return applied(t, false, "after") },
	"apply, data changed since": func(t *testing.T) scene {
		return applied(t, false, "neither")
	},
	"deletion unsure": func(t *testing.T) scene {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if err := a.e.Delete(w.now); err != nil {
			t.Fatal(err)
		}
		w.srv.Next(http.MethodDelete, fault(500))
		a.run()
		if s := a.e.Status(); s.Why != Unsure {
			t.Fatalf("%+v", s)
		}
		// Past the wait of the failure.
		w.now = w.now.Add(every)
		return scene{w: w, a: a}
	},
	"much deleted elsewhere": func(t *testing.T) scene {
		w := newWorld(t)
		a, _ := w.pair("a", "b", "c", "d", "e", "f")
		w.put("a")
		return scene{w: w, a: a, shrinks: true}
	},
	"send and apply, data not replaced": func(t *testing.T) scene { return applied(t, true, "before") },
	"send and apply, data replaced":     func(t *testing.T) scene { return applied(t, true, "after") },
	"send and apply, data changed since": func(t *testing.T) scene {
		return applied(t, true, "neither")
	},
	"data swapped unannounced": func(t *testing.T) scene {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		if err := a.s.Swap(func(d *store.Data) { d.Link = "another" }); err != nil {
			t.Fatal(err)
		}
		return scene{w: w, a: a, mustAsk: true}
	},
	"start never":        first(Never, false),
	"start never, send":  first(Never, true),
	"start gone":         first(Gone, false),
	"start gone, send":   first(Gone, true),
	"start present":      first(Present, false),
	"stop owed, disk on": owedStop,
}

func pending(t *testing.T, w *world, a *pc, send, apply bool) scene {
	t.Helper()
	if (a.e.s.Send != nil) != send || (a.e.s.Apply != nil) != apply {
		t.Fatalf("send %v apply %v", a.e.s.Send, a.e.s.Apply)
	}
	return scene{w: w, a: a}
}

func first(cloud CloudState, send bool) func(t *testing.T) scene {
	return func(t *testing.T) scene {
		w, a, _ := waiting(t, cloud, send)
		a.busy = false
		return scene{w: w, a: a, neverSaw: cloud == Never}
	}
}

// applied is a change of the data the app ended in the middle of.
func applied(t *testing.T, send bool, data string) scene {
	t.Helper()
	w := newWorld(t)
	a, _ := w.pair("a")
	there := []string{"a", "d"}
	if send {
		a.add("x")
		lose(w)
		a.soon()
		there = []string{"a", "x", "d"}
	}
	w.put(there...)
	was := writeFile
	if data == "before" {
		writeFile = func(path string, b []byte) error {
			err := was(path, b)
			if bytes.Contains(b, []byte(`"apply"`)) {
				panic(crash{})
			}
			return err
		}
	} else {
		a.replaced = func() { panic(crash{}) }
	}
	ended := crashes(a.later)
	writeFile, a.replaced = was, nil
	if !ended {
		t.Fatal("did not end")
	}
	a.s = store.Open(a.dir)
	if data == "neither" {
		add(&a.s.Data, "y")
		if err := a.s.Save(); err != nil {
			t.Fatal(err)
		}
	}
	a.open()
	sc := pending(t, w, a, send, true)
	sc.mustAsk = data == "neither"
	return sc
}

// owedStop is a refusal that could not be written: the file still says On.
func owedStop(t *testing.T) scene {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	down := false
	was := writeFile
	t.Cleanup(func() { writeFile = was })
	w.srv.Next(http.MethodPut, fault(403))
	w.now = w.now.Add(batch)
	j, _ := a.next()
	r := j.Run(t.Context(), a.d)
	writeFile = func(path string, b []byte) error {
		if down {
			return errors.New("disk")
		}
		return was(path, b)
	}
	down = true
	a.e.Done(r, w.now)
	if a.e.owed == nil || a.e.s.Mode != On {
		t.Fatal("not owed")
	}
	return scene{w: w, a: a, mend: func() { down = false }}
}

var flights = []string{"none", "read", "send", "look"}

var operations = []string{"none", "ask then cancel", "ask and wait", "ask and delete", "cancel and ask again",
	"disable", "preview", "preview, then ask to delete", "preview, then verify",
	"fetch, then withdraw", "fetch, withdrawn on the way"}

var answers = map[string]func(w *world, method string){
	"as it is": func(*world, string) {},
	"403":      func(w *world, m string) { w.srv.Next(m, fault(403)) },
	"404":      func(w *world, m string) { w.srv.Next(m, fault(404)) },
	"410":      func(w *world, _ string) { w.srv.Delete(me) },
	"412":      func(w *world, m string) { w.srv.Next(m, fault(412)) },
	"422":      func(w *world, m string) { w.srv.Next(m, fault(422)) },
	"lost":     func(w *world, m string) { w.srv.Next(m, syncfake.Fault{Drop: true}) },
	// The status comes and the body does not.
	"404 cut short": func(w *world, m string) { w.srv.Next(m, fault(404)) },
	// And another computer then stores what was refused.
	"422, made elsewhere": func(w *world, m string) { w.srv.Next(m, fault(422)) },
}

// walk is one scene taken through a request under way, what the user does
// meanwhile, and an answer.
type walk struct {
	scene
	t          *testing.T
	answer     string
	unreadable bool
	answered   bool
	// faulted is the Job the answer was made up for.
	faulted *Job
	// wantRead is that a deletion was called off and nothing read since.
	wantRead bool
	// asked is what the last thing asked of the account found there, where that
	// was a preview: nil while a later one is on its way, or after it.
	asked *found
	// shown is the version a deletion shows, and confirmed the one the user
	// has said yes to deleting.
	shown, confirmed string
	// refused are the consents that an answer has forbidden going on with.
	refused map[string]bool
}

func (k *walk) step(j *Job) {
	k.t.Helper()
	// Only an On sends, and only what the user confirmed deletes.
	if s := k.a.e.latest(); j.req.Method == http.MethodPut && (s.Mode != On || s.Apply != nil ||
		j.grant != k.a.grant || j.link != k.a.s.Data.Link || k.mustAsk || k.refused[j.grant+j.link]) {
		k.t.Fatalf("sends while %+v, must ask %v, %+v", s, k.mustAsk, k.a.e.Status())
	}
	if j.req.Method == http.MethodDelete {
		if got := j.req.Header.Get("If-Match"); k.confirmed == "" || got != k.confirmed {
			k.t.Fatalf("deletes %s, confirmed %q", got, k.confirmed)
		}
		k.confirmed = ""
	}
	if k.wantRead && (j.kind == jobRead || j.kind == jobSend) {
		if j.req.Method != http.MethodGet {
			k.t.Fatalf("%s before anything was read: %+v", j.req.Method, k.a.e.Status())
		}
		k.wantRead = false
	}
	k.done(k.run(j))
}

// run makes the request, with the answer made up for the first one.
func (k *walk) run(j *Job) Result {
	if !k.answered {
		k.answered, k.faulted = true, j
		answers[k.answer](k.w, j.req.Method)
	}
	r := j.Run(k.t.Context(), k.a.d)
	if j == k.faulted && k.answer == "404 cut short" && r.res.Status == http.StatusNotFound {
		r.res.Body, r.err = nil, account.ErrNoAnswer
	}
	return r
}

// found is what a preview read.
type found struct {
	cloud      CloudState
	etag, body string
	there      int
}

// inquired takes note of a new inquiry, which outdates what was read before.
func (k *walk) inquired(err error) error {
	if err == nil {
		k.asked = nil
	}
	return err
}

// enable turns the sync on, which may only go by what was read last.
func (k *walk) enable() error {
	k.t.Helper()
	seen := k.asked
	err := k.a.e.Enable(true, k.w.now)
	if err != nil {
		return err
	}
	if seen == nil {
		k.t.Fatalf("turned on by an outdated preview: %+v", k.a.e.Status())
	}
	k.asked = nil
	switch s := k.a.e.latest(); {
	case s.Mode != On:
	case s.Start != nil:
		if s.Start.Cloud != seen.cloud || seen.cloud != Never && s.Start.ETag != seen.etag {
			k.t.Fatalf("started from %+v, read %+v", s.Start, seen)
		}
	case s.ETag != seen.etag || s.Base != seen.body:
		k.t.Fatalf("took in %s %s, read %+v", s.ETag, s.Base, seen)
	}
	return nil
}

// note records what a preview's answer said.
func (k *walk) note(r Result) {
	seen := &found{cloud: Never}
	switch r.res.Status {
	case http.StatusOK:
		l, err := watch.Decode(r.res.Body)
		if err != nil {
			k.t.Fatal(err)
		}
		b, err := watch.Canonical(l)
		if err != nil {
			k.t.Fatal(err)
		}
		seen = &found{Present, r.res.ETag, string(b), len(codes(l))}
	case http.StatusGone:
		seen = &found{cloud: Gone, etag: r.res.ETag}
	}
	k.asked = seen
}

func (k *walk) cancel() {
	if d := k.a.e.Status().Delete; d != nil && d.Cancel {
		k.wantRead = true
	}
	k.a.e.CancelDelete()
}

func (k *walk) done(r Result) {
	k.t.Helper()
	if k.unreadable {
		k.a.unreadable()
	}
	j := r.job
	before, del := k.a.e.latest(), k.a.e.del
	stale := j.kind == jobLook && del != nil && del.job != j
	current := j.kind == jobLook && del != nil && del.job == j && j.gen == k.a.e.gen
	preview := j.kind == jobPreview && j.gen == k.a.e.gen
	k.a.e.Done(r, k.w.now)
	status := r.res.Status
	if preview && k.a.e.preview != nil {
		k.note(r)
	}
	if j == k.faulted && k.answer == "422, made elsewhere" && j.req.Method == http.MethodPut {
		k.w.srv.Store(me, j.req.Body)
	}
	if current && k.a.e.del != nil && k.a.e.del.Stage == DeleteShown {
		k.shown = r.res.ETag
	}
	// A 403 forbids going on; so does a 404 to an upload, or to the sync's own
	// read where the account has had a list.
	if status == http.StatusForbidden && (j.kind == jobRead || j.kind == jobSend || j.kind == jobLook) ||
		status == http.StatusNotFound && (j.kind == jobSend || j.kind == jobRead && !k.neverSaw) {
		k.refused[j.grant+j.link] = true
		if s := k.a.e.latest(); s.Mode == On && s.Grant == j.grant && s.Link == j.link {
			k.t.Fatalf("goes on after %d: %+v", status, k.a.e.Status())
		}
	}
	// With an upload or a change under way, a list not there says nothing yet.
	// A read before a deletion cut short is only a failed read.
	if current && !k.unreadable && (before.Send != nil || before.Apply != nil) &&
		(status == http.StatusNotFound && r.err == nil || status == http.StatusGone && r.res.Generation != "") {
		if s := k.a.e.Status(); s.Mode != On || s.Delete != nil || s.Failed != Uncertain {
			k.t.Fatalf("concluded on %d: %+v", status, s)
		}
	}
	if stale && k.a.e.del != nil && k.a.e.del.Stage != DeleteQueued {
		k.t.Fatalf("an old read was taken for a new one: %+v", k.a.e.del)
	}
	k.coherent()
	if k.unreadable {
		k.unreadable = false
		k.a.resume()
		k.coherent()
	}
}

// coherent is what Status may never say.
func (k *walk) coherent() {
	k.t.Helper()
	s := k.a.e.Status()
	if s.Mode != On {
		k.mustAsk, k.wantRead = false, false
	}
	bad := s.Mode != On && (s.Unsent || s.Ask != nil)
	// A preview is what was read last, and not beside an On.
	if p := s.Preview; p != nil {
		bad = bad || s.Mode == On || k.asked == nil || p.Cloud != k.asked.cloud || p.There != k.asked.there
	}
	// Nothing is still refused where nothing is still to be sent.
	bad = bad || (s.Why == OverLimit || s.Why == Rejected) && !s.Unsent
	if d := s.Delete; d != nil {
		shown := d.Stage == DeleteShown || d.Stage == DeleteSent
		bad = bad || s.Ask != nil || d.Cancel != (d.Stage != DeleteSent) || (d.Cloud != "") != shown ||
			d.Codes > 0 && d.Cloud != Present
	}
	if bad {
		k.t.Fatalf("%+v, delete %+v", s, s.Delete)
	}
}

func (k *walk) drain() {
	k.t.Helper()
	for range 40 {
		j, _ := k.a.next()
		if j == nil {
			return
		}
		k.step(j)
	}
	k.t.Fatalf("never done: %+v %v", k.a.e.Status(), k.w.srv.Seen())
}

func methods(w *world, method string) (n int) {
	for _, r := range w.srv.Seen() {
		if r.Method == method {
			n++
		}
	}
	return n
}

// quiet checks that a sync that has stopped stays stopped, however long.
func (k *walk) quiet() {
	k.t.Helper()
	if k.a.e.Status().Mode == On {
		return
	}
	puts, deletes := methods(k.w, http.MethodPut), methods(k.w, http.MethodDelete)
	for range 3 {
		k.w.now = k.w.now.Add(every + time.Minute)
		k.drain()
	}
	if s := k.a.e.Status(); s.Mode == On || methods(k.w, http.MethodPut) != puts || methods(k.w, http.MethodDelete) != deletes {
		k.t.Fatalf("went on by itself: %+v", s)
	}
}

// recover does what a user would until both sides are the same again.
func (k *walk) recover() {
	k.t.Helper()
	a := k.a
	verified := false
	for range 30 {
		k.w.now = k.w.now.Add(2 * time.Hour)
		k.drain()
		var err error
		switch s := a.e.Status(); {
		case a.e.asked(): // waiting out a failure
		case s.Delete != nil:
			k.cancel()
		case s.Ask != nil:
			err = a.e.Approve(k.w.now)
		// Finding the list still there leaves it unsure: on to a preview.
		case s.Why == Unsure && !verified:
			verified = true
			err = k.inquired(a.e.Verify())
		// A refused list is changed, and changed back.
		case s.Why == OverLimit || s.Why == Rejected || s.Why == TooBig:
			a.add("v")
			a.del("v")
		case s.Mode == On:
			// With a request yet to be waited out, not all has been read.
			if !s.Unsent && s.Why == "" && !s.Wait.After(k.w.now) {
				return
			}
		case s.Preview != nil:
			err = k.enable()
		default:
			err = k.inquired(a.e.Preview())
		}
		if err != nil {
			k.t.Fatalf("%v: %+v", err, a.e.Status())
		}
		k.coherent()
	}
	k.t.Fatalf("stuck: %+v", a.e.Status())
}

func (k *walk) same() {
	k.t.Helper()
	l, state := k.w.list()
	there, err := watch.Encode(l)
	if err != nil {
		k.t.Fatal(err)
	}
	here, err := watch.Encode(k.a.s.Watchlist(k.a.e.mine().Kept))
	if err != nil {
		k.t.Fatal(err)
	}
	if state != syncfake.Present || string(here) != string(there) {
		k.t.Fatalf("apart: %v\n%s\n%s", state, here, there)
	}
}

func (k *walk) operate(op string, flight *Job) {
	k.t.Helper()
	a := k.a
	var held *Result
	// finish answers the request under way, if there still is one.
	finish := func() {
		if flight != nil {
			k.done(*held)
			flight = nil
		}
	}
	if flight != nil {
		r := k.run(flight)
		held = &r
	}
	ask := func() bool {
		err := k.inquired(a.e.AskDelete())
		if err != nil && !errors.Is(err, ErrNotNow) {
			k.t.Fatal(err)
		}
		k.coherent()
		return err == nil
	}
	switch op {
	case "ask then cancel":
		if ask() {
			k.cancel()
		}
		finish()
	case "ask and wait":
		asked := ask()
		finish()
		k.drain()
		if d := a.e.Status().Delete; asked && d != nil && d.Stage == DeleteShown {
			n := requests(k.w)
			k.w.now = k.w.now.Add(asking - time.Second)
			k.drain()
			if requests(k.w) != n {
				k.t.Fatal("synced while shown")
			}
			// Confirmed the moment it has run out, with nothing else asked first.
			k.w.now = k.w.now.Add(time.Second)
			if err := a.e.Delete(a.w.now); !errors.Is(err, ErrNotNow) {
				k.t.Fatal("a confirmation outlived what was shown:", err)
			}
			k.drain()
		}
	case "ask and delete":
		ask()
		finish()
		k.drain()
		if d := a.e.Status().Delete; d != nil && d.Cloud == Present && d.Stage == DeleteShown {
			switch err := a.e.Delete(a.w.now); {
			case err == nil:
				k.confirmed = k.shown
			case !errors.Is(err, ErrNotSaved):
				k.t.Fatal(err)
			}
		}
	case "cancel and ask again":
		k.cancel()
		ask()
		finish()
	case "disable":
		_, err := a.e.Disable()
		if err != nil && !errors.Is(err, ErrNotNow) && !errors.Is(err, ErrNotSaved) {
			k.t.Fatal(err)
		}
		finish()
	case "preview":
		if err := k.inquired(a.e.Preview()); err != nil && !errors.Is(err, ErrNotNow) {
			k.t.Fatal(err)
		}
		finish()
	case "sign in anew":
		a.signIn(me)
		finish()
	case "another account and back":
		a.signIn(other)
		a.signIn(me)
		finish()
	case "restore":
		a.restore("r")
		finish()
	case "turn on anew":
		_, err := a.e.Disable()
		finish()
		k.drain()
		if err != nil || k.inquired(a.e.Preview()) != nil {
			break
		}
		k.drain()
		if a.e.Status().Preview != nil {
			if err := k.enable(); err != nil && !errors.Is(err, ErrNotSaved) {
				k.t.Fatal(err)
			}
		}
	// Previewed, then something else asked of an account that has since changed.
	case "preview, then ask to delete", "preview, then verify":
		if a.e.Status().Mode == On {
			_, _ = a.e.Disable()
		}
		finish()
		k.drain()
		if k.inquired(a.e.Preview()) != nil {
			break
		}
		k.drain()
		k.w.srv.Delete(me)
		if op == "preview, then verify" {
			if k.inquired(a.e.Verify()) != nil {
				break
			}
		} else if !ask() {
			break
		}
		k.coherent()
		k.drain()
		k.cancel()
		if err := k.enable(); err != nil && !errors.Is(err, ErrNotNow) && !errors.Is(err, ErrNotSaved) {
			k.t.Fatal(err)
		}
	case "fetch, then withdraw", "fetch, withdrawn on the way":
		if a.e.Status().Mode == On {
			_, _ = a.e.Disable()
		}
		finish()
		k.drain()
		if k.inquired(a.e.Fetch()) != nil {
			break
		}
		var out *Job
		if op == "fetch, withdrawn on the way" {
			out, _ = a.next()
		}
		a.e.Withdraw()
		if out != nil {
			k.done(k.run(out))
		}
		k.coherent()
		k.drain()
		if s := a.e.Status(); s.Mode == On || s.Preview != nil {
			k.t.Fatalf("taken after it was withdrawn: %+v", s)
		}
		if err := a.e.Enable(false, a.w.now); !errors.Is(err, ErrNotNow) {
			k.t.Fatal("confirmed after it was withdrawn:", err)
		}
	default:
		finish()
	}
	k.coherent()
}

// takingAway are what ends a consent, by the user or the app.
var takingAway = []string{"sign in anew", "another account and back", "restore", "turn on anew"}

// interleave takes the named scenes through every combination of these that can
// be reached.
func interleave(t *testing.T, operations []string, names ...string) {
	was := writeFile
	t.Cleanup(func() { writeFile = was })
	reached := 0
	for _, name := range names {
		for _, flight := range flights {
			for _, op := range operations {
				for answer := range answers {
					for _, unreadable := range []bool{false, true} {
						writeFile = was
						t.Run(fmt.Sprintf("%s/%s/%s/%s/%v", name, flight, op, answer, unreadable), func(t *testing.T) {
							k := &walk{scene: onDisk[name](t), t: t, answer: answer, unreadable: unreadable,
								refused: map[string]bool{}}
							var job *Job
							if flight != "none" {
								method := http.MethodGet
								switch flight {
								case "read":
									k.w.now = k.w.now.Add(every + time.Minute)
								case "look":
									if k.a.e.AskDelete() != nil {
										t.Skip("cannot be reached")
									}
								default:
									method = http.MethodPut
									k.a.add("z")
									k.w.now = k.w.now.Add(2 * batch)
								}
								job, _ = k.a.next()
								if job == nil || job.req.Method != method {
									t.Skip("cannot be reached")
								}
							}
							reached++
							k.operate(op, job)
							k.drain()
							here := k.a.s.Codes()
							if k.mend != nil {
								k.mend()
							}
							k.drain()
							k.quiet()
							k.recover()
							k.same()
							// Nothing listed here has gone from either side.
							for _, c := range here {
								if !k.shrinks && !slices.Contains(k.a.s.Codes(), c) {
									t.Fatalf("lost %s: %v", c, k.a.s.Codes())
								}
							}
							k.a.open()
							k.a.later()
							if s := k.a.e.Status(); s.Mode != On || s.Unsent || s.Why != "" || s.Delete != nil {
								t.Fatalf("reopened: %+v", s)
							}
							k.same()
						})
					}
				}
			}
		}
	}
	if reached == 0 {
		t.Fatal("nothing reached")
	}
	t.Log("reached", reached)
}

// Split by scene, so that each is about a minute on a real disk and they can be
// run side by side.
var (
	settled   = []string{"aligned", "unsent"}
	uploading = []string{"send", "stop owed, disk on"}
	outside   = []string{"much deleted elsewhere", "data swapped unannounced", "deletion unsure"}
	inApply   = []string{"apply, data not replaced", "apply, data replaced", "apply, data changed since"}
	inBoth    = []string{"send and apply, data not replaced", "send and apply, data replaced",
		"send and apply, data changed since"}
	neverSeen  = []string{"start never", "start never, send"}
	otherStart = []string{"start gone", "start gone, send", "start present"}
)

func TestInterleavedSettled(t *testing.T) { interleave(t, operations, settled...) }
func TestInterleavedSending(t *testing.T) { interleave(t, operations, uploading...) }
func TestInterleavedOutside(t *testing.T) { interleave(t, operations, outside...) }
func TestInterleavedApply(t *testing.T)   { interleave(t, operations, inApply...) }
func TestInterleavedBoth(t *testing.T)    { interleave(t, operations, inBoth...) }
func TestInterleavedNever(t *testing.T)   { interleave(t, operations, neverSeen...) }
func TestInterleavedStart(t *testing.T)   { interleave(t, operations, otherStart...) }

func TestInterleavedEndOfConsent(t *testing.T) {
	interleave(t, takingAway, slices.Concat(settled, uploading, outside)...)
}
func TestInterleavedEndOfConsentApply(t *testing.T) {
	interleave(t, takingAway, slices.Concat(inApply, inBoth)...)
}
func TestInterleavedEndOfConsentStart(t *testing.T) {
	interleave(t, takingAway, slices.Concat(neverSeen, otherStart)...)
}
