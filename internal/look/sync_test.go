package look

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncer"
)

// constants are what dir declares of the type named, read from its source so
// that one added there is one these tests ask words for. Of an iota type the
// values are the positions.
func constants(t *testing.T, dir, typ string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			counting := false
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				if id, ok := v.Type.(*ast.Ident); ok {
					counting = id.Name == typ
				} else if v.Type != nil || len(v.Values) > 0 {
					counting = false
				}
				if !counting {
					continue
				}
				if len(v.Values) > 0 {
					if lit, ok := v.Values[0].(*ast.BasicLit); ok {
						s, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						out = append(out, s)
						continue
					}
				}
				out = append(out, strconv.Itoa(len(out)))
			}
		}
	}
	if len(out) < 3 {
		t.Fatalf("%s: found %q", typ, out)
	}
	return out
}

type enums struct {
	modes    []syncer.Mode
	whys     []syncer.Why
	sources  []syncer.Source
	clouds   []syncer.CloudState
	stages   []syncer.DeleteStage
	states   []account.State
	failures []account.Failure
}

func every(t *testing.T) (e enums) {
	for _, v := range constants(t, "../syncer", "Mode") {
		e.modes = append(e.modes, syncer.Mode(v))
	}
	for _, v := range constants(t, "../syncer", "Why") {
		e.whys = append(e.whys, syncer.Why(v))
	}
	for _, v := range constants(t, "../syncer", "Source") {
		e.sources = append(e.sources, syncer.Source(v))
	}
	for _, v := range constants(t, "../syncer", "CloudState") {
		e.clouds = append(e.clouds, syncer.CloudState(v))
	}
	for _, v := range constants(t, "../syncer", "DeleteStage") {
		e.stages = append(e.stages, syncer.DeleteStage(v))
	}
	for i := range constants(t, "../account", "State") {
		e.states = append(e.states, account.State(i))
	}
	for i := range constants(t, "../account", "Failure") {
		e.failures = append(e.failures, account.Failure(i))
	}
	return e
}

var testNow = time.Date(2027, 1, 1, 15, 0, 0, 0, time.UTC)

// said is every string held by v, and whether anything else in it is set.
func said(v reflect.Value) (texts []string, set bool) {
	switch v.Kind() {
	case reflect.String:
		if v.Len() > 0 {
			return []string{v.String()}, true
		}
	case reflect.Bool:
		return nil, v.Bool()
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			t, s := said(v.Index(i))
			texts, set = append(texts, t...), set || s
		}
	case reflect.Struct:
		for i := range v.NumField() {
			t, s := said(v.Field(i))
			texts, set = append(texts, t...), set || s
		}
	}
	return texts, set
}

