package app

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

// seen is a synced app with its window.
type seen struct {
	*synced
	tt *ui.Tester
}

func see(c *synced) *seen {
	v := &seen{synced: c, tt: ui.NewTester(c.mainView, 980, 1800)}
	v.draw()
	return v
}

// draw does what is due and draws what came of it.
func (v *seen) draw() {
	v.t.Helper()
	v.run()
	v.tt.Advance(time.Second)
}

func (v *seen) click(label string) {
	v.t.Helper()
	v.draw()
	if err := v.tt.Click(label); err != nil {
		v.t.Fatal(label, ": ", err, v.tt.Texts())
	}
	v.tt.Advance(time.Second)
	v.draw()
}

func (v *seen) esc() {
	v.t.Helper()
	v.tt.Key(0, ui.KeyEscape)
	v.tt.Advance(time.Second)
	v.draw()
}

func (v *seen) shows(texts ...string) {
	v.t.Helper()
	for _, text := range texts {
		if !v.tt.HasText(text) {
			v.t.Fatalf("no %q in %q", text, v.tt.Texts())
		}
	}
}

func (v *seen) lacks(texts ...string) {
	v.t.Helper()
	for _, text := range texts {
		if v.tt.HasText(text) {
			v.t.Fatalf("%q in %q", text, v.tt.Texts())
		}
	}
}

func (v *seen) dialog() int { return v.screen.shown.Peek().kind }

func (v *seen) settings() {
	v.openSettings()
	v.draw()
}

func (v *seen) puts() int { return v.cloud.sent(http.MethodPut) }

// empty takes all the lists off this computer.
func (v *seen) empty() {
	v.data.Stocks, v.data.FundGroups, v.data.Top = nil, nil, nil
	v.closeDetail()
	v.saved.Set(v.data.Clone())
	// Past the moment a touched list is left alone.
	v.clock = v.clock.Add(time.Minute)
	v.draw()
}

// stored has another computer save a list of two at the account.
func (v *seen) stored() {
	v.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh601318", "usr_msft"} })
}

func turnedOnAndSeen(t *testing.T) *seen {
	t.Helper()
	return see(on(t))
}

func TestSigningInAsksOnceAndUploadsNothingByItself(t *testing.T) {
	v := see(newSynced(t))
	v.settings()
	v.click("登录")
	v.signInAnswers()
	v.draw()
	v.shows("在你的电脑之间同步自选？", "复盘笔记不会同步。换电脑时，要自己复制复盘文件夹。")
	if v.status().Mode != syncer.Unasked || v.cloud.requests() != 0 {
		t.Fatal("asked before the yes: ", v.cloud.asked)
	}
	v.click("先不同步")
	if v.status().Mode != syncer.Declined || v.puts() != 0 || v.dialog() != noSyncDialog {
		t.Fatal(v.status(), v.cloud.asked)
	}
	// The switch brings it back, and its yes turns it on.
	v.switchSync(true)
	v.draw()
	v.click("开启同步")
	v.is(syncer.On, "")
	if v.puts() != 1 {
		t.Fatal(v.cloud.asked)
	}
	v.shows("8 只自选已同步")
}

func TestClosingTheIntroByEscDeclinesNothing(t *testing.T) {
	v := see(newSynced(t))
	v.settings()
	v.click("登录")
	v.signInAnswers()
	v.draw()
	v.esc()
	if v.status().Mode != syncer.Unasked || v.dialog() != noSyncDialog || !v.edit.settings.Peek() {
		t.Fatal(v.status(), v.dialog())
	}
}

// The dialogs of the sync hold nothing of the lists, and do not keep the
// engine from them.
func TestASyncDialogIsNotBusy(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.stored()
	v.startSyncFlow(false)
	v.draw()
	v.shows("合并两边的自选？")
	if !(syncHost{v.app}).Ready() {
		t.Fatal("busy behind its own dialog")
	}
	was := len(v.data.Codes())
	v.click("合并并同步")
	v.is(syncer.On, "")
	if len(v.data.Codes()) != was+2 {
		t.Fatal(v.data.Codes())
	}
}

