package app

import (
	"os"
	"testing"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncer"
)

// writable undoes unwritable.
func (v *seen) writable() {
	v.t.Helper()
	if err := os.Chmod(v.data.Dir(), 0o700); err != nil {
		v.t.Fatal(err)
	}
}

// The failure of one account's yes is not there to be given again by another.
func TestTheFailureOfOneAccountIsNotRetriedByAnother(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	v := see(c)
	v.settings()
	v.switchSync(true)
	v.draw()
	v.unwritable()
	v.click("开启同步")
	v.shows("重试", "没能存进本机，所以同步没有开启。请检查磁盘空间和文件夹权限")
	v.writable()

	v.answered(account.Status{State: account.SignedOut})
	v.draw()
	v.turn += 100
	// As signed in from the account card, which has it said what syncing does.
	v.screen.login = v.account.last + 1
	v.answered(account.Status{State: account.SignedIn, Account: "someone-else", Turn: v.turn, Grant: "other", Sync: true})
	v.draw()
	if v.dialog() != introDialog {
		t.Fatal(v.dialog(), v.status())
	}
	v.esc()
	v.lacks("重试", "没能存进本机，所以同步没有开启。请检查磁盘空间和文件夹权限")
	if v.status().Mode == syncer.On || v.puts() != 0 {
		t.Fatal(v.status(), v.cloud.asked)
	}
}

func TestADeletionNotRecordedSaysSoWhereItWasConfirmed(t *testing.T) {
	const why = "没能存进本机，所以还没有删除。请检查磁盘空间和文件夹权限，再点一次"
	v := deletionOpen(t)
	v.unwritable()
	v.click("删除云端自选")
	v.shows("删除云端自选？", why)
	v.esc()
	v.writable()
	v.click("删除…")
	v.lacks(why)
	v.unwritable()
	v.click("删除云端自选")
	v.shows(why)
	v.writable()
	v.click("删除云端自选")
	v.lacks(why)
	v.is(syncer.Deleted, "")
}

func TestARefusalNotRecordedWarnsAboveTheList(t *testing.T) {
	v := asked(t)
	v.unwritable()
	v.click("关闭同步")
	if v.edit.settings.Peek() {
		t.Fatal("the settings are open")
	}
	v.shows("没能存进本机，重启应用后同步可能仍是开着的。请检查磁盘空间和文件夹权限")
}

// A list asked for and not taken is to be confirmed by hand, with why.
func TestAListNotTakenSaysWhyBesideTheConfirmation(t *testing.T) {
	c := bare(t)
	v := see(c)
	v.startSyncFlow(true)
	v.unwritable()
	v.draw()
	v.shows("没能存进本机，所以同步没有开启。请检查磁盘空间和文件夹权限", "合并并同步")
	if v.dialog() != previewDialog || v.status().Mode == syncer.On {
		t.Fatal(v.dialog(), v.status())
	}
}
