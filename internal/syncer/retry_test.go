package syncer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"leek-desktop/internal/account"
)

// pinned answers the requests of one method, or of all, the same way however
// often they are made; the others go to the service.
type pinned struct {
	under  Doer
	method string // "" for all
	answer func() (account.Response, account.Status, error)
}

func (p pinned) Do(ctx context.Context, who string, turn uint64, req account.Request) (account.Response, account.Status, error) {
	if p.method == "" || req.Method == p.method {
		return p.answer()
	}
	return p.under.Do(ctx, who, turn, req)
}

// answersFor are all the ways a request may come back, against what w holds.
func answersFor(w *world) map[string]func() (account.Response, account.Status, error) {
	signed := account.Status{State: account.SignedIn}
	named := func(status int, body string) (account.Response, account.Status, error) {
		_, etag, _ := w.srv.Stored(me)
		if etag == "" {
			etag = `"e1"`
		}
		gen := w.srv.Generation(me)
		if gen == "" {
			gen = "g1"
		}
		return account.Response{Sent: true, Status: status, ETag: etag, Generation: gen, Body: []byte(body)}, signed, nil
	}
	out := map[string]func() (account.Response, account.Status, error){
		"200": func() (account.Response, account.Status, error) {
			body, _, _ := w.srv.Stored(me)
			return named(http.StatusOK, string(body))
		},
		"200 unreadable": func() (account.Response, account.Status, error) { return named(http.StatusOK, "{") },
		"bad headers": func() (account.Response, account.Status, error) {
			return account.Response{Sent: true, Status: http.StatusOK}, signed, nil
		},
		"204": func() (account.Response, account.Status, error) { return named(http.StatusNoContent, "") },
		"bad 204": func() (account.Response, account.Status, error) {
			return account.Response{Sent: true, Status: http.StatusNoContent}, signed, nil
		},
		"503 with a time": func() (account.Response, account.Status, error) {
			return account.Response{Sent: true, Status: 503, RetryAfter: shortest * 2}, signed, nil
		},
		"cut, sent": func() (account.Response, account.Status, error) {
			return account.Response{Sent: true}, signed, account.ErrNoAnswer
		},
		"cut, unsent": func() (account.Response, account.Status, error) {
			return account.Response{}, signed, account.ErrNoAnswer
		},
		"ErrSession": func() (account.Response, account.Status, error) {
			return account.Response{}, account.Status{State: account.SignedOut}, account.ErrSession
		},
		"ErrNoAccess": func() (account.Response, account.Status, error) {
			return account.Response{}, signed, account.ErrNoAccess
		},
		"ErrNotNow": func() (account.Response, account.Status, error) {
			return account.Response{}, signed, account.ErrNotNow
		},
		"cancelled": func() (account.Response, account.Status, error) {
			return account.Response{Sent: true}, signed, context.Canceled
		},
	}
	for _, status := range []int{400, 401, 403, 404, 409, 410, 412, 413, 415, 422, 428, 429, 500, 503} {
		out[fmt.Sprint(status)] = func() (account.Response, account.Status, error) { return named(status, "") }
	}
	return out
}

// kinds set up a computer whose next request is of that kind.
var kinds = map[string]func(t *testing.T) (*world, *pc, string){
	"read": func(t *testing.T) (*world, *pc, string) {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.now = w.now.Add(every)
		return w, a, http.MethodGet
	},
	"first upload": func(t *testing.T) (*world, *pc, string) {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.now = w.now.Add(batch)
		return w, a, http.MethodPut
	},
	"upload again": func(t *testing.T) (*world, *pc, string) {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.srv.Next(http.MethodPut, fault(500))
		a.soon()
		w.now = w.now.Add(shortest)
		a.one()
		return w, a, http.MethodPut
	},
	"preview": func(t *testing.T) (*world, *pc, string) {
		w := newWorld(t)
		w.put("a")
		a := w.pc()
		if err := a.e.Preview(); err != nil {
			t.Fatal(err)
		}
		return w, a, http.MethodGet
	},
	"look": func(t *testing.T) (*world, *pc, string) {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		return w, a, http.MethodGet
	},
	"delete": func(t *testing.T) (*world, *pc, string) {
		w := newWorld(t)
		a, _ := w.pair("a")
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		a.run()
		if err := a.e.Delete(w.now); err != nil {
			t.Fatal(err)
		}
		return w, a, http.MethodDelete
	},
	"verify": func(t *testing.T) (*world, *pc, string) {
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
		w.now = w.now.Add(every)
		if err := a.e.Verify(); err != nil {
			t.Fatal(err)
		}
		return w, a, http.MethodGet
	},
}

