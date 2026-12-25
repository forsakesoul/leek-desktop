package updates

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWhere(t *testing.T) {
	const mac, temp = "/Users/u", `C:\Users\u\AppData\Local\Temp`
	app := func(dir string) string { return dir + "/Pulse.app/Contents/MacOS/pulse" }
	yes := func(string) bool { return true }
	for _, c := range []struct {
		goos, exe string
		want      Place
	}{
		{"darwin", app("/Applications"), Fine},
		{"darwin", app("/Users/u/Applications"), Fine},
		{"darwin", app("/Users/u/Downloads"), NotInstalled},
		{"darwin", app("/private/var/folders/x/AppTranslocation/1/d"), NotInstalled},
		{"darwin", app("/Applications-old"), NotInstalled},
		{"darwin", "/Applications/pulse", NotInstalled},
		{"windows", `D:\Tools\Pulse\pulse.exe`, Fine},
		{"windows", temp + `\Temp1_Pulse-windows-x64.zip\Pulse\pulse.exe`, NotInstalled},
		{"windows", `c:\users\u\appdata\local\TEMP\Pulse\pulse.exe`, NotInstalled},
		{"linux", "/opt/pulse/pulse", NotInstalled},
	} {
		asked := false
		got := where(c.goos, mac, temp, c.exe, func(d string) bool { asked = true; return yes(d) })
		if got != c.want || got == NotInstalled && asked {
			t.Errorf("%s %s: %v, asked %v", c.goos, c.exe, got, asked)
		}
	}
	var asked []string
	note := func(d string) bool { asked = append(asked, d); return true }
	where("darwin", mac, temp, app("/Applications"), note)
	where("windows", mac, temp, `D:\Tools\Pulse\pulse.exe`, note)
	want := []string{"/Applications", `D:\Tools\Pulse`, `D:\Tools\`}
	if len(asked) != 3 || asked[0] != want[0] || asked[1] != want[1] || asked[2] != want[2] {
		t.Errorf("asked %q", asked)
	}
	for _, c := range [][2]string{{"darwin", app("/Applications")}, {"windows", `D:\Tools\Pulse\pulse.exe`}} {
		if got := where(c[0], mac, temp, c[1], func(string) bool { return false }); got != ReadOnly {
			t.Errorf("%s unwritable: %v", c[0], got)
		}
	}
}

func TestWritable(t *testing.T) {
	dir := t.TempDir()
	if !Writable(dir) || Writable(filepath.Join(dir, "none")) {
		t.Error("writable")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	for name, c := range map[string]struct {
		r    Record
		off  bool
		want bool
	}{
		"never":                 {Record{}, false, true},
		"off":                   {Record{}, true, false},
		"23h":                   {Record{Checked: ago(23)}, false, false},
		"24h":                   {Record{Checked: ago(24)}, false, true},
		"failed 5h ago":         {Record{Failed: ago(5)}, false, false},
		"failed 6h ago":         {Record{Checked: ago(30), Failed: ago(6)}, false, true},
		"answered since failed": {Record{Checked: ago(7), Failed: ago(8)}, false, false},
		"waiting for a restart": {Record{Installing: "9.0.2"}, false, false},
		"clock set back":        {Record{Checked: ago(-48)}, false, true},
	} {
		if got := Due(c.r, c.off, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestOutcomeAndStates(t *testing.T) {
	r := Record{Installing: "0.0.10"}
	for _, c := range []struct {
		r               Record
		running, undone string
		want            Result
	}{
		{Record{}, "0.0.2", "", None},
		{r, "0.0.10", "", Succeeded},
		{r, "0.0.11", "", Succeeded}, // installed by hand since
		{r, "0.0.9", "", NotApplied},
		{r, "0.0.9", "0.0.10", RolledBack},
	} {
		if got := Outcome(c.r, c.running, c.undone); got != c.want {
			t.Errorf("%+v %s %s: %v", c.r, c.running, c.undone, got)
		}
	}
	if AtStart(NotInstalled, RolledBack) != Misplaced || AtStart(ReadOnly, None) != NoAccess ||
		AtStart(Fine, RolledBack) != Undone || AtStart(Fine, NotApplied) != UpdateFailed || AtStart(Fine, Succeeded) != Idle {
		t.Error("at start")
	}
	err := errors.New("offline")
	if AfterCheck(Undone, "", err, false) != Undone || AfterCheck(Idle, "", nil, false) != Idle ||
		AfterCheck(Idle, "", err, true) != CheckFailed || AfterCheck(Undone, "", nil, true) != NoUpdate ||
		AfterCheck(Idle, "9.0.4", nil, false) != Available {
		t.Error("after a check")
	}
}
