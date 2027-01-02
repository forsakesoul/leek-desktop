package syncer

import (
	"testing"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncfake"
)

// What an independent review found, one case each.

func TestReviewFirst(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a")
	lose(w)
	a.enable()
	if a.e.s.Send == nil {
		t.Fatal("pre")
	}
	w.reopen("a", "d")
	a.add("x")
	a.later()
	t.Log(a.e.Status())
	w.cloud("a", "d")
	a.has("a", "x")
}

func TestReviewRead(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Next("GET", syncfake.Fault{Status: 400})
	a.later()
	n := requests(w)
	a.later()
	if requests(w) != n+1 || a.e.Status().Wait.IsZero() {
		t.Fatal("not waited on", a.e.Status())
	}
}

func TestReviewDelete(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.e.AskDelete()
	a.run()
	if err := a.e.Delete(a.w.now); err != nil {
		t.Fatal(err)
	}
	empty := ""
	w.srv.Next("DELETE", syncfake.Fault{Generation: &empty})
	a.run()
	if a.e.Status().Mode == Deleted {
		t.Fatal("accepted missing generation")
	}
}

func TestReviewApproval(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b", "c", "d", "e", "f")
	a.set("a")
	a.later()
	if err := a.e.Approve(w.now); err != nil {
		t.Fatal(err)
	}
	a.one()
	a.add("b", "c", "d")
	a.soon()
	if a.e.Status().Ask == nil {
		t.Fatal("no new question")
	}
}

func TestReviewRemoteFit(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	w.srv.Store(me, []byte(`{"version":1,"stocks":[],"top":[],"groups":[{"name":"abcdefghijklmnopqrstu","codes":[]}],"sort":""}`))
	a.later()
	w.put("a", "d")
	a.idle()
	t.Log(a.e.Status())
	w.cloud("a", "x", "d")
}

func TestReviewBackoff(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a")
	a.d.cut = 3
	a.d.cutting = "PUT"
	a.enable()
	w.now = w.now.Add(shortest)
	a.run()
	if a.e.wait[me].Sub(w.now) < 2*shortest {
		t.Fatal(a.e.Status())
	}
}

func TestReview403(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Next("GET", syncfake.Fault{Status: 404})
	a.later()
	if err := a.e.Preview(); err != nil {
		t.Fatal(err)
	}
	w.srv.Next("GET", syncfake.Fault{Status: 403})
	a.run()
	// How things stood is still said, and why this was not done beside it.
	if s := a.e.Status(); s.Why != Missing || s.Failed != Unpermitted {
		t.Fatal(s)
	}
}

func TestReviewReopen(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Delete(me)
	a.later()
	a.e.Preview()
	a.run()
	if err := a.e.Enable(true, w.now); err != nil {
		t.Fatal(err)
	}
	lose(w)
	a.run()
	if a.e.s.Send == nil {
		t.Fatal("pre")
	}
	w.reopen("a", "d")
	a.add("x")
	a.later()
	w.cloud("a", "d")
	a.has("a", "x")
}

func TestReviewLate(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a", "b", "c", "d", "e", "f")
	a.set("a")
	a.later()
	a.e.Approve(w.now)
	a.one()
	j, _ := a.next()
	if j == nil {
		t.Fatal("pre")
	}
	a.open()
	a.set("a", "b", "c", "d", "e", "f")
	a.run()
	w.cloud("a", "b", "c", "d", "e", "f")
}

func TestReviewBusy(t *testing.T) {
	w := newWorld(t)
	w.put("a")
	a := w.pc()
	a.set("x")
	a.busy = true
	a.enable()
	a.busy = false
	a.open()
	w.reopen("d")
	a.run()
	w.cloud("d")
	a.has("x")
}

func TestReview403Off(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.e.AskDelete()
	a.run()
	a.e.Delete(a.w.now)
	w.srv.Next("DELETE", syncfake.Fault{Status: 404})
	a.run()
	if a.e.Status().Why != Missing {
		t.Fatal("pre")
	}
	a.e.Preview()
	w.srv.Next("GET", syncfake.Fault{Status: 403})
	a.run()
	// How things stood is still said, and why this was not done beside it.
	if s := a.e.Status(); s.Why != Missing || s.Failed != Unpermitted {
		t.Fatal(s)
	}
}

func TestReviewStale(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	a.add("x")
	w.srv.Next("PUT", syncfake.Fault{Status: 422})
	a.soon()
	a.e.Account(account.Status{State: account.Unreadable}, w.now)
	a.resume()
	a.run()
	if w.puts() != 2 {
		t.Fatal("retried rejected body", w.puts())
	}
}

func TestReviewTomb(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	w.srv.Delete(me)
	a.later()
	a.e.Preview()
	a.run()
	a.e.Enable(true, w.now)
	a.d.cut = 1
	a.d.cutting = "PUT"
	a.run()
	a.later()
	if a.e.Status().Mode == Deleted {
		t.Fatal("lost remake", a.e.Status())
	}
}

func TestReviewApply(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("x")
	w.put("a")
	a.e.Preview()
	a.run()
	old := writeFile
	defer func() { writeFile = old }()
	n := 0
	writeFile = func(p string, b []byte) error {
		n++
		err := old(p, b)
		if n == 2 {
			panic(crash{})
		}
		return err
	}
	if !crashes(func() { a.e.Enable(false, w.now) }) {
		t.Fatal("pre")
	}
	writeFile = old
	a.open()
	if a.e.s.Apply == nil {
		t.Fatal("no apply")
	}
	w.reopen("d")
	a.run()
	w.cloud("d")
	a.has("x")
}