func TestAnEmptyComputerTakesTheListWithoutAsking(t *testing.T) {
	v := see(newSynced(t))
	v.empty()
	v.stored()
	v.shows("在别的电脑用过 Probelet？", "复盘笔记不会同步。")
	v.click("登录，取回自选")
	v.shows("在浏览器里同意同步")
	v.signInAnswers()
	v.draw()
	v.is(syncer.On, "")
	v.shows("已取回 2 只自选", "复盘笔记不会同步，要从原来的电脑复制")
	if v.dialog() != noSyncDialog {
		t.Fatal(v.dialog())
	}
	// Brought back from the browser on the settings.
	v.edit.settings.Set(false)
	v.click("知道了")
	v.lacks("已取回 2 只自选")
}

func TestAnEmptyListSignedInWithoutSyncOffersTheList(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.empty()
	v.stored()
	v.shows("取回自选")
	v.lacks("登录，取回自选")
	v.click("取回自选")
	v.is(syncer.On, "")
}

func TestNothingToFetchIsSaidAndAsked(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.empty()
	v.click("取回自选")
	v.shows("账号里还没有自选。")
	if v.puts() != 0 {
		t.Fatal(v.cloud.asked)
	}
}

// Agreed to, and the account took nothing: why is said, with a way to try
// again.
func TestAnEnableThatFailedIsSeenAndTriedAgain(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.cloud.fail = account.ErrSession
	v.startSyncFlow(false)
	v.draw()
	l := look.Look{}
	if v.screen.problem.Peek() == nil || v.dialog() != noSyncDialog {
		t.Fatal(v.status(), v.dialog(), v.tt.Texts())
	}
	v.shows(v.screen.problem.Peek().text(l))
	v.clock = v.clock.Add(time.Hour)
	v.click("重试")
	v.is(syncer.On, "")
	if v.screen.problem.Peek() != nil {
		t.Fatal("still said")
	}
}

func TestAButtonOfWhatWasShownBeforeDoesNothing(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.stored()
	v.startSyncFlow(false)
	v.draw()
	was := v.sync.view.Peek().Preview
	v.stored()
	v.data.Stocks = append(v.data.Stocks, "sz000002")
	v.persist()
	v.draw()
	if v.sync.view.Peek().Preview == was {
		t.Fatal("the same number")
	}
	v.confirmPreview(was, false)
	v.draw()
	if v.status().Mode == syncer.On || v.puts() != 0 || v.dialog() != previewDialog {
		t.Fatal(v.status(), v.cloud.asked, v.dialog())
	}
}

func TestClosingTheBrowserWaitGivesTheSyncUp(t *testing.T) {
	v := see(newSynced(t))
	v.startSyncFlow(false)
	v.tt.Advance(time.Second)
	v.shows("在浏览器里同意同步")
	v.esc()
	for v.account.running > 0 {
		v.posting()
	}
	v.draw()
	if v.sync.wish != nil || v.screen.flow || v.dialog() != noSyncDialog || v.cloud.requests() != 0 {
		t.Fatal(v.sync.wish, v.dialog(), v.cloud.asked)
	}
}

func deletionOpen(t *testing.T) *seen {
	t.Helper()
	v := turnedOnAndSeen(t)
	v.settings()
	v.click("删除…")
	v.shows("删除云端自选？", "服务器上的 8 只自选会被删除")
	return v
}

