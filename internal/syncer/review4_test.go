package syncer

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncfake"
)

// cut is an answer whose status came and whose body did not.
func cut(j *Job, status int) Result {
	return Result{job: j, res: account.Response{Status: status, Sent: true}, err: account.ErrNoAnswer}
}

func TestReviewA404CutShortStops(t *testing.T) {
	for name, due := range map[string]func(w *world, a *pc) string{
		"a read": func(w *world, _ *pc) string {
			w.now = w.now.Add(every)
			return http.MethodGet
		},
		"a first upload": func(w *world, a *pc) string {
			a.add("x")
			w.now = w.now.Add(batch)
			return http.MethodPut
		},
		"an upload sent again": func(w *world, a *pc) string {
			a.add("x")
			w.srv.Next(http.MethodPut, fault(500))
			a.soon()
			w.now = w.now.Add(shortest)
			a.one()
			return http.MethodPut
		},
		"a late one": func(w *world, a *pc) string {
			a.add("x")
			w.now = w.now.Add(batch)
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			a, _ := w.pair("a")
			method := due(w, a)
			j, _ := a.next()
			if j == nil || method != "" && j.req.Method != method {
				t.Fatalf("%+v", j)
			}
			if method == "" {
				a.unreadable()
			}
			a.e.Done(cut(j, 404), w.now)
			if method == "" {
				a.resume()
			}
			n := w.puts()
			a.later()
			a.later()
			if s := a.e.Status(); s.Mode != Confirm || s.Why != Missing || w.puts() != n || a.e.s.Send != nil {
				t.Errorf("%+v", s)
			}
		})
	}
}

// A consent that saw no list loses none to a 404.
func TestReviewA404CutShortBeforeAnyList(t *testing.T) {
	w, a, _ := waiting(t, Never, true)
	w.now = w.now.Add(every)
	j, _ := a.next()
	a.e.Done(cut(j, 404), w.now)
	if s := a.e.Status(); s.Mode != On {
		t.Fatalf("%+v", s)
	}
}

func TestReviewNothingIsLeftOfARequestAfterADeletionIsCalledOff(t *testing.T) {
	for name, out := range map[string]func(t *testing.T) (*world, *pc){
		"a read that finds the upload missing": func(t *testing.T) (*world, *pc) {
			w, a, _ := waiting(t, Never, true)
			w.now = w.now.Add(every)
			return w, a
		},
		"an upload": func(t *testing.T) (*world, *pc) {
			w := newWorld(t)
			a, _ := w.pair("a")
			a.add("x")
			w.srv.Next(http.MethodPut, fault(500))
			w.now = w.now.Add(batch)
			return w, a
		},
		"a read that fails": func(t *testing.T) (*world, *pc) {
			w := newWorld(t)
			a, _ := w.pair("a")
			w.srv.Next(http.MethodGet, syncfake.Fault{Body: []byte("{")})
			w.now = w.now.Add(every)
			return w, a
		},
	} {
		for _, after := range []bool{false, true} {
			w, a := out(t)
			j, _ := a.next()
			r := j.Run(t.Context(), a.d)
			if err := a.e.AskDelete(); err != nil {
				t.Fatal(err)
			}
			// Called off before the answer, or after it.
			if !after {
				a.e.CancelDelete()
			}
			w.put("q")
			a.e.Done(r, w.now)
			if after {
				a.e.CancelDelete()
			}
			w.now = w.now.Add(shortest)
			if j, _ := a.next(); j == nil || j.req.Method != http.MethodGet {
				t.Errorf("%s, %v: %+v", name, after, j)
			}
		}
	}
}

func TestReviewNothingRefusedOnceNothingIsToBeSent(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	w.srv.Next(http.MethodPut, fault(422))
	a.soon()
	w.put("a", "x")
	a.later()
	if s := a.e.Status(); s.Unsent || s.Why != "" || len(a.e.rejected) != 0 {
		t.Fatalf("%+v %v", s, a.e.rejected)
	}
}

// Taking a kept code up again changes what is to be sent, before any save.
func TestReviewResumeWeighsTheRefusalAgain(t *testing.T) {
	w, a, _ := held(t)
	w.srv.Next(http.MethodPut, fault(422))
	a.run()
	a.soon()
	if s := a.e.Status(); s.Why != OverLimit {
		t.Fatalf("%+v", s)
	}
	if err := a.e.Resume(full("h"), w.now); err != nil {
		t.Fatal(err)
	}
	if len(a.e.rejected) != 0 {
		t.Fatal("still held")
	}
}

func TestReviewConfirmingWhatHasRunOut(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	w.now = w.now.Add(asking)
	n := requests(w)
	if err := a.e.Delete(w.now); !errors.Is(err, ErrNotNow) || a.e.Status().Delete != nil {
		t.Fatalf("%v %+v", err, a.e.Status())
	}
	a.run()
	for _, r := range w.srv.Seen()[n:] {
		if r.Method != http.MethodGet {
			t.Fatal(r.Method)
		}
	}
	w.cloud("a")
}

// The times told apart across a sleep are by the wall clock.
func TestReviewTimesThatOutlastASleep(t *testing.T) {
	w := newWorld(t)
	w.now = time.Now()
	a, _ := w.pair("a")
	if a.e.lastRead != a.e.lastRead.Round(0) {
		t.Error("the last read")
	}
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if until := a.e.del.until; until != until.Round(0) {
		t.Error("what was shown")
	}
}
