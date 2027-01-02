package syncer

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	_ "unsafe" // for go:linkname
)

// The wait store makes on the disk for every file it writes. Reached by name,
// so that nothing in the app can take it away.
//
//go:linkname syncFile leek-desktop/internal/store.syncFile
var syncFile func(*os.File) error

var flush func(*os.File) error

// Waiting on the disk is most of a run of so many cases: the tests here do
// without it, but those that name TestFlushed.
func TestMain(m *testing.M) {
	if syncFile == nil {
		panic("store.syncFile is gone")
	}
	flush, syncFile = syncFile, func(*os.File) error { return nil }
	os.Exit(m.Run())
}

const dataFile = "data.json"

// What store.WriteFile flushes: the name it is to have, and one run of digits.
var tempName = regexp.MustCompile(`^(.+)\.[0-9]+\.tmp$`)

// flushed has writes wait on the disk as in the app, and checks of each what
// it names that it was written so.
func flushed(t *testing.T) (wrote func(c *pc, names ...string)) {
	was := syncFile
	t.Cleanup(func() { syncFile = was })
	seen := map[string]int{}
	syncFile = func(f *os.File) error {
		if m := tempName.FindStringSubmatch(filepath.Base(f.Name())); m != nil {
			seen[filepath.Join(filepath.Dir(f.Name()), m[1])]++
		}
		return flush(f)
	}
	return func(c *pc, names ...string) {
		t.Helper()
		for _, name := range names {
			if path := filepath.Join(c.dir, name); seen[path] == 0 {
				t.Errorf("%s was not flushed: %v", name, seen)
			}
		}
		clear(seen)
	}
}

func TestFlushedStateWrite(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	wrote := flushed(t)
	must(t, a.e.Decline())
	wrote(a, File)
}

func TestFlushedDataWrite(t *testing.T) {
	w := newWorld(t)
	a, b := w.pair("a")
	a.add("b")
	a.later()
	wrote := flushed(t)
	b.later()
	b.has("a", "b")
	wrote(b, dataFile, File)
}

func TestFlushedTurningOn(t *testing.T) {
	w := newWorld(t)
	a := w.pc()
	a.set("a")
	wrote := flushed(t)
	a.enable()
	w.cloud("a")
	wrote(a, dataFile, File)
}

func TestFlushedTakingTheCloud(t *testing.T) {
	w := newWorld(t)
	w.put("a")
	b := w.pc()
	wrote := flushed(t)
	must(t, b.e.Fetch())
	b.run()
	b.has("a")
	wrote(b, dataFile, File)
}

func TestFlushedDeletion(t *testing.T) {
	w := newWorld(t)
	a, _ := w.pair("a")
	must(t, a.e.AskDelete())
	a.run()
	wrote := flushed(t)
	must(t, a.e.Delete(w.now))
	wrote(a, File) // that it was confirmed, before the request is out
	a.run()
	w.cloud()
	wrote(a, File) // that it is over
}

// What could not be written is flushed when it is written after all.
func TestFlushedOwedWrite(t *testing.T) {
	sc := owedStop(t)
	a := sc.a
	if a.e.owed == nil {
		t.Fatalf("nothing owed: %+v", a.e.Status())
	}
	want := a.e.owed.clone()
	wrote := flushed(t)
	sc.mend()
	a.next()
	if a.e.owed != nil {
		t.Fatalf("still owed: %+v", a.e.Status())
	}
	wrote(a, File)
	got, bad := load(a.dir)
	if bad != NoReason || got.Mode == On || !got.equal(want) {
		t.Errorf("on disk: %v %+v, want %+v", bad, got, want)
	}
}