// all is everything the sync's words can come to.
func all(t *testing.T, l Look) []any {
	e := every(t)
	var out []any
	add := func(v ...any) { out = append(out, v...) }
	signedIn := account.Status{State: account.SignedIn, Sync: true}
	statuses := []syncer.Status{
		{Ask: &syncer.Ask{FromAccount: []string{"a"}}},
		{Mode: syncer.On, Working: true},
		{Mode: syncer.On, Unsent: true},
		{Mode: syncer.On, Aligned: testNow.Add(-time.Hour), Count: 9},
		{Mode: syncer.On},
	}
	for _, m := range e.modes {
		for _, w := range e.whys {
			statuses = append(statuses, syncer.Status{Mode: m, Why: w, Wait: testNow.Add(time.Hour)},
				syncer.Status{Mode: m, Failed: w})
			for _, o := range e.sources {
				statuses = append(statuses, syncer.Status{Mode: m, Why: w, Over: o})
			}
		}
	}
	for _, st := range e.states {
		for _, f := range e.failures {
			status := account.Status{State: st, Failure: f, Sync: true}
			for _, s := range statuses[:5] {
				add(l.SyncCard(status, true, false, false, s, testNow), l.SyncCard(status, true, false, true, s, testNow))
			}
		}
	}
	for _, s := range statuses {
		for _, status := range []account.Status{signedIn, {State: account.SignedIn}} {
			add(l.SyncCard(status, true, false, false, s, testNow), l.SyncRow(status, s, testNow),
				l.CloudRow(status, s, testNow), l.SyncShort(status, s))
		}
	}
	for _, stage := range e.stages {
		for _, c := range append(e.clouds, "") {
			a := syncer.DeleteAsk{Stage: stage, Cloud: c, Codes: 9, Cancel: stage != syncer.DeleteSent}
			add(l.DeleteDialog(a, false, time.Time{}, testNow), l.DeleteDialog(a, true, testNow.Add(time.Hour), testNow))
		}
	}
	for _, c := range e.clouds {
		p := syncer.Preview{Cloud: c, Here: 5, There: 9, AfterTogether: 11}
		for i := range 8 {
			add(l.PreviewDialog(p, Asking{Restarted: i&1 != 0, Untouched: i&2 != 0, Fetching: i&4 != 0}))
		}
	}
	add(l.SyncFootnote(true), l.SyncFootnote(false), l.EnableDialog(9, false), l.EnableDialog(9, true),
		l.AskDialog(syncer.Ask{FromAccount: []string{"a"}, FromHere: []string{"b"}}), l.ConsentDialog(true), l.ConsentDialog(false),
		l.EnableError(syncer.ErrNotSaved), l.EnableError(syncer.ErrSignInAgain), l.EnableError(syncer.ErrNotNow),
		l.PreviewLost(), l.FetchedBanner(9), l.FetchedBanner(0), l.KeptBanner([]string{"甲"}), l.KeptBanner([]string{"甲", "乙"}),
		l.ResumeSync(), l.EmptyEntry(false), l.EmptyEntry(true), l.ReadingDialog(), l.Underway(), l.DisableUnsaved(),
		l.VerifyButton(), l.AskRemoveKept(2), l.SyncError(syncer.ErrNotSaved), l.SyncError(syncer.ErrNotNow),
		l.DeleteFailed(syncer.ErrNotSaved), l.DeleteFailed(syncer.ErrNotNow), l.Withdrawn(), l.ConsentButton(), l.DeleteEnded(signedIn, syncer.Status{}, testNow), l.ReviewEmpty("/x/reviews"), l.ReviewNotice())
	return out
}

func TestTheSyncSaysNothingVeiled(t *testing.T) {
	// The card keeps the fields of AccountCard, which are empty veiled too.
	for _, v := range all(t, Look{Veiled: true}) {
		if texts, set := said(reflect.ValueOf(v)); set {
			t.Fatalf("veiled says %q in %+v", texts, v)
		}
	}
}

func TestTheSyncWordsArePlain(t *testing.T) {
	for _, v := range all(t, Look{}) {
		texts, _ := said(reflect.ValueOf(v))
		for _, text := range texts {
			for _, no := range []string{"代次", "ETag", "授权标识", "墓碑", "冷却", "Forsakesoul 账号", "处改动", "正在上传"} {
				if strings.Contains(text, no) {
					t.Fatalf("%q says %q", text, no)
				}
			}
		}
	}
}

func TestEveryWayTheSyncStandsHasWords(t *testing.T) {
	e, l := every(t), Look{}
	for _, w := range e.whys {
		if w == syncer.NoReason {
			continue
		}
		if text, _ := syncWhy(w, "", testNow.Add(time.Hour), testNow); text == "" {
			t.Errorf("why %q has no words", w)
		}
		if syncFailed(w, testNow.Add(time.Hour), testNow) == "" {
			t.Errorf("failed %q has no words", w)
		}
	}
	for _, m := range e.modes {
		for _, w := range e.whys {
			for _, sync := range []bool{true, false} {
				status := account.Status{State: account.SignedIn, Sync: sync}
				s := syncer.Status{Mode: m, Why: w}
				row, card := l.SyncRow(status, s, testNow), l.SyncCard(status, true, false, false, s, testNow)
				if !row.Shown || row.Title == "" || row.Note == "" || card.Title != "已登录" || card.Note == "" {
					t.Errorf("%q %q sync=%v: %+v %+v", m, w, sync, row, card)
				}
				if short := l.SyncShort(status, s); !slices.Contains([]string{"", "已同步", "待同步", "待确认", "有问题"}, short) {
					t.Errorf("%q %q: short %q", m, w, short)
				} else if short == "已同步" && (m != syncer.On || !sync || card.Green == false && w == "") {
					t.Errorf("%q %q sync=%v: %q, green %v", m, w, sync, short, card.Green)
				}
			}
		}
	}
}

