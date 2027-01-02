package app

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

// unsureInBrowser is an app signed in by way of the browser that cannot tell
// whether its account's list was deleted.
func unsureInBrowser(t *testing.T) *synced {
	t.Helper()
	c := turnedOn(t)
	if err := c.askSyncDelete(); err != nil {
		t.Fatal(err)
	}
	c.run()
	return unsureOf(t, c)
}

// While a yes waits for another request, that request may find the leave gone:
// nothing more is asked then, and the next yes signs in anew.
func TestLeaveLostWhileAWishWaits(t *testing.T) {
	status := func(code int) func(c *synced) {
		return func(c *synced) { c.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: code}) }
	}
	results := map[string]struct {
		come       func(c *synced)
		lost, kept bool // the leave is gone, or the wish goes on
	}{
		"403":           {status(403), true, false},
		"without leave": {func(c *synced) { c.signInChanges(func(st *account.Status) { st.Sync = false }) }, true, false},
		"another grant": {func(c *synced) { c.signInChanges(func(st *account.Status) { st.Grant = "grant-other" }) }, false, false},
		"500":           {status(500), false, true},
		"success":       {func(*synced) {}, false, true},
	}
	for name, x := range results {
		for _, stage := range []string{"a check on the way", "a check queued", "a preview given up on the way"} {
			for _, fetch := range []bool{false, true} {
				label := name + ", " + stage
				if fetch {
					label += ", fetching"
				}
				var c *synced
				release := func() {}
				if stage == "a preview given up on the way" {
					c = signedInToSync(t)
					c.elsewhere(func(l *watch.List) { l.Stocks = []string{"sh600000"} })
					if err := c.beginSync(false); err != nil {
						t.Fatal(label, err)
					}
					release = c.send()
					c.abandonSync()
				} else {
					c = unsureInBrowser(t)
					if err := c.verifySync(); err != nil {
						t.Fatal(label, err)
					}
					if stage == "a check on the way" {
						release = c.send()
					}
				}
				before := c.cloud.requests()
				if stage == "a check queued" && name == "403" {
					before++ // the check itself
				}
				if err := c.beginSync(fetch); err != nil {
					t.Fatal(label, err)
				}
				x.come(c)
				release()
				c.run()
				v := c.sync.view.Peek()
				switch {
				case x.lost:
					if c.sync.wish != nil || v.Status.Mode == syncer.On || !v.NeedsLeave || v.Step != syncIdle ||
						c.cloud.requests() != before {
						t.Errorf("%s: %+v %v, %d before", label, v, c.cloud.asked, before)
						continue
					}
					if err := c.beginSync(false); err != nil {
						t.Fatal(label, err)
					}
					if !c.account.view.Peek().Waiting {
						t.Error(label, "not signed in again")
						continue
					}
					c.signInAnswers()
					if v := c.sync.view.Peek(); v.NeedsLeave || v.Status.Preview == nil && v.Status.Mode != syncer.On || v.Err != nil {
						t.Errorf("%s, signed in anew: %+v %v", label, v, c.cloud.asked)
					}
				case x.kept:
					c.pass(2 * time.Minute)
					// With leave still there the wish is served: a fetched list
					// may be taken as it comes.
					if v := c.sync.view.Peek(); c.sync.wish != nil || v.Status.Preview == nil && v.Status.Mode != syncer.On ||
						v.NeedsLeave || v.Err != nil {
						t.Errorf("%s: %+v %v", label, v, c.cloud.asked)
					}
				default:
					if c.sync.wish != nil || v.Status.Mode == syncer.On || v.Status.Preview != nil {
						t.Errorf("%s: %+v %v", label, v, c.cloud.asked)
					}
				}
			}
		}
	}
}

// emptyGroup is a computer with nothing of its own, whose account has a group
// and no code.
func emptyGroup(t *testing.T) *synced {
	t.Helper()
	c := newSynced(t)
	c.data.Stocks, c.data.FundGroups, c.data.MenuBar = []string{}, []store.Group{}, ""
	c.write()
	c.elsewhere(func(l *watch.List) { l.Groups = []watch.Group{{Name: "甲", Codes: []string{}}} })
	c.signedIn(true)
	c.run()
	return c
}

func TestWhatIsShownOfAFetchNotTakenIsTheEnginesError(t *testing.T) {
	for name, x := range map[string]struct {
		come func(c *synced)
		err  error
	}{
		"an empty group not saved": {func(c *synced) { c.unwritable() }, syncer.ErrNotSaved},
		"the data damaged":         {func(c *synced) { c.data.Broken = store.ErrDamaged }, syncer.ErrNotNow},
	} {
		c := emptyGroup(t)
		if err := c.beginSync(true); err != nil {
			t.Fatal(name, err)
		}
		x.come(c)
		c.run()
		v := c.sync.view.Peek()
		if v.Status.Mode == syncer.On || !errors.Is(v.Err, x.err) || v.Status.TakeFailed != v.Err {
			t.Errorf("%s: %+v", name, v)
		}
		// The next yes does not show it.
		c.data.Broken = nil
		if err := c.beginSync(true); err != nil {
			t.Fatal(name, err)
		}
		if err := c.sync.view.Peek().Err; err != nil {
			t.Error(name, "kept", err)
		}
	}

	// Busy is no failure: it is taken once the app is ready.
	c := emptyGroup(t)
	if err := c.beginSync(true); err != nil {
		t.Fatal(err)
	}
	c.picking = true
	c.run()
	if v := c.sync.view.Peek(); v.Err != nil || v.Status.Mode != syncer.On {
		t.Fatalf("%+v", v)
	}
	c.picking = false
	c.read()
	if v := c.sync.view.Peek(); v.Err != nil || len(c.data.FundGroups) != 1 {
		t.Fatalf("%+v %v", v, names(c.data.Data))
	}
}

// An error of one preview is not shown over another.
func TestAnErrorIsOfWhatWasShown(t *testing.T) {
	c := newSynced(t)
	c.signedIn(true)
	if err := c.beginSync(false); err != nil {
		t.Fatal(err)
	}
	c.unwritable()
	c.run()
	if c.sync.view.Peek().Err == nil {
		t.Fatal("no error")
	}
	if err := c.syncAsk((*syncer.Engine).Preview); err != nil {
		t.Fatal(err)
	}
	if err := c.sync.view.Peek().Err; err != nil {
		t.Fatal("kept", err)
	}
}