func TestTheDeletionIsCalledOffHoweverItCloses(t *testing.T) {
	for name, closeIt := range map[string]func(v *seen){
		"its button": nil,
		"Esc":        func(v *seen) { v.esc() },
		"settings":   func(v *seen) { v.edit.settings.Set(false); v.draw() },
		"window":     func(v *seen) { v.syncWindowClosed(); v.draw() },
		"veiled":     func(v *seen) { v.toggleLook(); v.draw() },
		"quit":       func(v *seen) { v.quit() },
	} {
		t.Run(name, func(t *testing.T) {
			v := deletionOpen(t)
			if name == "its button" {
				closeIt = func(v *seen) {
					n, ok := v.tt.AccessByRole(ui.RoleButton, "取消")
					if !ok {
						t.Fatal("no button")
					}
					v.tt.ClickAt(n.Bounds.Center())
					v.tt.Advance(time.Second)
					if v.screen.deleting {
						// The settings below have a button of the same name.
						v.syncDismissed(syncShown{kind: deleteDialog})
					}
				}
			}
			closeIt(v)
			if v.sync.engine.Status().Delete != nil || v.sync.deleteView || v.screen.deleting && name != "quit" {
				t.Fatalf("%+v %v %v", v.sync.engine.Status().Delete, v.sync.deleteView, v.screen.deleting)
			}
		})
	}
}

func TestADeletionStaysUntilItIsMade(t *testing.T) {
	v := deletionOpen(t)
	release := v.cloud.stall()
	v.tt.Click("删除云端自选")
	v.fire()
	v.tt.Advance(time.Second)
	v.shows("正在删除…", "已经发出删除请求，不能取消。")
	release()
	v.draw()
	v.is(syncer.Deleted, "")
	if v.dialog() != noSyncDialog || v.screen.deleting {
		t.Fatal(v.dialog())
	}
	v.shows("云端自选已删除，同步已停止")
}

func TestADeletionOfUnknownOutcomeIsSaidAndCanBeChecked(t *testing.T) {
	v := deletionOpen(t)
	v.cloud.srv.Next(http.MethodDelete, syncfake.Fault{Drop: true})
	v.click("删除云端自选")
	v.is(syncer.Off, syncer.Unsure)
	if v.dialog() != deleteDialog {
		t.Fatal("gone without a word")
	}
	v.shows("不确定云端删掉了没有")
	v.click("关闭")
	v.clock = v.clock.Add(time.Hour)
	v.click("核实")
	// The fake made the deletion before it dropped the connection.
	v.is(syncer.Deleted, "")
}

// The account's list changed as it was deleted: it is shown anew, and said.
func TestADeletionThatFoundAChangeIsAskedAgain(t *testing.T) {
	v := deletionOpen(t)
	v.stored()
	v.click("删除云端自选")
	v.shows("云端刚有变化，还没有删除。现在同步是关的。", "服务器上的 3 只自选会被删除")
	if v.dialog() != deleteDialog {
		t.Fatal(v.dialog())
	}
	v.click("删除云端自选")
	v.is(syncer.Deleted, "")
}

func TestDeletingWithoutLeaveSignsInAndAsksAgain(t *testing.T) {
	for _, name := range []string{"signed in", "given up", "another account"} {
		t.Run(name, func(t *testing.T) {
			finish := name != "given up"
			// Only a sign-in made at the browser comes back as the same account.
			build := turnedOn
			if name == "another account" {
				build = on
			}
			v := see(build(t))
			v.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: http.StatusForbidden})
			v.read()
			v.settings()
			v.click("删除…")
			v.shows("在浏览器里同意同步")
			if !finish {
				v.esc()
			}
			for v.account.running > 0 {
				v.posting()
			}
			v.cloud.mu.Lock()
			v.cloud.status = v.account.view.Peek().Status
			v.cloud.mu.Unlock()
			v.draw()
			switch {
			case name == "signed in" && v.dialog() != deleteDialog:
				t.Fatal("not asked again: ", v.dialog(), v.tt.Texts())
			case name != "signed in" && (v.dialog() != noSyncDialog || v.screen.leave.action != 0 || v.sync.deleteView):
				t.Fatal(v.dialog(), v.screen.leave)
			}
			// Nothing was turned on by the sign-in.
			if v.status().Mode == syncer.On {
				t.Fatal(v.status())
			}
		})
	}
}