func TestTooMuchSaysWhoseAndTheLimit(t *testing.T) {
	limits := map[syncer.Why]string{syncer.TooMany: "500 只", syncer.TooManyGroups: "30 组",
		syncer.NameTooLong: "20 个字", syncer.TooBig: "16 KB"}
	whose := map[syncer.Source]string{syncer.OverHere: "这台电脑", syncer.OverTogether: "两边合起来",
		syncer.OverAccount: "账号里"}
	for _, o := range every(t).sources {
		for w, limit := range limits {
			text, _ := syncWhy(w, o, time.Time{}, testNow)
			if whose[o] == "" || !strings.Contains(text, whose[o]) || !strings.Contains(text, limit) ||
				!strings.Contains(text, "本机改动都还在") {
				t.Errorf("%q %q: %q", w, o, text)
			}
		}
	}
}

// Signed out, whatever the sync last was, nothing is syncing or waiting.
func TestTheSignInComesFirst(t *testing.T) {
	e, l := every(t), Look{}
	for _, st := range e.states {
		if st == account.SignedIn {
			continue
		}
		for _, f := range e.failures {
			for _, m := range e.modes {
				for _, w := range e.whys {
					status := account.Status{State: st, Failure: f, Sync: true}
					s := syncer.Status{Mode: m, Why: w, Failed: w, Unsent: true, Working: true,
						Wait: testNow.Add(time.Hour), Ask: &syncer.Ask{}}
					if l.SyncRow(status, s, testNow).Shown || l.CloudRow(status, s, testNow).Shown ||
						l.SyncShort(status, s) != "" {
						t.Fatalf("state %d %q %q: shown", st, m, w)
					}
					c := l.SyncCard(status, true, false, true, s, testNow)
					if c.Title == "" || c.SignedIn || c.Green {
						t.Fatalf("state %d %q: %+v", st, m, c)
					}
					for _, no := range []string{"正在同步", "待同步", "等到", "等你确认", "已同步"} {
						if strings.Contains(c.Title+c.Note+c.Button, no) {
							t.Fatalf("state %d %q %q: %+v", st, m, w, c)
						}
					}
				}
			}
		}
	}
	if c := l.SyncCard(account.Status{}, true, false, false, syncer.Status{}, testNow); c.Note != "登录后，换电脑也能取回自选" ||
		c.Button != "登录" || !c.Primary {
		t.Errorf("not signed in: %+v", c)
	}
	other := account.Status{State: account.SignedIn, Failure: account.OtherAccount}
	for _, c := range []AccountCard{l.AccountCard(other, true, false),
		l.SyncCard(other, true, false, true, syncer.Status{Mode: syncer.On}, testNow)} {
		if c.Note != "选的不是现在登录的账号，原来的登录没变" || c.Button != "退出登录" {
			t.Errorf("another account: %+v", c)
		}
	}
}

func TestTheSyncWordsThatMatter(t *testing.T) {
	l := Look{}
	in := account.Status{State: account.SignedIn, Sync: true}
	note := func(s syncer.Status) string { return l.SyncRow(in, s, testNow).Note }
	for _, x := range []struct {
		got  string
		want []string
	}{
		{note(syncer.Status{Mode: syncer.Confirm, Why: syncer.Missing}), []string{"云端没有", "可能是同步服务暂时关闭"}},
		{note(syncer.Status{Mode: syncer.Off, Why: syncer.Unsure}), []string{"不确定", "再点一次删除", "重新开启"}},
		{note(syncer.Status{Mode: syncer.On, Why: syncer.Limited, Wait: testNow.Add(90 * time.Second)}), []string{"等到 15:02"}},
		{note(syncer.Status{Mode: syncer.On, Why: syncer.Limited, Wait: testNow.Add(22 * time.Hour)}), []string{"等到 1月2日 13:00"}},
		{note(syncer.Status{Mode: syncer.On, Unsent: true}), []string{"有改动待同步"}},
		{note(syncer.Status{Mode: syncer.On, Working: true, Unsent: true}), []string{"正在同步"}},
		{note(syncer.Status{Mode: syncer.On, Count: 9, Aligned: testNow}), []string{"9 只自选已同步，刚刚"}},
		{strings.Join(l.DeleteDialog(syncer.DeleteAsk{Stage: syncer.DeleteQueued, Cancel: true}, true, time.Time{}, testNow).Lines, ""),
			[]string{"云端刚有变化", "还没有删除", "同步是关的", "可能要等"}},
	} {
		for _, w := range x.want {
			if !strings.Contains(x.got, w) {
				t.Errorf("%q lacks %q", x.got, w)
			}
		}
	}
	never := syncer.Status{Mode: syncer.On}
	if c := l.SyncCard(in, true, false, false, never, testNow); c.Green || l.SyncShort(in, never) != "" {
		t.Errorf("never aligned, yet synced: %+v %q", c, l.SyncShort(in, never))
	}
	if d := l.DeleteDialog(syncer.DeleteAsk{Stage: syncer.DeleteQueued, Cancel: true}, false, time.Time{}, testNow); d.Cancel == "" || d.OK != "" {
		t.Errorf("queued: %+v", d)
	}
	if d := l.DeleteDialog(syncer.DeleteAsk{Stage: syncer.DeleteSent}, false, time.Time{}, testNow); d.Cancel != "" || d.OK != "" {
		t.Errorf("sent: %+v", d)
	}
}

