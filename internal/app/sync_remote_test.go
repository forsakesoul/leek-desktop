package app

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"leek-desktop/internal/look"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

// The yes to removing a kept code writes nothing once what it was asked of is
// gone, as after a veiling.
func TestTheQuestionOfAKeptCodeGoesWithWhatItWasAskedOf(t *testing.T) {
	v := deletedElsewhere(t)
	v.click("也删掉")
	if !v.edit.asking.Peek() {
		t.Fatal("not asked")
	}
	yes := v.edit.confirm
	v.toggleLook()
	v.draw()
	v.toggleLook()
	v.draw()
	if v.edit.asking.Peek() {
		t.Error("still asked")
	}
	yes()
	v.draw()
	if _, held := v.data.Holdings["sh600519"]; !held || !slices.Contains(v.data.Codes(), "sh600519") {
		t.Fatal("removed: ", v.data.Codes())
	}
}

func TestTheListFetchedIsNoLongerSaidOnceDeletedElsewhere(t *testing.T) {
	v := see(bare(t))
	v.startSyncFlow(true)
	v.draw()
	v.shows("已取回 1 只自选")
	v.cloud.srv.Delete(syncMark)
	v.read()
	v.draw()
	v.is(syncer.Deleted, "")
	v.lacks("已取回 1 只自选", "知道了")
}

func TestWhatWasSaidIsGoneOnceACheckFindsTheListDeleted(t *testing.T) {
	v := deletionOpen(t)
	v.cloud.srv.Next(http.MethodDelete, syncfake.Fault{Drop: true})
	v.click("删除云端自选")
	v.esc()
	if v.status().Why != syncer.Unsure {
		t.Fatal(v.status())
	}
	v.complain(look.Look.PreviewLost)
	v.draw()
	v.shows(look.Look{}.PreviewLost())
	// Asked of the driver: the button clears what is said by itself.
	if err := v.verifySync(); err != nil {
		t.Fatal(err)
	}
	v.pass(2 * time.Minute)
	v.draw()
	v.is(syncer.Deleted, "")
	v.lacks(look.Look{}.PreviewLost())
}

// What came of a fetch is what came then: a fund added later is not it.
func TestEmptyGroupsFetchedAreSaidAsSuch(t *testing.T) {
	c := bare(t)
	c.elsewhere(func(l *watch.List) { l.Stocks, l.Top, l.Groups = nil, nil, []watch.Group{{Name: "空组"}} })
	v := see(c)
	v.startSyncFlow(true)
	v.draw()
	v.is(syncer.On, "")
	v.data.Stocks = append(v.data.Stocks, "sz000002")
	v.persist()
	v.saved.Set(v.data.Clone())
	v.draw()
	v.lacks("已取回 1 只自选")
	v.shows("已取回基金分组，里面还没有基金")
}
