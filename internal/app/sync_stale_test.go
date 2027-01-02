package app

import (
	"net/http"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
)

// A way to leave a request behind: from brings the app to where it can be sent,
// send has it go out and wait, and leave gives up what it was for.
type leftBehind struct {
	from  func(t *testing.T) *synced
	send  func(c *synced) (release func())
	leave func(c *synced) error
}

func sendPreview(c *synced) func() {
	if err := c.beginSync(false); err != nil {
		c.t.Fatal(err)
	}
	return c.send()
}

func sendDeletionRead(c *synced) func() {
	if err := c.askSyncDelete(); err != nil {
		c.t.Fatal(err)
	}
	return c.send()
}

func sendRead(c *synced) func() {
	c.clock = c.clock.Add(31 * time.Minute)
	c.syncSoon()
	return c.send()
}

func sendUpload(c *synced) func() {
	c.change(func(d *store.Data) error { return d.AddStock("sh600004") })
	c.clock = c.clock.Add(6 * time.Second)
	c.syncSoon()
	return c.send()
}

func leftRequests() map[string]leftBehind {
	decline := func(c *synced) error { return c.declineSync() }
	disable := func(c *synced) error { _, err := c.disableSync(); return err }
	abandon := func(c *synced) error { c.abandonSync(); return nil }
	return map[string]leftBehind{
		"a preview given up":         {neverOn, sendPreview, abandon},
		"a preview, then off":        {turnedOff, sendPreview, disable},
		"a preview, then declined":   {neverOn, sendPreview, decline},
		"a preview, then restored":   {turnedOff, sendPreview, func(c *synced) error { c.syncReplacing(); return nil }},
		"a preview, then a new turn": {turnedOff, sendPreview, func(c *synced) error { c.signInChanges(func(st *account.Status) { st.Turn++ }); return nil }},
		"a deletion called off":      {turnedOn, sendDeletionRead, func(c *synced) error { c.closeSyncDelete(); return nil }},
		"a deletion, then off":       {turnedOn, sendDeletionRead, disable},
		"a read, then off":           {turnedOn, sendRead, disable},
		"an upload, then off":        {turnedOn, sendUpload, disable},
		"a read, then restored":      {turnedOn, sendRead, func(c *synced) error { c.syncReplacing(); return nil }},
	}
}

// What the user does next, while the request left behind is still out.
var nextAsked = map[string]func(c *synced) error{
	"turning on": func(c *synced) error { return c.beginSync(false) },
	"fetching":   func(c *synced) error { return c.beginSync(true) },
	"deleting":   func(c *synced) error { return c.askSyncDelete() },
}

func (c *synced) refuseTheNext() {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		c.cloud.srv.Next(method, syncfake.Fault{Status: 403})
	}
}

// A 403 is of the sign-in: one for a request left behind stops what was asked
// after it, so long as that sign-in is still the one.
func TestAStaleRefusalStopsWhatWasAskedSince(t *testing.T) {
	for name, x := range leftRequests() {
		for next, ask := range nextAsked {
			label := name + ", " + next
			c := x.from(t)
			release := x.send(c)
			if err := x.leave(c); err != nil {
				t.Fatal(label, err)
			}
			// The new turn is told as the request returns.
			if name != "a preview, then a new turn" {
				if err := ask(c); err != nil {
					t.Fatal(label, err)
				}
			}
			n := c.cloud.requests()
			c.cloud.srv.Next(c.lastMethod(), syncfake.Fault{Status: 403})
			release()
			c.run()
			if name == "a preview, then a new turn" {
				// Told by its own return: asked after it instead.
				if err := ask(c); err != nil && err != errSyncLeave {
					t.Fatal(label, err)
				}
				if next == "deleting" {
					c.run()
				} else if c.account.view.Peek().Waiting {
					c.cancelSignIn()
					c.posting()
				}
			}
			v := c.sync.view.Peek()
			if c.cloud.requests() != n || !v.NeedsLeave || v.Status.Preview != nil || v.Status.Delete != nil ||
				v.Status.Asked || c.sync.wish != nil || v.Step != syncIdle {
				t.Errorf("%s: %+v %v, %d before", label, v, c.cloud.asked, n)
				continue
			}
			c.closeSyncDelete()
			c.signInToSync()
			c.signInAnswers()
			again := ask
			if err := again(c); err != nil {
				t.Fatal(label, err)
			}
			c.run()
			v = c.sync.view.Peek()
			d := v.Status.Delete
			if v.NeedsLeave || v.Err != nil || v.Status.Preview == nil && v.Status.Mode != syncer.On &&
				(d == nil || d.Stage != syncer.DeleteShown) {
				t.Errorf("%s, signed in anew: %+v %v", label, v, c.cloud.asked)
			}
		}
	}
}

// With another sign-in, or none, an old 403 says nothing.
func TestARefusalOfAnotherSignInSaysNothing(t *testing.T) {
	changes := map[string]func(c *synced){
		"another grant": func(c *synced) { c.signInChanges(func(st *account.Status) { st.Grant = "grant-other" }) },
		"another account": func(c *synced) {
			c.signInChanges(func(st *account.Status) { st.Account, st.Grant = "mark-other", "grant-other" })
		},
		"signed out": func(c *synced) { c.signOut() },
	}
	for name, x := range leftRequests() {
		for change, make := range changes {
			label := name + ", " + change
			c := x.from(t)
			release := x.send(c)
			if err := x.leave(c); err != nil {
				t.Fatal(label, err)
			}
			make(c)
			c.cloud.srv.Next(c.lastMethod(), syncfake.Fault{Status: 403})
			release()
			c.run()
			if v := c.sync.view.Peek(); v.Status.Failed == syncer.Unpermitted || v.NeedsLeave {
				t.Errorf("%s: %+v %v", label, v, c.cloud.asked)
			}
		}
	}
}

// lastMethod is that of the request now held.
func (c *synced) lastMethod() string {
	c.cloud.mu.Lock()
	defer c.cloud.mu.Unlock()
	return c.cloud.asked[len(c.cloud.asked)-1]
}

// Nor is a check of a deletion sent after one.
func TestAStaleRefusalStopsACheck(t *testing.T) {
	c := unsureInBrowser(t)
	release := sendPreview(c)
	c.abandonSync()
	if err := c.verifySync(); err != nil {
		t.Fatal(err)
	}
	n := c.cloud.requests()
	c.cloud.srv.Next(http.MethodGet, syncfake.Fault{Status: 403})
	release()
	c.run()
	if v := c.sync.view.Peek(); c.cloud.requests() != n || !v.NeedsLeave || v.Status.Asked {
		t.Fatalf("%+v %v", v, c.cloud.asked)
	}
	c.signInToSync()
	c.signInAnswers()
	c.run()
	if v := c.sync.view.Peek(); v.NeedsLeave || v.Status.Why == syncer.Unsure || c.cloud.requests() != n+1 {
		t.Fatalf("%+v %v", v, c.cloud.asked)
	}
}
