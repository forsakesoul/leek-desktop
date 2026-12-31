package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func full() Data {
	fade := 30
	d := defaults()
	d.Aliases = map[string]string{"sh600519": "one"}
	d.Holdings = map[string]Holding{"sh600519": {Quantity: 100, Cost: 1480}}
	d.Alerts = Alerts{Off: true, Rules: map[string][]Rule{"sh600519": {{Target: 1600}}}}
	d.Panel = []string{"hk00700"}
	d.Theme, d.Plain, d.Unprotected, d.HideKey, d.Fade, d.NoChart = "paper", true, true, "Ctrl+Alt+J", &fade, true
	return d
}

func TestABackupHasTheListsAlone(t *testing.T) {
	d := full()
	at := time.Date(2026, 12, 20, 21, 36, 0, 0, time.UTC)
	b, err := d.Export(at)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"theme", "plain", "unprotected", "hideKey", "fade", "noChart", `"off"`} {
		if strings.Contains(string(b), setting) {
			t.Errorf("%s is in %s", setting, b)
		}
	}
	for _, want := range []string{`"version": 4`, `"savedAt": "2026-12-20T21:36:00Z"`, `"holdings"`, `"panel"`, `"rules"`, `"aliases"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	empty, _ := Data{}.Export(at)
	if !strings.Contains(string(empty), `"stocks": []`) || !strings.Contains(string(empty), `"fundGroups": []`) {
		t.Errorf("%s", empty)
	}

	// The lists are taken whole, and the settings stay.
	to := Data{Version: version, Theme: "slate", Alerts: Alerts{Off: false}, Holdings: map[string]Holding{"sz000001": {1, 1}}}
	to.SetLists(d)
	if to.Theme != "slate" || to.Plain || to.Alerts.Off || !reflect.DeepEqual(to.Lists(), d.Lists()) {
		t.Errorf("%+v", to)
	}
	to.Holdings["sh600519"] = Holding{1, 1}
	if d.Holdings["sh600519"].Quantity != 100 {
		t.Error("shared with what it came from")
	}
}

func TestReplaceIsAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	onDisk := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "data.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	copies := func() []string {
		m, _ := filepath.Glob(filepath.Join(dir, "data.json.before-restore-*"))
		return m
	}
	added, err := s.Replace("restore", func(d *Data) { d.Stocks = []string{"sh600519", "sz000001"} })
	if err != nil || !slices.Equal(added, []string{"sz000001"}) || Open(dir).Stocks[1] != "sz000001" {
		t.Fatal(added, err)
	}
	was := onDisk()
	// A second in the same second keeps the first copy.
	if _, err := s.Replace("restore", func(d *Data) { d.Stocks = nil }); err != nil || len(copies()) != 2 {
		t.Fatal(copies(), err)
	}
	var kept []string
	for _, name := range copies() {
		b, _ := os.ReadFile(name)
		kept = append(kept, string(b))
	}
	if !slices.Contains(kept, was) {
		t.Error("a copy was written over")
	}

	// The copy can be kept and the data then not written: a folder is where
	// the last data goes.
	was = onDisk()
	bak := filepath.Join(dir, "data.json.bak")
	os.Remove(bak)
	if err := os.MkdirAll(filepath.Join(bak, "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	held := s.Data.Clone()
	if _, err := s.Replace("restore", func(d *Data) { d.Stocks = []string{"hk00700"} }); err == nil {
		t.Fatal("written without a backup of what was there")
	}
	if !reflect.DeepEqual(s.Data, held) || onDisk() != was {
		t.Errorf("changed: %+v", s.Data)
	}
	os.RemoveAll(bak)

	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // a folder cannot be made read only
	}
	was = onDisk()
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	before := s.Data.Clone()
	if _, err := s.Replace("restore", func(d *Data) { d.Stocks = []string{"hk00700"} }); err == nil {
		t.Fatal("written to a folder that cannot be")
	}
	if !reflect.DeepEqual(s.Data, before) || onDisk() != was {
		t.Errorf("changed: %+v", s.Data)
	}
}

func TestReplaceLeavesABrokenFileAlone(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "data.json"), []byte("{"), 0o600)
	if _, err := Open(dir).Replace("restore", func(*Data) { t.Error("edited") }); !errors.Is(err, ErrDamaged) {
		t.Error(err)
	}
}

func TestWriteFileKeepsWhatWasThereToItself(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	os.WriteFile(path, []byte("old"), 0o644)
	if err := WriteFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	b, _ := os.ReadFile(path)
	left, _ := os.ReadDir(filepath.Dir(path))
	if string(b) != "new" || len(left) != 1 || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%q %v %d", b, info.Mode(), len(left))
	}
}

func TestTheMenuBarStaysOnSomethingListed(t *testing.T) {
	d := Data{MenuBar: "sh600519"}
	d.SetLists(Data{Stocks: []string{"sz000001"}, MenuBar: "hk00700"})
	if d.MenuBar != "sz000001" {
		t.Error(d.MenuBar)
	}
}

func TestAnExportIsMadeUnderItsOwnName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.json")
	defer func(was func(*os.File) error) { syncFile = was }(syncFile)
	var beside []string
	fail := errors.New("disk")
	syncFile = func(*os.File) error {
		left, _ := os.ReadDir(dir)
		for _, f := range left {
			beside = append(beside, f.Name())
		}
		return fail
	}
	if err := ExportFile(path, []byte("new")); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	if !slices.Equal(beside, []string{"backup.json"}) {
		t.Error("written by way of", beside)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("half a backup is left")
	}
	syncFile = (*os.File).Sync
	if err := ExportFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if b, _ := os.ReadFile(path); string(b) != "new" || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%q %v", b, info.Mode())
	}
	// One there already is replaced whole.
	if err := ExportFile(path, []byte("newer")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "newer" {
		t.Errorf("%q", b)
	}
}

// What was said of reviews is this machine's, not the backup's.
func TestRestoreKeepsWhatWasSaidOfReviews(t *testing.T) {
	d := defaults()
	d.ReviewTold = true
	d.SetLists(defaults())
	if !d.ReviewTold || d.Lists().ReviewTold {
		t.Error("kept", d.ReviewTold, "in the lists", d.Lists().ReviewTold)
	}
}