// asked is an app with a large deletion waiting to be agreed to.
func asked(t *testing.T) *seen {
	t.Helper()
	v := turnedOnAndSeen(t)
	v.elsewhere(func(l *watch.List) { l.Stocks, l.Top, l.Groups = []string{"sh600519"}, nil, nil })
	v.read()
	v.draw()
	if v.status().Ask == nil {
		t.Fatal(v.status())
	}
	return v
}

func TestEscOnALargeDeletionOnlyPutsItAway(t *testing.T) {
	v := asked(t)
	v.shows("要删掉这么多自选吗？")
	v.esc()
	v.draw()
	if v.dialog() != noSyncDialog || v.status().Mode != syncer.On || v.status().Ask == nil {
		t.Fatal(v.dialog(), v.status())
	}
	v.settings()
	v.click("查看")
	v.shows("要删掉这么多自选吗？")
	v.click("确认删除")
	if v.status().Ask != nil || len(v.data.Codes()) != 1 {
		t.Fatal(v.status(), v.data.Codes())
	}
}

func TestRefusingALargeDeletionTurnsTheSyncOff(t *testing.T) {
	v := asked(t)
	was := len(v.data.Codes())
	v.click("关闭同步")
	if v.status().Mode != syncer.Off || len(v.data.Codes()) != was {
		t.Fatal(v.status())
	}
}

func TestAFailureOfARenewalIsNotTold(t *testing.T) {
	v := turnedOnAndSeen(t)
	v.settings()
	st := v.account.view.Peek().Status
	st.Failure = account.Unreachable
	st.Renewed = st.Renewed.Add(time.Minute)
	v.adopt(st)
	v.draw()
	v.lacks("没连上账号服务器，原来的登录没变")
	v.answered(st)
	v.draw()
	v.lacks("没连上账号服务器，原来的登录没变")
	v.sync.leaveAction = v.account.last + 1
	v.answered(st)
	v.draw()
	v.shows("没连上账号服务器，原来的登录没变")
}

func TestVeiledNothingOfTheSyncIsSeen(t *testing.T) {
	words := []string{"同步", "云端", "取回", "删除云端", "账号", "另一台电脑"}
	check := func(v *seen) {
		t.Helper()
		v.draw()
		for _, text := range v.tt.Texts() {
			for _, w := range words {
				if strings.Contains(text, w) {
					t.Fatalf("veiled says %q", text)
				}
			}
		}
	}
	// Nor a control left without its words.
	bare := func(v *seen) {
		t.Helper()
		check(v)
		for _, n := range v.tt.AccessAll() {
			if (n.Role == ui.RoleButton || n.Role == ui.RoleSwitch) && n.Name == "" {
				t.Fatalf("a control of no words: %+v", n)
			}
		}
	}
	kept := deletedElsewhere(t)
	kept.toggleLook()
	bare(kept)
	v := asked(t)
	v.toggleLook()
	if v.dialog() != noSyncDialog {
		t.Fatal("still open")
	}
	bare(v)
	v.empty()
	bare(v)
	v.settings()
	bare(v)
	// The sync goes on behind.
	if v.status().Mode != syncer.On || v.status().Ask == nil {
		t.Fatal(v.status())
	}
}

func TestWithNoAccountServiceNothingOfTheSyncIsSeen(t *testing.T) {
	was := accountIssuer
	t.Cleanup(func() { accountIssuer = was })
	accountIssuer = ""
	a := newTestApp(t)
	a.data.Plain = true
	a.data.Stocks, a.data.FundGroups = nil, nil
	a.closeDetail()
	a.saved.Set(a.data.Clone())
	a.startAccount()
	tt := settings(a)
	for _, text := range []string{"账号", "同步自选", "取回自选", "登录"} {
		if tt.HasText(text) {
			t.Fatal(text, tt.Texts())
		}
	}
	a.edit.settings.Set(false)
	a.showReviews()
	tt.Advance(time.Second)
	if a.syncWords(a.look()) || tt.HasText("查看复制方法") {
		t.Fatal(tt.Texts())
	}
}