func TestReviewsAreSaidToStayInFivePlaces(t *testing.T) {
	l := Look{}
	for name, texts := range map[string]string{
		"settings":     l.SyncFootnote(true),
		"settings out": l.SyncFootnote(false),
		"enabling":     l.EnableDialog(1, false).Warn,
		"merging":      l.PreviewDialog(syncer.Preview{Cloud: syncer.Present}, Asking{}).Warn,
		"empty list":   l.EmptyEntry(false).Note,
		"signed in":    l.EmptyEntry(true).Note,
		"no review":    l.ReviewEmpty("").Explain,
		"first review": strings.Join(l.ReviewNotice(), ""),
	} {
		if !strings.Contains(texts, "复盘笔记不会同步") {
			t.Error(name, ":", texts)
		}
	}
}

func TestTheSyncNamesEachSystem(t *testing.T) {
	was := Mac
	t.Cleanup(func() { Mac = was })
	for mac, want := range map[bool]string{true: "在访达中显示", false: "在文件夹中显示"} {
		Mac = mac
		how := strings.Join(Look{}.ReviewEmpty("/given/reviews").How, "")
		for _, w := range []string{want, "：/given/reviews"} {
			if !strings.Contains(how, w) {
				t.Errorf("mac=%v lacks %q: %s", mac, w, how)
			}
		}
		if strings.Contains(how, "pulse") {
			t.Error("a folder of its own:", how)
		}
	}
}

// A renewal that fails in the background is not told to the signed in.
func TestOnlyALeaveAskedForTellsItsFailure(t *testing.T) {
	l := Look{}
	s := syncer.Status{Mode: syncer.On, Count: 9, Aligned: testNow}
	for _, f := range every(t).failures {
		status := account.Status{State: account.SignedIn, Failure: f, Sync: true}
		if c := l.SyncCard(status, true, false, false, s, testNow); c.Note != "9 只自选已同步，刚刚" || !c.Green {
			t.Errorf("failure %d, unasked: %+v", f, c)
		}
		told := signedInFailure(f)
		if c := l.SyncCard(status, true, false, true, s, testNow); told != "" && (c.Note != told || c.Green) {
			t.Errorf("failure %d, asked: %+v", f, c)
		}
	}
}

func TestTheShortWordTellsAQuestionFromAFault(t *testing.T) {
	l, in := Look{}, account.Status{State: account.SignedIn, Sync: true}
	want := map[string][]syncer.Status{
		"待确认": {{Mode: syncer.Confirm}, {Mode: syncer.Confirm, Why: syncer.Missing}, {Mode: syncer.On, Ask: &syncer.Ask{}}},
		"有问题": {{Why: syncer.Damaged}, {Why: syncer.Unreadable}, {Why: syncer.NewerState}, {Mode: syncer.On, Why: syncer.NotSaved},
			{Mode: syncer.On, Why: syncer.TooMany}, {Mode: syncer.On, Why: syncer.TooManyGroups},
			{Mode: syncer.On, Why: syncer.NameTooLong}, {Mode: syncer.On, Why: syncer.TooBig}},
	}
	for word, all := range want {
		for _, s := range all {
			if got := l.SyncShort(in, s); got != word {
				t.Errorf("%q %q: %q, want %q", s.Mode, s.Why, got, word)
			}
		}
	}
	row := l.CloudRow(in, syncer.Status{Mode: syncer.On, Aligned: testNow}, testNow)
	if row.Note != "上次同步：刚刚" {
		t.Error(row.Note)
	}
	for _, m := range []syncer.Mode{syncer.Unasked, syncer.Declined, syncer.Off} {
		if note := l.SyncRow(in, syncer.Status{Mode: m}, testNow).Note; strings.Contains(note, "只在本机") {
			t.Errorf("%q claims there is no copy: %s", m, note)
		}
	}
}

