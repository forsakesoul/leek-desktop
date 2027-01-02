package syncer

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/watch"
)

// An answer cut short, too long or called off while it was read is the whole
// answer where the status says it all, and a failure where it does not.
func TestAnAnswerCutShort(t *testing.T) {
	// The account keeps the two apart: one that broke off or ran over is
	// ErrNoAnswer, with no header and no body.
	replies := map[string]error{"cut short": account.ErrNoAnswer, "called off": context.Canceled}
	statuses := []int{200, 204, 400, 403, 404, 410, 412, 413, 415, 422, 428, 429, 503, 401, 500}
	stale := map[string]func(a *pc){
		"current": func(*pc) {},
		"stale":   func(a *pc) { a.e.Invalidate() },
	}
	body, err := watch.Encode(watch.List{Stocks: []string{"sh600000"}})
	if err != nil {
		t.Fatal(err)
	}
	// What came of one answer: the account's waits, what is told, and what is
	// asked next and when.
	type came struct {
		fails           int
		wait            time.Duration
		status, methods string
	}
	cells := 0
	for kind, start := range kinds6 {
		for _, code := range statuses {
			for age, make := range stale {
				after := func(reply error) came {
					cells++
					w, a, job := start(t)
					make(a)
					res := account.Response{Sent: true, Status: code}
					if reply == nil {
						res.ETag, res.Generation = `"e"`, "g"
						if code == 200 {
							res.Body = body
						}
					}
					fails, now := a.e.fails[me], w.now
					a.e.Done(Result{job: job, res: res, err: reply}, now)
					out := came{fails: a.e.fails[me] - fails}
					if until := a.e.wait[me]; until.After(now) {
						out.wait = until.Sub(now)
					}
					s := a.e.Status()
					out.status = fmt.Sprint(s.Mode, s.Why, s.Failed, s.Asked, s.Preview != nil, s.Delete != nil)
					// What is due at once, and no request is made over again
					// and again with no time passing.
					for n := 0; ; n++ {
						j, _ := a.next()
						if j == nil {
							break
						}
						out.methods += j.req.Method + " "
						if n == 3 {
							t.Fatalf("%s, %d, %s, %v: asked again and again: %+v", kind, code, age, reply, a.e.Status())
						}
						a.e.Done(j.Run(t.Context(), a.d), now)
					}
					return out
				}
				decided := code == 403 || code == 404 || code == 412 ||
					kind == "upload" && slices.Contains([]int{400, 413, 415, 422, 428}, code)
				whole := after(nil)
				for name, reply := range replies {
					label := fmt.Sprintf("%s, %d, %s, %s", kind, code, age, name)
					got := after(reply)
					switch {
					case decided:
						if got != whole {
							t.Errorf("%s: %+v, whole %+v", label, got, whole)
						}
					case code == 429 || code == 503 || code == 401:
						if got.fails != 0 || got.wait != whole.wait {
							t.Errorf("%s: %+v, whole %+v", label, got, whole)
						}
					default:
						// Once, and nothing for a request called off that
						// nothing waits for.
						want := 1
						if name == "called off" && age == "stale" {
							want = 0
						}
						if got.fails != want || (got.wait > 0) != (want == 1) {
							t.Errorf("%s: counted %d, waits %v", label, got.fails, got.wait)
						}
						if want == 1 && got.methods != "" {
							t.Errorf("%s: asked while waiting: %s", label, got.methods)
						}
					}
				}
				if !decided && code != 429 && code != 503 && code != 401 {
					continue
				}
				if want := 0; whole.fails != want {
					t.Errorf("%s, %d, %s: whole counted %d", kind, code, age, whole.fails)
				}
				if (code == 403 || code == 404 || code == 412) && whole.wait != 0 && kind != "upload" {
					t.Errorf("%s, %d, %s: waits %v", kind, code, age, whole.wait)
				}
			}
		}
	}
	t.Log("cells", cells)
}

// Refused, a sign-in is not asked of again on its own, though it come with
// another Turn.
func TestARefusedSignInIsNotAskedOnItsOwn(t *testing.T) {
	w := newWorld(t)
	a := unsureAt(t, w)
	must(t, a.e.Verify())
	w.srv.Next(http.MethodGet, fault(403))
	a.run()
	n := requests(w)
	a.resume()
	a.later()
	if s := a.e.Status(); s.Asked || s.Failed != Unpermitted || requests(w) != n {
		t.Fatalf("%+v %d %d", s, requests(w), n)
	}
	a.signIn(me)
	a.run()
	if s := a.e.Status(); s.Failed != "" || requests(w) != n+1 {
		t.Fatalf("signed in anew: %+v", s)
	}
}