// Every way the sync can stand draws, with no button of no words.
func TestEveryStandingDraws(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.empty()
	v.settings()
	modes := []syncer.Mode{syncer.Unasked, syncer.Declined, syncer.Off, syncer.On, syncer.Confirm, syncer.Deleted}
	whys := []syncer.Why{"", syncer.Restored, syncer.SignedInAgain, syncer.Missing, syncer.Uncertain, syncer.Reopened,
		syncer.Changed, syncer.Unpermitted, syncer.Deleting, syncer.Unsure, syncer.Damaged, syncer.Unreadable,
		syncer.NewerState, syncer.NotSaved, syncer.RemoteNewer, syncer.RemoteInvalid, syncer.RemoteTooBig,
		syncer.LocalInvalid, syncer.TooMany, syncer.TooManyGroups, syncer.NameTooLong, syncer.TooBig,
		syncer.Rejected, syncer.OverLimit, syncer.Failed, syncer.Limited, syncer.Refused}
	states := []account.Status{
		{State: account.SignedOut}, {State: account.SignedOut, Failure: account.Expired},
		{State: account.SignedIn, Sync: true}, {State: account.SignedIn},
		{State: account.Unreadable}, {State: account.Uncleared},
	}
	for _, st := range states {
		v.account.view.Set(accountView{Status: st, Read: true})
		for _, m := range modes {
			for _, w := range whys {
				for _, failed := range []syncer.Why{"", w} {
					v.sync.view.Set(syncView{Status: syncer.Status{Mode: m, Why: w, Failed: failed, Kept: []string{"sh600519"}}})
					v.tt.Advance(time.Millisecond)
					for _, n := range v.tt.AccessAll() {
						if n.Role == ui.RoleButton && n.Name == "" {
							t.Fatalf("%v %q %q: a button of no words", st.State, m, w)
						}
					}
				}
			}
		}
	}
}

func TestTheSidebarSaysHowTheSyncStands(t *testing.T) {
	v := turnedOnAndSeen(t)
	v.shows("已同步")
	v.data.Stocks = append(v.data.Stocks, "sz000002")
	v.cloud.srv.Next(http.MethodPut, syncfake.Fault{Drop: true})
	v.persist()
	v.draw()
	v.shows("待同步")
}

// deletedElsewhere is an app holding a code of which another computer has no
// more.
func deletedElsewhere(t *testing.T) *seen {
	t.Helper()
	v := turnedOnAndSeen(t)
	v.data.SetHolding("sh600519", store.Holding{Quantity: 100, Cost: 10})
	v.persist()
	v.saved.Set(v.data.Clone())
	v.elsewhere(func(l *watch.List) {
		l.Stocks = slices.DeleteFunc(l.Stocks, func(c string) bool { return c == "sh600519" })
	})
	v.read()
	v.draw()
	if !slices.Equal(v.status().Kept, []string{"sh600519"}) {
		t.Fatal(v.status())
	}
	return v
}

func TestACodeKeptHereIsTold(t *testing.T) {
	v := deletedElsewhere(t)
	v.shows("已在另一台电脑删除", "这台电脑记着它的持仓或提醒，所以先留着")
	v.click("留着")
	if len(v.status().Kept) != 0 || !v.keptCode("sh600519") || !slices.Contains(v.data.Codes(), "sh600519") {
		t.Fatal(v.status(), v.data.Codes())
	}
}

func TestRemovingACodeKeptHereAsks(t *testing.T) {
	v := deletedElsewhere(t)
	v.click("也删掉")
	if !v.edit.asking.Peek() || !slices.Contains(v.data.Codes(), "sh600519") {
		t.Fatal("removed unasked")
	}
	v.edit.confirm()
	v.edit.asking.Set(false)
	v.draw()
	if slices.Contains(v.data.Codes(), "sh600519") || len(v.status().Kept) != 0 || v.keptCode("sh600519") {
		t.Fatal(v.status(), v.data.Codes())
	}
	v.lacks("已在另一台电脑删除")
}

