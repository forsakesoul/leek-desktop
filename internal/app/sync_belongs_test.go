package app

import (
	"net/http"
	"testing"

	"leek-desktop/internal/account"
	"leek-desktop/internal/look"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
)

func (v *seen) another() {
	v.turn += 100
	v.answered(account.Status{State: account.SignedIn, Account: "someone-else", Turn: v.turn, Grant: "other", Sync: true})
}

// Whatever ends a sign-in, a consent or the data takes with it all that was
// left on the screen, and what was made for it no longer acts.
func TestNothingOfTheSyncOutlivesWhatItWasFor(t *testing.T) {
	signedIn := func(t *testing.T) *seen {
		c := newSynced(t)
		c.signedIn(true)
		return see(c)
	}
	events := map[string]func(v *seen){
		"signed out":         func(v *seen) { v.signOut(); v.signInAnswers() },
		"another account":    func(v *seen) { v.another() },
		"signed in again":    func(v *seen) { v.signedIn(true) },
		"data replaced":      func(v *seen) { v.syncReplacing() },
		"declined":           func(v *seen) { v.decline() },
		"turned off":         func(v *seen) { v.switchSync(false) },
		"a deletion refused": func(v *seen) { _ = v.refuseSync(v.sync.view.Peek().Ask) },
		"veiled":             func(v *seen) { v.toggleLook() },
		"the window closed":  func(v *seen) { v.syncWindowClosed() },
	}
	for name, event := range events {
		t.Run(name, func(t *testing.T) {
			v := signedIn(t)
			y := &v.screen
			fetch := false
			v.complain(look.Look.PreviewLost)
			old := &syncNotice{from: v.syncOrigin(), text: look.Look.PreviewLost, retry: &fetch}
			y.problem.Set(old)
			y.note.Set(look.Look.Underway)
			y.deleteFail.Set(deleteFailure{syncer.ErrNotSaved, 1})
			y.fetched.Set(fetchedNotice{true, 3})
			y.howTo.Set(true)
			y.intro, y.taking, y.collapsed, y.login = true, true, 7, 99
			y.leave = leaveWait{action: 99, account: syncMark}
			acted := false
			button := v.owned(func() { acted = true })

			event(v)
			v.run()

			if y.problem.Peek() != nil || y.deleteFail.Peek().err != nil || y.fetched.Peek().shown ||
				y.howTo.Peek() || y.intro || y.taking || y.collapsed != 0 {
				t.Errorf("left: %+v %v %v %v %v %v", y.problem.Peek(), y.deleteFail.Peek(), y.fetched.Peek(), y.howTo.Peek(), y.intro, y.collapsed)
			}
			// Turning off says a word of its own in place of the old one, and a
			// new sign-in is what a deletion waits for.
			if name != "turned off" && y.note.Peek() != nil {
				t.Error("the note is left")
			}
			if name != "another account" && name != "signed in again" && (y.leave.action != 0 || y.login != 0) {
				t.Error("still waiting", y.leave, y.login)
			}
			button()
			before := v.cloud.requests()
			v.retrySync(old)
			v.run()
			if acted || v.cloud.requests() != before || v.puts() != 0 || v.status().Mode == syncer.On || v.sync.wish != nil {
				t.Error("the old button acted", acted, v.cloud.asked, v.status())
			}
		})
	}
}

func TestARetryIsOfTheSameSignInAndData(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	fetch := false
	old := &syncNotice{from: v.syncOrigin(), text: look.Look.PreviewLost, retry: &fetch}
	v.another()
	v.retrySync(old)
	v.run()
	if v.cloud.requests() != 0 || v.sync.wish != nil || v.status().Mode == syncer.On {
		t.Fatal(v.cloud.asked, v.status())
	}
	// That of now does go.
	v.retrySync(&syncNotice{from: v.syncOrigin(), text: look.Look.PreviewLost, retry: &fetch})
	v.run()
	if v.cloud.requests() == 0 {
		t.Fatal("not tried")
	}
}

// The reason stands as it was when it came about.
func TestAReasonIsKeptAsItCame(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: http.StatusInternalServerError})
	v.startSyncFlow(false)
	v.draw()
	p := v.screen.problem.Peek()
	if p == nil {
		t.Fatal(v.status())
	}
	was := p.text(look.Look{})
	v.clock = v.clock.Add(syncSettled)
	v.answered(account.Status{State: account.SignedOut})
	if now := p.text(look.Look{}); now != was || was == "" {
		t.Fatalf("%q then %q", was, now)
	}
}

