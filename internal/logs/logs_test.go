package logs

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

func TestWhatNamesIsTakenOut(t *testing.T) {
	t.Setenv("HOME", "/Volumes/h/Jane Roe") // os.UserHomeDir on Unix
	t.Setenv("USERPROFILE", `D:\people\Jane Roe`)
	dir := t.TempDir()
	w := New(dir)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`Get "https://hq.sinajs.cn/list=sh600519,hk00700,gb_aapl,nf_IF0,hf_CL,fu_110022": EOF`,
		`Get "https://qt.gtimg.cn/q=r_hkHSI,usAAPL.OQ,sz000001": EOF`,
		`Get "https://smartbox.gtimg.cn/s3/?t=all&q=%E8%8C%85%E5%8F%B0": timeout`,
		`candles: usr_brk.b 161725 bj920047: HTTP 403`,
		`minute: cc_doge btc_btcdogeusdt: EOF`,
		"open " + filepath.Join(home, "Library", "data.json") + ": permission denied",
		`panic at /Users/someone/go/src/x.go and C:\\Users\\other\\x and C:/Users/third/y`,
	} {
		if n, err := io.WriteString(w, line+"\n"); n != len(line)+1 || err != nil {
			t.Fatal(n, err)
		}
	}
	got := read(t, filepath.Join(dir, name))
	for _, secret := range []string{"600519", "00700", "aapl", "AAPL", "IF0", "hf_CL", "110022", "000001", "HSI", "%E8", "brk.b", "161725", "920047", "doge", "Jane", "Roe", "someone", "other", "third"} {
		if strings.Contains(got, secret) {
			t.Errorf("kept %q", secret)
		}
	}
	for _, kept := range []string{"https://hq.sinajs.cn/", "https://smartbox.gtimg.cn/s3/?…", "permission denied", "HTTP 403", "x.go"} {
		if !strings.Contains(got, kept) {
			t.Errorf("lost %q in\n%s", kept, got)
		}
	}
	stamped := regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d `)
	for _, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
		if !stamped.MatchString(line) {
			t.Errorf("no time: %q", line)
		}
	}
}

func TestOneOldFileIsKept(t *testing.T) {
	defer func(n int) { maxSize = n }(maxSize)
	maxSize = 3000
	dir := t.TempDir()
	w := New(dir)
	line := []byte(strings.Repeat("x", maxSize/3))
	for _, mark := range []string{"a", "b", "c", "d", "e"} {
		w.Write(append([]byte(mark), line...))
	}
	for _, n := range []string{name, oldName} {
		if fi, err := os.Stat(filepath.Join(dir, n)); err != nil || fi.Size() > int64(maxSize) {
			t.Fatal(n, fi, err)
		}
	}
	old, now := read(t, filepath.Join(dir, oldName)), read(t, filepath.Join(dir, name))
	if !strings.Contains(old, " cx") || !strings.Contains(now, " ex") || strings.Contains(old+now, " ax") {
		t.Error("not the last two files")
	}
	w.Write([]byte(strings.Repeat("y", 2*maxSize)))
	if fi, _ := os.Stat(filepath.Join(dir, name)); fi.Size() > int64(maxSize) {
		t.Error("one long write:", fi.Size())
	}
}

func TestADirectoryThatCannotBeWritten(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	var rest strings.Builder
	w := io.MultiWriter(New(filepath.Join(file, "logs")), &rest)
	if _, err := io.WriteString(w, "on\n"); err != nil || rest.String() != "on\n" {
		t.Error(err, rest.String())
	}
}

func TestExport(t *testing.T) {
	dir, out := t.TempDir(), filepath.Join(t.TempDir(), "report.txt")
	os.WriteFile(filepath.Join(dir, oldName), []byte("earlier\n"), 0o600)
	New(dir).Write([]byte("later"))
	os.WriteFile(filepath.Join(dir, "data.json"), []byte("holdings"), 0o600)
	if err := Export(out, dir, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	got := read(t, out)
	if !strings.Contains(got, "version: 1.2.3\nsystem: ") || strings.Index(got, "earlier") > strings.Index(got, "later") ||
		!strings.Contains(got, "==== crash.log ====\n(none)") || strings.Contains(got, "holdings") {
		t.Error(got)
	}
	os.WriteFile(filepath.Join(dir, crash), []byte("panic: sh600519\n\t/Users/someone/x.go\n"), 0o600)
	if err := Export(out, dir, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if got = read(t, out); !strings.Contains(got, "panic: <code>\n\t~/x.go") {
		t.Error(got)
	}
	if Export(filepath.Join(out, "no"), dir, "") == nil {
		t.Error("a report that was not written")
	}
}