// firstJob is the request each kind is to make.
var firstJob = map[string]struct {
	kind  jobKind
	first bool
}{
	"read": {kind: jobRead}, "first upload": {jobSend, true}, "upload again": {kind: jobSend},
	"preview": {kind: jobPreview}, "look": {kind: jobLook}, "delete": {kind: jobDelete}, "verify": {kind: jobVerify},
}

// queued is whether a request asked for is yet to be answered.
func (e *Engine) queued() bool {
	return e.want != jobNone || e.del != nil && (e.del.Stage == DeleteQueued || e.del.Stage == DeleteReading)
}

// ends is whether an answer may take an On away.
func ends(kind, answer string) bool {
	switch kind {
	case "read":
		return answer == "403" || answer == "404" || answer == "410"
	case "first upload", "upload again":
		// A 204 may tell of another list than was agreed on.
		return answer == "403" || answer == "404" || answer == "410" || answer == "204"
	}
	return true // not On to begin with, or being deleted
}

// waitsForUser is whether only the user can take things further.
func waitsForUser(s Status) bool {
	return s.Mode != On || s.Ask != nil || s.Preview != nil || s.Delete != nil && s.Delete.Stage == DeleteShown ||
		s.Why == OverLimit || s.Why == Rejected || s.Why == TooBig
}

// No answer, however often it is the same, has requests made one after another
// with no time passing.
// One table for the answer to one kind of request, one for the same to all,
// which may be run side by side.
func TestNothingIsRetriedOnTheSpot(t *testing.T)    { retried(t, false) }
func TestNothingIsRetriedOnTheSpotAll(t *testing.T) { retried(t, true) }

func retried(t *testing.T, all bool) {
	most := map[string]int{}
	names := []string{}
	for name := range answersFor(newWorld(t)) {
		names = append(names, name)
	}
	reached := 0
	for kind, setup := range kinds {
		for _, answer := range names {
			for _, cancel := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/all=%v/cancel=%v", kind, answer, all, cancel), func(t *testing.T) {
					w, a, method := setup(t)
					p := pinned{a.d, method, answersFor(w)[answer]}
					if all {
						p.method = ""
					}
					j, _ := a.next()
					if want := firstJob[kind]; j == nil || j.req.Method != method || j.kind != want.kind || j.first != want.first {
						t.Fatalf("set up: %+v %+v", j, a.e.Status())
					}
					if cancel {
						switch kind {
						case "look":
							a.e.CancelDelete()
						case "read", "first upload", "upload again":
							if err := a.e.AskDelete(); err != nil {
								t.Fatal(err)
							}
							a.e.CancelDelete()
						default:
							t.Skip("nothing to call off")
						}
					}
					reached++
					// A 412 is read again a few times over.
					limit := 3
					if answer == "412" {
						limit = 2 * reads
					}
					n := 0
					for ; j != nil; j, _ = a.next() {
						if n++; n > limit {
							t.Fatalf("%d requests at one time: %+v", n, a.e.Status())
						}
						a.e.Done(j.Run(t.Context(), p), w.now)
					}
					most[answer] = max(most[answer], n)
					_, wake := a.next()
					s := a.e.Status()
					owed := a.e.queued()
					if wake.IsZero() && (owed || !waitsForUser(s) && s.Unsent) {
						t.Fatalf("nothing will go on: %+v", s)
					}
					stopped := requests(w)
					if answer == "ErrSession" && !s.Wait.Equal(w.now.Add(shortest)) {
						t.Fatalf("waits %v", s.Wait.Sub(w.now))
					}
					// The service answers again.
					for range 6 {
						_, wake := a.next()
						if wake.IsZero() {
							break
						}
						w.now = wake
						before := requests(w)
						a.run()
						if s := a.e.Status(); requests(w) == before && s.Unsent && !waitsForUser(s) && !s.Wait.After(w.now) {
							_, again := a.next()
							if !again.After(w.now) {
								t.Fatalf("woken for nothing: %+v", s)
							}
						}
					}
					s = a.e.Status()
					if s.Unsent && !waitsForUser(s) {
						t.Fatalf("does not go on: %+v", s)
					}
					if a.e.queued() || a.e.flying != nil || s.Why == Deleting || owed && requests(w) == stopped {
						t.Fatalf("left undone: %+v", s)
					}
					if s.Mode != On && !ends(kind, answer) {
						t.Fatalf("stopped by %s: %+v", answer, s)
					}
					// A sign-in found to be another says nothing: the app is about to.
					if kind == "preview" && answer != "ErrSession" && s.Preview == nil && s.Failed == "" && s.Why == "" {
						t.Fatalf("no preview and no reason: %+v", s)
					}
				})
			}
		}
	}
	t.Log("reached", reached, "most at one time", most)
}

