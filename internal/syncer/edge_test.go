package syncer

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncfake"
)

func TestDamagedData(t *testing.T) {
	w, a, _ := held(t)
	a.run()
	if !a.e.Kept(full("h")) {
		t.Fatal("not kept")
	}
	if err := os.WriteFile(filepath.Join(a.dir, "data.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.open()
	before := requests(w)
	a.e.Saved(w.now)
	w.now = w.now.Add(batch)
	if !a.e.Kept(full("h")) {
		t.Error("pruned by data that does not read")
	}
	a.e.Invalidate()
	if err := a.s.Restore(); err != nil {
		t.Fatal(err)
	}
	a.later()
	if s := a.e.Status(); s.Mode != Confirm || requests(w) != before || !a.e.Kept(full("h")) {
		t.Errorf("%d, %+v", requests(w)-before, s)
	}
}

func TestTogetherTooBig(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	many := func(from int) (out []string) {
		for i := range 300 {
			out = append(out, fmt.Sprintf("sh%06d", from+i))
		}
		return out
	}
	w.put(many(100000)...)
	a.set(many(200000)...)
	a.later()
	if s := a.e.Status(); s.Why != TooMany || s.Mode != On || s.Ask != nil {
		t.Fatalf("%+v", s)
	}
	if n := len(a.s.Codes()); n != 300 {
		t.Error(n)
	}
	l, _ := w.list()
	if len(l.Stocks) != 300 {
		t.Error(len(l.Stocks))
	}
}

func TestDisableSaysWhatMayStillHappen(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	if underway, err := a.e.Disable(); underway || err != nil {
		t.Fatal(underway, err)
	}
	a.enable()
	a.add("b")
	lose(w)
	w.now = w.now.Add(batch)
	a.run()
	if underway, err := a.e.Disable(); !underway || err != nil {
		t.Error(underway, err)
	}
}

func TestDeleteWhileAFirstUploadIsOut(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a")
	w.srv.Next(http.MethodPut, syncfake.Fault{Status: 500})
	a.enable()
	w.now = w.now.Add(batch * 100)
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.one()
	if s := a.e.Status(); s.Delete != nil || s.Failed != Uncertain {
		t.Fatalf("%+v", s)
	}
	// The sync settles it by itself, and it is asked for again.
	a.run()
	w.cloud("a")
	if s := a.e.Status(); s.Failed != "" || s.Delete != nil {
		t.Fatalf("%+v", s)
	}
	if err := a.e.AskDelete(); err != nil {
		t.Fatal(err)
	}
	a.run()
	if d := a.e.Status().Delete; d == nil || d.Codes != 1 {
		t.Fatalf("%+v", a.e.Status())
	}
}

// ran answers as a client whose sign-in has just run out.
type ran struct{ failure account.Failure }

func (r ran) Do(context.Context, string, uint64, account.Request) (account.Response, account.Status, error) {
	return account.Response{}, account.Status{State: account.SignedOut, Failure: r.failure}, account.ErrSession
}

// A request alone signs no one out: what the app tells decides.
func TestRequestFindsTheSignInOver(t *testing.T) {
	for _, failure := range []account.Failure{account.Expired, account.NoFailure} {
		w := newWorld(t)
		a, _ := w.pair("a")
		w.now = w.now.Add(every)
		job, _ := a.next()
		a.e.Done(job.Run(context.Background(), ran{failure}), w.now)
		if s := a.e.Status(); s.Mode != On || s.Why != "" {
			t.Fatalf("%v: %+v", failure, s)
		}
		a.later()
		if s := a.e.Status(); s.Mode != On {
			t.Errorf("%+v", s)
		}
	}
}
