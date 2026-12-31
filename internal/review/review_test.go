package review

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func valid(code string) bool { return strings.HasPrefix(code, "sh") || strings.HasPrefix(code, "hk") }

// alone gives the test a home of its own, so that where the real one is and
// what it syncs has no say.
func alone(t testing.TB) string {
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	for _, k := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		t.Setenv(k, "")
	}
	return home
}

func library(t testing.TB) (*Library, string) {
	alone(t)
	root := filepath.Join(t.TempDir(), "reviews")
	return New(root, valid), root
}

func put(t testing.TB, root, name, text string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func list(t *testing.T, l *Library) []Meta {
	t.Helper()
	m, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func link(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skip("no symbolic links here")
	}
}

func codes(s []Stock) (out []string) {
	for _, x := range s {
		out = append(out, x.Code)
	}
	return out
}

func TestSeveralOfADayAndNamesWithoutOne(t *testing.T) {
	l, root := library(t)
	if m := list(t, l); len(m) != 0 {
		t.Fatal(m)
	}
	for _, n := range []string{"2026-12-24.md", "2026-12-25 副本.md", "2026-12-25.md", "2026-12-25-2.MD",
		"2026-02-30.md", "2026-12-251.md", "想法.md", "note.txt"} {
		put(t, root, n, "x\n")
	}
	if err := os.Mkdir(filepath.Join(root, "2026-12-26.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range list(t, l) {
		got = append(got, m.Day+"|"+m.Key)
	}
	want := []string{"2026-12-25|2026-12-25.md", "2026-12-25|2026-12-25 副本.md", "2026-12-25|2026-12-25-2.MD",
		"2026-12-24|2026-12-24.md", "|2026-02-30.md", "|2026-12-251.md", "|想法.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if err := os.Rename(filepath.Join(root, "想法.md"), filepath.Join(root, "2026-12-23.md")); err != nil {
		t.Fatal(err)
	}
	if m := list(t, l); m[4].Key != "2026-12-23.md" || m[4].Day != "2026-12-23" {
		t.Fatal(m[4])
	}
	for _, key := range []string{"", "..", "../x.md", `a\b.md`, "sub/x.md", "note.txt", "gone.md"} {
		if _, err := l.Read(key); !errors.Is(err, ErrGone) {
			t.Errorf("Read(%q) = %v", key, err)
		}
	}
}

func TestCreateNeverTouchesOneThatIsThere(t *testing.T) {
	l, root := library(t)
	key, err := l.Create("2026-12-25", "大盘：上证 1", []Section{{"贵州\n茅台", "sh600519", "记录时：1"}, {"", "hk00700", ""}, {"again", "sh600519", ""}})
	if err != nil || key != "2026-12-25.md" {
		t.Fatal(key, err)
	}
	want := "# 2026-12-25 周五 复盘\n\n大盘：上证 1\n\n## 今天整体\n\n\n## 做了什么，为什么\n\n\n## 接下来注意什么\n\n\n教训：\n" +
		"\n## 贵州 茅台 sh600519\n\n记录时：1\n\n想法：\n\n什么情况说明我错了：\n" +
		"\n## hk00700 hk00700\n\n想法：\n\n什么情况说明我错了：\n"
	if got := text(t, root, key); got != want {
		t.Fatalf("got %q", got)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{root: 0o700, filepath.Join(root, key): 0o600} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != mode {
				t.Error(fi.Mode(), err)
			}
		}
	}
	if _, err := l.Create("2026-12-25", "", nil); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	if text(t, root, key) != want {
		t.Fatal("changed")
	}
	m := list(t, l)[0]
	if m.Gist != "" || !slices.Equal(codes(m.Stocks), []string{"sh600519", "hk00700"}) {
		t.Fatal(m)
	}
	if _, err := l.Create("2026-02-30", "", nil); !errors.Is(err, ErrFormat) {
		t.Fatal(err)
	}
	if _, err := l.Create("2026-12-26", "", []Section{{"x", "nope", ""}}); !errors.Is(err, ErrFormat) {
		t.Fatal(err)
	}
}

func TestADirectoryUnderTheStandardNameIsThereAlready(t *testing.T) {
	l, root := library(t)
	taken := filepath.Join(root, "2026-12-25.md")
	put(t, taken, "kept.txt", "kept")
	if _, err := l.Create("2026-12-25", "", nil); err != ErrExists {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(taken)
	if err != nil || len(entries) != 1 || text(t, taken, "kept.txt") != "kept" {
		t.Fatal(entries, err)
	}
}

func TestHeadingsGistsAndFences(t *testing.T) {
	l, root := library(t)
	long := strings.Repeat("长", 41)
	put(t, root, "a.md", "\ufeff## 甲 公司 sh1\r\n想法：看好\r\n### 细节 sh9\r\n## 今天整体\r\n大盘：x\r\n补写于 y\r\n原因：\r\n"+long+"\r\n"+
		"````\r\n## 内 sh2\r\n```\r\n## 内 sh3\r\n````  \r\n~~~ a`b\r\n## 内 sh4\r\n~~~\r\n```inline``` text\r\n"+
		"   ## 乙 sh5\r\n    ## 缩进 sh6\r\n## sh7\r\n##无空格 sh8\r\n## 坏 xx1\r\n## 甲 公司 sh1\r\n")
	m := list(t, l)[0]
	if !slices.Equal(codes(m.Stocks), []string{"sh1", "sh5"}) {
		t.Fatal(codes(m.Stocks))
	}
	if m.Stocks[0].Name != "甲 公司" || m.Stocks[0].Gist != "看好" || m.Gist != strings.Repeat("长", 40)+"…" {
		t.Fatalf("%+v", m)
	}
	put(t, root, "b.md", strings.Repeat("y", 100<<10)+"\n## 长行之后 sh1\n")
	if m := list(t, l)[1]; len(m.Stocks) != 1 {
		t.Fatal(m.Stocks)
	}
	for _, open := range []string{"```\n## x sh1\n", "~~~~\n~~~\n"} {
		put(t, root, "c.md", open)
		d, err := l.Read("c.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.Append("c.md", d.Version, []Section{{"x", "sh2", ""}}); !errors.Is(err, ErrFence) {
			t.Fatal(err)
		}
		if text(t, root, "c.md") != open {
			t.Fatal("changed")
		}
	}
}

func TestAppendKeepsEveryByteAndAddsACodeOnce(t *testing.T) {
	l, root := library(t)
	section := func(eol string) string {
		return strings.ReplaceAll("## 乙 sh2\n\n想法：\n\n什么情况说明我错了：\n", "\n", eol)
	}
	for _, c := range []struct{ old, gap, eol string }{
		{"", "", "\n"},
		{"## 甲 sh1", "\n\n", "\n"},
		{"## 甲 sh1\n", "\n", "\n"},
		{"## 甲 sh1\n\n", "", "\n"},
		{"\ufeff## 甲 sh1\r\n", "\r\n", "\r\n"},
		{"## 甲 sh1\r\n\r\n", "", "\r\n"},
		{"x\r\ny", "\r\n\r\n", "\r\n"},
	} {
		put(t, root, "a.md", c.old)
		d, err := l.Read("a.md")
		if err != nil {
			t.Fatal(err)
		}
		in := []Section{{"乙", "sh2", ""}, {"乙", "sh2", ""}}
		if strings.Contains(c.old, "sh1") {
			in = append(in, Section{"甲", "sh1", ""})
		}
		added, err := l.Append("a.md", d.Version, in)
		if err != nil || !slices.Equal(added, []string{"sh2"}) {
			t.Fatal(added, err)
		}
		if got, want := text(t, root, "a.md"), c.old+c.gap+section(c.eol); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		d, _ = l.Read("a.md")
		if added, err := l.Append("a.md", d.Version, in[:1]); err != nil || len(added) != 0 {
			t.Fatal(added, err)
		}
	}
}

func TestAppendRefusesWhatHasChangedOrGone(t *testing.T) {
	l, root := library(t)
	in := []Section{{"乙", "sh2", ""}}
	put(t, root, "a.md", "one\n")
	old := list(t, l)[0]
	fi, err := os.Stat(filepath.Join(root, "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "a.md", "two\n")
	if err := os.Chtimes(filepath.Join(root, "a.md"), time.Time{}, fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if now := list(t, l)[0]; now.Version == old.Version || now.Gist != "two" {
		t.Fatal("the new content is not seen")
	}
	if _, err := l.Append("a.md", old.Version, in); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append("a.md", old.Version, in); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a.md")); err == nil {
		t.Fatal("made again")
	}
}

func TestOneMebibyteIsTheMost(t *testing.T) {
	l, root := library(t)
	put(t, root, "a.md", strings.Repeat("a", maxSize))
	put(t, root, "b.md", strings.Repeat("a", maxSize+1))
	put(t, root, "c.md", "\xff")
	put(t, root, "d.md", "a\x00")
	m := list(t, l)
	for i, want := range []error{nil, ErrTooBig, ErrFormat, ErrFormat} {
		if m[i].Problem != want {
			t.Error(m[i].Key, m[i].Problem)
		}
		if _, err := l.Read(m[i].Key); err != want {
			t.Error(m[i].Key, err)
		}
	}
	in := []Section{{"乙", "sh2", ""}}
	add, _, _ := l.sections(in, map[string]bool{}, "\n")
	for _, over := range []int{0, 1} {
		old := strings.Repeat("a", maxSize-len(add)-2+over)
		put(t, root, "a.md", old)
		_, err := l.Append("a.md", versionOf([]byte(old)), in)
		if over == 0 && (err != nil || len(text(t, root, "a.md")) != maxSize) {
			t.Fatal(err)
		}
		if over == 1 && (!errors.Is(err, ErrTooBig) || text(t, root, "a.md") != old) {
			t.Fatal(err)
		}
	}
	if _, err := l.Create("2026-12-25", strings.Repeat("a", maxSize), nil); !errors.Is(err, ErrTooBig) {
		t.Fatal(err)
	}
}

func TestAFailedWriteIsNotTriedAgain(t *testing.T) {
	l, root := library(t)
	in := []Section{{"乙", "sh2", ""}}
	was := writeTo
	t.Cleanup(func() { writeTo = was })
	broken := errors.New("disk at /secret")
	for name, c := range map[string]struct {
		write func(*os.File, []byte) (int, error)
		want  error
	}{
		"nothing written": {func(*os.File, []byte) (int, error) { return 0, broken }, ErrAccess},
		"half written": {func(f *os.File, b []byte) (int, error) {
			n, _ := f.Write(b[:len(b)/2])
			return n, broken
		}, ErrUnsure},
		"short without a word": {func(f *os.File, b []byte) (int, error) { return f.Write(b[:1]) }, ErrUnsure},
		"not what was meant":   {func(f *os.File, b []byte) (int, error) { f.WriteString("?"); return len(b), nil }, ErrUnsure},
	} {
		put(t, root, "a.md", "one\n")
		calls := 0
		writeTo = func(f *os.File, b []byte) (int, error) { calls++; return c.write(f, b) }
		if _, err := l.Append("a.md", versionOf([]byte("one\n")), in); err != c.want || calls != 1 {
			t.Error(name, err, calls)
		}
		if !strings.HasPrefix(text(t, root, "a.md"), "one\n") {
			t.Error(name, "lost what was there")
		}
	}
	calls := 0
	writeTo = func(*os.File, []byte) (int, error) { calls++; return 0, broken }
	if _, err := l.Create("2026-12-25", "", nil); err != ErrUnsure || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestAFailedCreateLeavesWhatAnEditorPutThere(t *testing.T) {
	l, root := library(t)
	was := writeTo
	t.Cleanup(func() { writeTo = was })
	writeTo = func(f *os.File, _ []byte) (int, error) {
		// Closed first: Windows does not rename over an open file.
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		put(t, root, "editor.tmp", "saved by the editor")
		if err := os.Rename(filepath.Join(root, "editor.tmp"), f.Name()); err != nil {
			t.Fatal(err)
		}
		return 0, io.ErrShortWrite
	}
	if _, err := l.Create("2026-12-25", "", nil); err != ErrUnsure {
		t.Fatal(err)
	}
	if got := text(t, root, "2026-12-25.md"); got != "saved by the editor" {
		t.Fatalf("got %q", got)
	}
}

func TestLinksAreRefused(t *testing.T) {
	l, root := library(t)
	other := t.TempDir()
	put(t, other, "out.md", "secret\n")
	put(t, root, "a.md", "x\n")
	link(t, filepath.Join(other, "out.md"), filepath.Join(root, "link.md"))
	if m := list(t, l); len(m) != 1 {
		t.Fatal(m)
	}
	if _, err := l.Read("link.md"); err != ErrPlace {
		t.Fatal(err)
	}
	if _, err := l.Path("link.md"); err != ErrPlace {
		t.Fatal(err)
	}
	if p, err := l.Path("a.md"); err != nil || p != filepath.Join(root, "a.md") {
		t.Fatal(p, err)
	}
	linked := filepath.Join(t.TempDir(), "reviews")
	link(t, other, linked)
	l = New(linked, valid)
	if _, err := l.List(context.Background()); err != ErrPlace {
		t.Fatal(err)
	}
	if _, err := l.Create("2026-12-25", "", nil); err != ErrPlace {
		t.Fatal(err)
	}
}

func TestSyncedFoldersAreRefused(t *testing.T) {
	home := alone(t)
	ctx := context.Background()
	was := goos
	t.Cleanup(func() { goos = was })
	refused := func(root string) bool {
		t.Helper()
		_, err := New(root, valid).List(ctx)
		if err != nil && err != ErrPlace {
			t.Fatal(err)
		}
		return err != nil
	}
	at := func(p ...string) string { return filepath.Join(append([]string{home}, p...)...) }
	for _, root := range []string{
		at("Library", "Mobile Documents", "r"), at("Library", "CloudStorage", "r"), at("Dropbox", "r"),
		at("OneDrive - Work", "r"), at("Google Drive", "r"), at("iCloud Drive", "r"), at("iCloudDrive"),
		at("坚果云", "r"), at("Nutstore Files", "r"),
	} {
		if !refused(root) {
			t.Error("allowed", root)
		}
	}
	t.Setenv("OneDriveCommercial", at("work"))
	if !refused(at("work", "r")) || refused(at("workshop")) {
		t.Error("environment")
	}
	goos = "darwin"
	if refused(at("Documents", "r")) || refused(at("Desktop", "r")) {
		t.Error("refused without iCloud")
	}
	if err := os.MkdirAll(at("Library", "Mobile Documents", "com~apple~CloudDocs", "Documents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !refused(at("documents", "r")) || !refused(at("Desktop", "r")) {
		t.Error("allowed with iCloud")
	}
	goos = was

	// The parent is a link into a synced folder and reviews is not there yet.
	if err := os.MkdirAll(at("Dropbox", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	link(t, at("Dropbox", "data"), at("data"))
	if !refused(at("data", "reviews")) {
		t.Error("allowed through a link")
	}
	// A drive that has been taken out leaves the rest usable.
	link(t, at("unplugged"), at("gone"))
	for _, dir := range []string{at("not", "there"), at("gone")} {
		t.Setenv("OneDrive", dir)
		if refused(at("plain", "reviews")) {
			t.Error("refused for a synced folder that is not there")
		}
	}
	t.Setenv("OneDrive", "")
	link(t, at("nowhere"), at("dangling"))
	if !refused(at("dangling", "reviews")) {
		t.Error("allowed what cannot be resolved")
	}
}

func TestASyncedFolderThatIsALink(t *testing.T) {
	was := goos
	t.Cleanup(func() { goos = was })
	for _, known := range [][]string{{"Library", "CloudStorage"}, {"Library", "Mobile Documents"}, {"Documents"}} {
		home := alone(t)
		goos = "darwin"
		at := func(p ...string) string { return filepath.Join(append([]string{home}, p...)...) }
		if known[0] == "Documents" {
			if err := os.MkdirAll(at("Library", "Mobile Documents", "com~apple~CloudDocs", "Documents"), 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.MkdirAll(at("Library"), 0o700); err != nil {
			t.Fatal(err)
		}
		dest := t.TempDir()
		link(t, dest, at(known...))
		alias := at("alias")
		link(t, dest, alias)
		for _, root := range []string{dest, alias, at(known...)} {
			root = filepath.Join(root, "reviews")
			if _, err := New(root, valid).Create("2026-12-25", "", nil); err != ErrPlace {
				t.Error(known, root, err)
			}
		}
	}
}

func TestProtectsUnderAnyName(t *testing.T) {
	l, root := library(t)
	parent := filepath.Dir(root)
	out := t.TempDir()
	check := func() {
		t.Helper()
		for _, p := range []string{root, filepath.Join(root, "a.md"), filepath.Join(root, "new", "b.md"),
			// Not joined, which would take the ".." out: read as it stands it
			// leads elsewhere, yet what it means cannot be told.
			root + string(filepath.Separator) + ".." + string(filepath.Separator) + "elsewhere", ""} {
			if !l.Protects(p) {
				t.Error("open:", p)
			}
		}
		for _, p := range []string{parent, root + "-2", filepath.Join(out, "a.md")} {
			if l.Protects(p) {
				t.Error("held:", p)
			}
		}
		if runtime.GOOS != "linux" && !l.Protects(filepath.Join(parent, "REVIEWS", "a.md")) {
			t.Error("case")
		}
	}
	check() // nothing there yet
	put(t, root, "a.md", "x")
	check()
	alias := filepath.Join(out, "alias")
	link(t, root, alias)
	if !l.Protects(filepath.Join(alias, "a.md")) || !l.Protects(filepath.Join(alias, "not-yet.md")) {
		t.Error("alias")
	}
	link(t, filepath.Join(out, "nowhere"), filepath.Join(out, "dangling"))
	if !l.Protects(filepath.Join(out, "dangling")) {
		t.Error("cannot tell, yet said no")
	}
}

func TestErrorsNameNothing(t *testing.T) {
	l, root := library(t)
	for _, err := range []error{ErrPlace, ErrExists, ErrGone, ErrChanged, ErrFormat, ErrTooBig, ErrFence, ErrAccess, ErrUnsure} {
		if strings.ContainsAny(err.Error(), `/\`) {
			t.Error(err)
		}
	}
	put(t, root, "secret.md", "```secret\n")
	_, err := l.Append("secret.md", "old", nil)
	_, gone := l.Read("secret-too.md")
	_, place := New(filepath.Join(root, "secret.md"), valid).Read("a.md")
	for _, err := range []error{err, gone, place} {
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), root) {
			t.Error(err)
		}
	}
}

func TestSearchAndCancel(t *testing.T) {
	l, root := library(t)
	put(t, root, "2026-12-25.md", "first\r\nHello World\r\nhello again\r\n")
	put(t, root, "Hello.md", "nothing\n")
	put(t, root, "bad-hello.md", "\xff")
	ctx := context.Background()
	got, err := l.Search(ctx, "hELLo")
	want := []Hit{{"2026-12-25.md", "Hello World"}, {"Hello.md", "Hello.md"}, {"bad-hello.md", "bad-hello.md"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	if got, err := l.Search(ctx, "  "); err != nil || got != nil {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := l.List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := l.Search(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func BenchmarkAThousandReviews(b *testing.B) {
	l, root := library(b)
	body := "# t\n\n## 甲 sh1\n\n" + strings.Repeat("一行普通的复盘内容。\n", 4096/31)
	for i := range 1000 {
		put(b, root, fmt.Sprintf("%s.md", time.Date(2024, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)), body)
	}
	b.Run("List", func(b *testing.B) {
		for b.Loop() {
			if m, err := l.List(context.Background()); err != nil || len(m) != 1000 {
				b.Fatal(err)
			}
		}
	})
	b.Run("Search", func(b *testing.B) {
		for b.Loop() {
			if _, err := l.Search(context.Background(), "没有这个词"); err != nil {
				b.Fatal(err)
			}
		}
	})
}