// Each thing asked for that was not done is said.
func TestNoActionFailsInSilence(t *testing.T) {
	const unsaved = "没能存进本机。请检查磁盘空间和文件夹权限"
	t.Run("declined", func(t *testing.T) {
		c := newSynced(t)
		c.signedIn(true)
		v := see(c)
		v.switchSync(true)
		v.draw()
		// The engine has no one to decline for, and is yet to be shown so.
		v.sync.engine.SignOut()
		v.click("先不同步")
		v.shows("现在还不能操作，请稍后再试")
	})
	t.Run("a large deletion approved of nothing", func(t *testing.T) {
		v := asked(t)
		v.sync.engine.Withdraw()
		_ = v.sync.engine.Approve(v.clock)
		v.answerDeletion(v.sync.view.Peek().Ask, true)
		v.draw()
		v.shows("现在还不能操作，请稍后再试")
	})
	t.Run("turned off", func(t *testing.T) {
		v := turnedOnAndSeen(t)
		v.settings()
		v.unwritable()
		v.switchSync(false)
		v.draw()
		v.edit.settings.Set(false)
		v.draw()
		v.shows(look.Look{}.DisableUnsaved())
	})
	t.Run("kept", func(t *testing.T) {
		v := deletedElsewhere(t)
		v.unwritable()
		v.click("留着")
		v.shows(unsaved)
	})
}

func TestLackingLeaveTheSwitchRowAsksForItAgain(t *testing.T) {
	t.Run("on", func(t *testing.T) {
		v := turnedOnAndSeen(t)
		st := v.account.view.Peek().Status
		st.Sync = false
		v.answered(st)
		v.settings()
		if v.status().Mode != syncer.On {
			t.Fatal(v.status())
		}
		v.click("重新同意")
		if v.dialog() != waitDialog {
			t.Fatal(v.dialog(), v.tt.Texts())
		}
	})
	t.Run("never agreed to", func(t *testing.T) {
		c := newSynced(t)
		c.signedIn(false)
		v := see(c)
		v.settings()
		v.click("重新同意")
		if v.dialog() != introDialog || v.sync.wish != nil || v.cloud.requests() != 0 {
			t.Fatal(v.dialog(), v.cloud.asked)
		}
	})
}

// Every change of how the sync stands, against all there is to leave behind.
func TestWhatEachChangeOfModeLeaves(t *testing.T) {
	modes := []syncer.Mode{syncer.Unasked, syncer.Declined, syncer.On, syncer.Off, syncer.Confirm, syncer.Deleted}
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	y := &v.screen
	fetch := false
	for _, was := range modes {
		for _, now := range modes {
			gone := was != now && (was == syncer.On || now == syncer.Deleted)
			y.mode = was
			y.problem.Set(&syncNotice{from: v.syncOrigin(), text: look.Look.PreviewLost, retry: &fetch})
			y.note.Set(look.Look.Underway)
			y.fetched.Set(fetchedNotice{true, 3})
			y.howTo.Set(true)
			y.intro, y.taking, y.collapsed = true, true, 7
			y.leave, y.login = leaveWait{action: 99, account: syncMark}, 99
			y.flow, y.flowFrom = true, v.syncOrigin()
			y.deleting = true
			acted := false
			button := v.owned(func() { acted = true })
			v.ask(look.Look.PreviewLost, func() { acted = true })
			v.bindQuestion()
			yes := v.edit.confirm

			v.followMode(now)
			button()
			yes()

			kept := y.problem.Peek() != nil && y.note.Peek() != nil && y.fetched.Peek().shown && y.howTo.Peek() &&
				y.intro && y.taking && y.collapsed == 7 && v.edit.asking.Peek() && acted
			cleared := y.problem.Peek() == nil && y.note.Peek() == nil && !y.fetched.Peek().shown && !y.howTo.Peek() &&
				!y.intro && !y.taking && y.collapsed == 0 && !v.edit.asking.Peek() && !acted
			if gone && !cleared || !gone && !kept {
				t.Errorf("%q to %q: kept %v, cleared %v", was, now, kept, cleared)
			}
			// A yes being carried out stands, and what waits for leave too but for a
			// list that is gone. The dialog of a deletion has its own end.
			if !y.flow || y.flowFrom.epoch != y.owner.Peek().epoch || !y.deleting || y.login != 99 ||
				(y.leave.action == 0) != (gone && now == syncer.Deleted) {
				t.Errorf("%q to %q: %v %+v %v %v %+v", was, now, y.flow, y.flowFrom, y.deleting, y.login, y.leave)
			}
		}
	}
	// A question of the user's own stays.
	y.mode = syncer.On
	v.ask(look.Look.PreviewLost, func() {})
	v.followMode(syncer.Deleted)
	if !v.edit.asking.Peek() {
		t.Error("the user's own question went")
	}
}
