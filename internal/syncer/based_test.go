package syncer

import "testing"

// Based is what the app records a list taken by: it holds from the moment both
// sides are the same, whatever the number of codes, and not once turned off.
func TestBasedSaysBothHaveBeenTheSame(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	if a.e.Status().Based {
		t.Fatal("before it was turned on")
	}
	a.set("a")
	a.enable()
	if s := a.e.Status(); !s.Based || s.Count != 1 {
		t.Fatalf("%+v", s)
	}
	a.del("a")
	a.later() // all of the list: asked first
	if err := a.e.Approve(w.now); err != nil {
		t.Fatal(err)
	}
	a.run()
	if s := a.e.Status(); !s.Based || s.Count != 0 {
		t.Fatalf("with nothing listed: %+v", s)
	}
	if _, err := a.e.Disable(); err != nil {
		t.Fatal(err)
	}
	if a.e.Status().Based {
		t.Fatal("turned off")
	}
}