// What waits to be sent is said to be waiting only where it goes by itself.
func TestTroubleIsToldBeforeWhatWaits(t *testing.T) {
	l, in := Look{}, account.Status{State: account.SignedIn, Sync: true}
	seen := map[syncProblem]int{}
	for _, w := range every(t).whys {
		_, problem := syncWhy(w, "", time.Time{}, testNow)
		want := "待同步"
		if problem == trouble {
			want = "有问题"
		}
		seen[problem]++
		if got := l.SyncShort(in, syncer.Status{Mode: syncer.On, Why: w, Unsent: true}); got != want {
			t.Errorf("%q: %q, want %q", w, got, want)
		}
	}
	if seen[passing] == 0 || seen[trouble] == 0 {
		t.Error("one kind only:", seen)
	}
}

func TestWhatTheQuestionSaysWillHappen(t *testing.T) {
	l := Look{}
	lines := func(cloud syncer.CloudState, a Asking) (Dialog, string) {
		d := l.PreviewDialog(syncer.Preview{Cloud: cloud, Here: 5, There: 9, AfterTogether: 11}, a)
		return d, strings.Join(d.Lines, "")
	}
	for _, restarted := range []bool{false, true} {
		_, text := lines(syncer.Present, Asking{Untouched: true, Restarted: restarted})
		if !strings.Contains(text, "换成账号里的 9 只") || strings.Contains(text, "不会丢掉") || strings.Contains(text, "可能会回来") {
			t.Error("a new install's:", text)
		}
	}
	if _, text := lines(syncer.Present, Asking{}); !strings.Contains(text, "不会丢掉任何一只") {
		t.Error("a merge:", text)
	}
	if d, _ := lines(syncer.Never, Asking{}); d.Title != "" {
		t.Error("asked where there is nothing to ask:", d)
	}
	d, text := lines(syncer.Never, Asking{Fetching: true})
	if d.OK != "开启同步" || d.Cancel != "先不同步" || !strings.HasPrefix(text, "账号里还没有自选。") ||
		!strings.Contains(text, "这台电脑的 5 只自选会保存到你的账号") {
		t.Errorf("nothing to fetch: %+v", d)
	}
	enabling := l.EnableDialog(5, true).Lines
	if text := strings.Join(enabling, ""); strings.Contains(text, "5 只自选会保存") || !strings.Contains(text, "改过的自选会保存") {
		t.Error("claims a new install's lists are sent:", text)
	}
	if d, _ := lines(syncer.Never, Asking{Fetching: true, Untouched: true}); !slices.Equal(d.Lines[1:], enabling) {
		t.Error("fetched and enabled say it differently:", d.Lines)
	}
	if got := l.ConsentDialog(false).Lines[0]; strings.Contains(got, "现在登录") {
		t.Error("signed out:", got)
	}
	if got := l.ConsentDialog(true).Lines[0]; !strings.Contains(got, "现在登录的账号") {
		t.Error("signed in:", got)
	}
}

// Every error the engine gives has words of its own.
func TestEveryEngineErrorHasWords(t *testing.T) {
	known := map[string]error{"ErrNotSaved": syncer.ErrNotSaved, "ErrSignInAgain": syncer.ErrSignInAgain,
		"ErrNotNow": syncer.ErrNotNow}
	files, err := filepath.Glob("../syncer/*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for name := range f.Scope.Objects {
			if !strings.HasPrefix(name, "Err") || !ast.IsExported(name) {
				continue
			}
			seen++
			if known[name] == nil {
				t.Error("no words asked for", name)
			}
		}
	}
	if seen != len(known) {
		t.Error("the engine gives", seen, "errors")
	}
	said := map[string]bool{}
	for name, err := range known {
		text := (Look{}).EnableError(fmt.Errorf("wrapped: %w", err))
		if text == "" || said[text] {
			t.Error(name, ":", text)
		}
		said[text] = true
	}
	if (Look{}).EnableError(nil) != "" {
		t.Error("words for no error")
	}
}