func TestReviewsAreSaidToStayWhereTheyAreAskedAfter(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.showReviews()
	for range 50 {
		if v.reviews.loaded.Peek() {
			break
		}
		v.posting()
	}
	v.tt.Advance(time.Second)
	v.shows("这台电脑还没有复盘", "复盘笔记不会同步，只存在写它的那台电脑上。把那边的复盘文件夹复制过来就能看到。")
	v.tt.Click("查看复制方法")
	v.tt.Advance(time.Second)
	v.shows(v.reviews.root)
	v.esc()
	v.tt.Click("review-first")
	v.told(func() {})
	v.tt.Advance(time.Second)
	v.shows("复盘笔记不会同步。登录并开启自选同步后也一样，Probelet 不会上传复盘。", look.Look{}.ReviewWords().NoticeApps)
}

func TestTurningBackOnConfirmsByThePreview(t *testing.T) {
	v := turnedOnAndSeen(t)
	v.syncReplacing()
	v.persist()
	v.draw()
	if v.status().Mode != syncer.Confirm {
		t.Fatal(v.status())
	}
	v.settings()
	v.switchSync(true)
	v.draw()
	v.shows("合并两边的自选？", "这次是重新开始：之前删掉的自选可能会回来。")
	v.click("合并并同步")
	v.is(syncer.On, "")
}

func TestTurningOffSaysWhatIsStillOnItsWay(t *testing.T) {
	v := turnedOnAndSeen(t)
	v.settings()
	release := v.cloud.stall()
	v.data.Stocks = append(v.data.Stocks, "sz000002")
	v.persist()
	v.clock = v.clock.Add(time.Minute)
	v.fire()
	if v.sync.cancel == nil {
		t.Fatal("nothing on its way", v.cloud.asked)
	}
	v.switchSync(false)
	v.tt.Advance(time.Second)
	v.shows(look.Look{}.Underway())
	release()
	v.draw()
	v.is(syncer.Off, "")
}

// A preview or a deletion taken away leaves a word of why.
func TestWhatIsWithdrawnIsNotSilent(t *testing.T) {
	t.Run("preview", func(t *testing.T) {
		c := newSynced(t)
		c.signedIn(true)
		v := see(c)
		v.stored()
		v.startSyncFlow(false)
		v.draw()
		v.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: http.StatusForbidden})
		v.data.Stocks = append(v.data.Stocks, "sz000002")
		v.persist()
		v.draw()
		if v.dialog() != noSyncDialog || v.screen.problem.Peek() == nil {
			t.Fatal(v.dialog(), v.status())
		}
		v.settings()
		v.shows("需要重新同意同步，登录不受影响")
	})
	t.Run("deletion out of time", func(t *testing.T) {
		v := deletionOpen(t)
		v.clock = v.clock.Add(6 * time.Minute)
		v.run()
		v.tt.Advance(time.Second)
		v.shows("还没有删除，可以再试一次。")
	})
	t.Run("another account", func(t *testing.T) {
		v := deletionOpen(t)
		v.turn += 100
		v.answered(account.Status{State: account.SignedIn, Account: "someone-else", Turn: v.turn, Grant: "other", Sync: true, Renewed: time.Now()})
		v.draw()
		if v.dialog() == deleteDialog || v.screen.deleting || v.sync.engine.Status().Delete != nil {
			t.Fatal(v.dialog())
		}
	})
}

// A new install is told what will be, not that its lists are sent.
func TestANewInstallIsToldSo(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.data.Data = store.Open(t.TempDir()).Data.Clone()
	v.closeDetail()
	v.saved.Set(v.data.Clone())
	if !v.data.Untouched() {
		t.Skip("a new store is not untouched")
	}
	v.switchSync(true)
	v.tt.Advance(time.Second)
	v.shows("开启后，在这台电脑上改过的自选会保存到你的账号。")
}