// A request that found the sign-in to be another holds everything, until the app
// says how it stands.
func TestALapsedSignInHolds(t *testing.T) {
	lapse := func(t *testing.T) (*world, *pc, *Job, Result) {
		w := newWorld(t)
		a, _ := w.pair("a")
		a.add("x")
		w.now = w.now.Add(batch)
		j, _ := a.next()
		return w, a, j, j.Run(t.Context(), ran{account.Expired})
	}
	idle := func(t *testing.T, w *world, a *pc) {
		t.Helper()
		j, wake := a.next()
		if j != nil || !wake.Equal(w.now.Add(shortest)) || !a.e.Status().Wait.Equal(wake) {
			t.Fatalf("%+v %v %v", j, wake.Sub(w.now), a.e.Status().Wait)
		}
	}
	t.Run("told late", func(t *testing.T) {
		w, a, _, r := lapse(t)
		a.e.Done(r, w.now)
		idle(t, w, a)
		// Nothing the user asks for is sent either, and the same told again
		// changes nothing.
		if err := a.e.AskDelete(); err != nil {
			t.Fatal(err)
		}
		idle(t, w, a)
		a.e.CancelDelete()
		a.e.Account(account.Status{State: account.SignedIn, Account: a.who, Turn: a.turn, Grant: a.grant}, w.now)
		idle(t, w, a)
		w.now = w.now.Add(shortest)
		if j, _ := a.next(); j == nil || j.req.Method != http.MethodGet {
			t.Fatalf("%+v", j)
		}
	})
	t.Run("told first", func(t *testing.T) {
		w, a, _, r := lapse(t)
		a.resume()
		a.e.Done(r, w.now)
		if j, _ := a.next(); j == nil || !a.e.Status().Wait.IsZero() {
			t.Fatalf("%+v %+v", j, a.e.Status())
		}
	})
	t.Run("the next turn", func(t *testing.T) {
		w, a, _, r := lapse(t)
		a.e.Done(r, w.now)
		a.resume()
		if j, _ := a.next(); j == nil || j.req.Method != http.MethodGet {
			t.Fatalf("%+v %+v", j, a.e.Status())
		}
	})
	for name, who := range map[string]string{"another account": other, "signed in anew": me} {
		t.Run(name, func(t *testing.T) {
			w, a, _, r := lapse(t)
			a.e.Done(r, w.now)
			a.signIn(who)
			if err := a.e.Preview(); err != nil && !errors.Is(err, ErrNotNow) {
				t.Fatal(err)
			}
			if j, _ := a.next(); j == nil || !a.e.Status().Wait.IsZero() {
				t.Fatalf("%+v %+v", j, a.e.Status())
			}
		})
	}
}
