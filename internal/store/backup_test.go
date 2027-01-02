package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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

// linked is a saved store whose data is tied to a sync, with the backup too.
func linked(t *testing.T) *Store {
	t.Helper()
	s := Open(t.TempDir())
	s.Link = "link-one"
	for range 2 {
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// failing has the write of one file fail, named as WriteFile makes it.
func failing(t *testing.T, name string) {
	was := syncFile
	t.Cleanup(func() { syncFile = was })
	syncFile = func(f *os.File) error {
		if regexp.MustCompile(`^` + name + `\.\d+\.tmp$`).MatchString(filepath.Base(f.Name())) {
			return errors.New("disk full")
		}
		return was(f)
	}
}

// files is all that is in the store's directory, by name.
func files(t *testing.T, s *Store) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(s.Dir(), e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

func TestSaveKeepsTheLink(t *testing.T) {
	s := linked(t)
	if err := s.AddStock("sz000001"); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(); err != nil || Open(s.Dir()).Link != "link-one" {
		t.Fatal(err, Open(s.Dir()).Link)
	}
	fresh := Open(t.TempDir())
	fresh.Link = "link-one"
	if !fresh.Untouched() {
		t.Fatal("a link is a change of the lists")
	}
}

func TestSwapSavesOrLeavesAllAsItWas(t *testing.T) {
	s := linked(t)
	fade := 30
	s.Fade = &fade
	if err := s.Swap(func(d *Data) { d.Stocks, d.Link = []string{"sz000001"}, "link-two" }); err != nil {
		t.Fatal(err)
	}
	if got := Open(s.Dir()); got.Link != "link-two" || !slices.Equal(got.Stocks, []string{"sz000001"}) {
		t.Fatal(got.Link, got.Stocks)
	}
	if m, _ := filepath.Glob(filepath.Join(s.Dir(), "data.json.before-*")); len(m) != 0 {
		t.Fatal("a copy kept aside", m)
	}
	for _, name := range []string{`data\.json\.bak`, `data\.json`} {
		t.Run(name, func(t *testing.T) {
			failing(t, name)
			held, disk := s.Data.Clone(), files(t, s)["data.json"]
			err := s.Swap(func(d *Data) {
				d.Stocks[0], d.Link, *d.Fade = "hk00700", "", 50
				d.FundGroups[0].Codes[0] = "000001"
			})
			if err == nil || !reflect.DeepEqual(s.Data, held) || files(t, s)["data.json"] != disk {
				t.Errorf("%v %+v", err, s.Data)
			}
		})
	}
	broken := &Store{Broken: ErrDamaged, dir: s.Dir()}
	if err := broken.Swap(func(*Data) { t.Error("edited") }); !errors.Is(err, ErrDamaged) {
		t.Error(err)
	}
}

func TestReplaceTakesTheLinkAwayInTheSameWrite(t *testing.T) {
	s := linked(t)
	list := s.Lists()
	added, err := s.Replace("restore", func(d *Data) {
		d.SetLists(list)
		d.Link = "from-elsewhere"
	})
	if err != nil || len(added) != 0 || s.Link != "" || Open(s.Dir()).Link != "" {
		t.Fatal(added, err, s.Link)
	}
	for _, name := range []string{`data\.json\.before-.*`, `data\.json\.bak`, `data\.json`} {
		t.Run(name, func(t *testing.T) {
			s := linked(t)
			failing(t, name)
			held, disk := s.Data.Clone(), files(t, s)["data.json"]
			_, err := s.Replace("restore", func(d *Data) { d.Stocks = nil })
			if err == nil || !reflect.DeepEqual(s.Data, held) || files(t, s)["data.json"] != disk {
				t.Errorf("%v %+v", err, s.Data)
			}
		})
	}
}

func TestAnExportHasNoLink(t *testing.T) {
	d := full()
	d.Link = "link-one"
	b, err := d.Export(time.Now())
	if err != nil || strings.Contains(string(b), "link") || d.Lists().Link != "" {
		t.Fatal(err, string(b))
	}
}

func TestRestoreFromTheBackupFileWritesNoLink(t *testing.T) {
	damaged := func(t *testing.T) *Store {
		s := linked(t)
		if err := os.WriteFile(filepath.Join(s.Dir(), "data.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		return Open(s.Dir())
	}
	s := damaged(t)
	// Every write of the data file, as it is about to be put in place.
	var written []string
	was := syncFile
	t.Cleanup(func() { syncFile = was })
	syncFile = func(f *os.File) error {
		if !strings.Contains(filepath.Base(f.Name()), "damaged") {
			b, _ := os.ReadFile(f.Name())
			written = append(written, string(b))
		}
		return was(f)
	}
	if err := s.Restore(); err != nil || s.Link != "" || Open(s.Dir()).Link != "" {
		t.Fatal(err, s.Link)
	}
	if len(written) != 1 || strings.Contains(written[0], "link") {
		t.Fatal(written)
	}
	syncFile = was

	for _, name := range []string{`data\.json\.damaged-.*`, `data\.json`} {
		t.Run(name, func(t *testing.T) {
			s := damaged(t)
			failing(t, name)
			disk := files(t, s)["data.json"]
			if err := s.Restore(); err == nil || s.Broken == nil || files(t, s)["data.json"] != disk {
				t.Error(err, s.Broken)
			}
		})
	}

	// A backup without one is taken byte for byte.
	s = linked(t)
	old := `{"version":3,"stocks":["sh600000"]}`
	os.WriteFile(s.Backup(), []byte(old), 0o600)
	os.WriteFile(filepath.Join(s.Dir(), "data.json"), []byte("{"), 0o600)
	if err := Open(s.Dir()).Restore(); err != nil || files(t, s)["data.json"] != old {
		t.Fatal(err, files(t, s)["data.json"])
	}
}
