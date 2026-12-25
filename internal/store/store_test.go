package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSaveKeepsABackup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	s := Open(dir)
	if s.Broken != nil || s.MenuBar != "sh600519" {
		t.Fatalf("first start: %+v", s)
	}
	path := filepath.Join(dir, "data.json")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	first := read(t, path)
	s.RemoveStock("sh600519")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if read(t, path+".bak") != first {
		t.Error("the .bak is not the file replaced")
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	if got := Open(dir); got.MenuBar != "sh000001" || !slices.Equal(got.Stocks, s.Stocks) {
		t.Errorf("reopened %+v", got.Data)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

func TestBadFilesAreLeftAlone(t *testing.T) {
	for name, content := range map[string]string{"corrupt": `{"version":1,`, "newer": `{"version":99}`, "empty": ``, "other": `{}`} {
		dir := t.TempDir()
		path := filepath.Join(dir, "data.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		s := Open(dir)
		if s.Broken == nil || s.Save() == nil || read(t, path) != content {
			t.Errorf("%s: broken %v, file %q", name, s.Broken, read(t, path))
		}
		if _, err := os.Stat(path + ".bak"); err == nil {
			t.Errorf("%s: wrote a .bak", name)
		}
	}
}

func TestFailedWriteKeepsFileAndMemory(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	before := read(t, filepath.Join(dir, "data.json"))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := s.AddStock("sz000001"); err != nil {
		t.Fatal(err)
	}
	if s.Save() == nil {
		t.Skip("the directory is writable all the same")
	}
	if read(t, filepath.Join(dir, "data.json")) != before || !slices.Contains(s.Stocks, "sz000001") {
		t.Error("lost data")
	}
}

func TestStocksAndGroups(t *testing.T) {
	d := Data{}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(d.AddGroup(" 甲 "))
	ok(d.AddFund(0, "110022"))
	if d.MenuBar != "110022" {
		t.Errorf("menu bar %q", d.MenuBar)
	}
	ok(d.AddStock("sh600519"))
	if d.AddStock("sh600519") == nil || d.AddFund(0, "110022") == nil || d.AddGroup("甲") == nil || d.AddGroup(" ") == nil {
		t.Error("duplicates and empty names are refused")
	}
	ok(d.AddGroup("乙"))
	ok(d.AddFund(1, "110022"))
	if got := d.Codes(); !slices.Equal(got, []string{"sh600519", "110022"}) {
		t.Errorf("codes %v", got)
	}
	ok(d.RenameGroup(1, "丙"))
	if d.RemoveGroup(1) == nil {
		t.Error("removed a group with funds")
	}
	ok(d.RemoveFund(1, "110022"))
	ok(d.RemoveGroup(1))
	ok(d.RemoveFund(0, "110022"))
	if d.MenuBar != "sh600519" {
		t.Errorf("menu bar %q", d.MenuBar)
	}
	d.RemoveStock("sh600519")
	if d.MenuBar != "" || len(d.FundGroups) != 1 {
		t.Errorf("%+v", d)
	}
}

func TestReorderAShownSubset(t *testing.T) {
	all := []string{"a1", "h1", "a2", "u1", "a3"}
	shown := []string{"a1", "a2", "a3"}
	for _, c := range []struct {
		rows []int
		to   int
		want []string
	}{
		{[]int{2}, 0, []string{"a3", "h1", "a1", "u1", "a2"}},
		{[]int{0}, 3, []string{"a2", "h1", "a3", "u1", "a1"}},
		{[]int{1}, 1, all},
	} {
		if got := Reorder(all, shown, c.rows, c.to); !slices.Equal(got, c.want) {
			t.Errorf("%v to %d: %v", c.rows, c.to, got)
		}
	}
}

func TestAliases(t *testing.T) {
	d := Data{}
	if err := d.SetAlias("sh600519", " GZmt "); err != nil || d.Aliases["sh600519"] != "gzmt" {
		t.Fatal(err, d.Aliases)
	}
	c := d.Clone()
	for _, bad := range []string{"茅台", "a b", "abcdefghijklmnopq"} {
		if d.SetAlias("sh600519", bad) == nil {
			t.Errorf("took %q", bad)
		}
	}
	d.SetAlias("sh600519", "")
	if len(d.Aliases) != 0 || c.Aliases["sh600519"] != "gzmt" {
		t.Error(d.Aliases, c.Aliases)
	}
}

func TestMissingFileOffersTheBackup(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	s.Stocks = []string{"sh600000"}
	for range 2 {
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(dir, "data.json")); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if !errors.Is(s.Broken, ErrMissing) || len(s.Stocks) != 0 || s.Save() == nil || !s.Restorable() {
		t.Fatalf("a lone backup: %v %v", s.Broken, s.Stocks)
	}
	if err := s.Restore(); err != nil || !slices.Equal(s.Stocks, []string{"sh600000"}) || Open(dir).Broken != nil {
		t.Errorf("restore: %v %v", err, s.Stocks)
	}
	// A newer version's file is not to be traded for the backup.
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s = Open(dir); s.Restorable() {
		t.Error("offered to go back from a newer version")
	}
}

func TestSettingsOfTheLooks(t *testing.T) {
	for body, want := range map[string]int{
		`{"version":4}`:            DefaultFade,
		`{"version":4,"fade":0}`:   0, // solid, not missing
		`{"version":4,"fade":35}`:  35,
		`{"version":4,"fade":99}`:  MaxFade,
		`{"version":4,"fade":-10}`: 0,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		s := Open(dir)
		if s.Broken != nil || s.Faded() != want {
			t.Errorf("%s: %d, %v", body, s.Faded(), s.Broken)
		}
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		if again := Open(dir); again.Faded() != want {
			t.Errorf("%s saved: %d", body, again.Faded())
		}
	}
}
