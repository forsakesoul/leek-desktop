package app

import (
	"os"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/syncer"
	"leek-desktop/internal/syncfake"
)

// Each request that a 403 may come for, sent and waiting.
var refusedSources = map[string]struct {
	from   func(t *testing.T) *synced
	send   func(c *synced) (release func())
	writes bool // its refusal is something to write
}{
	"a read":    {turnedOn, sendRead, true},
	"an upload": {turnedOn, sendUpload, true},
	"a preview": {turnedOff, sendPreview, false},
	"a check": {unsureInBrowser, func(c *synced) func() {
		if err := c.verifySync(); err != nil {
			c.t.Fatal(err)
		}
		return c.send()
	}, false},
	"a read before deleting": {turnedOn, sendDeletionRead, true},
	"a deletion": {turnedOn, func(c *synced) func() {
		if err := c.askSyncDelete(); err != nil {
			c.t.Fatal(err)
		}
		c.run()
		if err := c.confirmSyncDelete(c.sync.view.Peek().Delete); err != nil {
			c.t.Fatal(err)
		}
		return c.send()
	}, true},
}

// refused has source's request answered 403, with the disk as told: "good",
// "bad" for nothing written from before the answer on, or "mended" for bad and
// then good again.
func refused(t *testing.T, source, disk string) (c *synced, sent int) {
	t.Helper()
	x := refusedSources[source]
	c = x.from(t)
	release := x.send(c)
	if disk != "good" {
		c.unwritable()
	}
	c.cloud.srv.Next(c.lastMethod(), syncfake.Fault{Status: 403})
	release()
	c.run()
	if disk == "mended" {
		if err := os.Chmod(c.data.Dir(), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return c, c.cloud.requests()
}

func TestARefusalStandsThoughItCouldNotBeWritten(t *testing.T) {
	does := map[string]func(c *synced) error{
		"turning on": func(c *synced) error { return c.beginSync(false) },
		"fetching":   func(c *synced) error { return c.beginSync(true) },
		"deleting":   func(c *synced) error { return c.askSyncDelete() },
		"checking":   func(c *synced) error { return c.verifySync() },
		"nothing":    func(c *synced) error { return nil },
	}
	for source, x := range refusedSources {
		for _, disk := range []string{"good", "bad", "mended"} {
			for what, do := range does {
				label := source + ", " + disk + ", " + what
				c, n := refused(t, source, disk)
				v := c.sync.view.Peek()
				if !v.NeedsLeave || v.Status.Failed != syncer.Unpermitted {
					t.Errorf("%s: not told: %+v", label, v)
					continue
				}
				if disk == "bad" && x.writes && v.Status.Why != syncer.NotSaved {
					t.Errorf("%s: that nothing is saved is hidden: %+v", label, v.Status)
				}
				err := do(c)
				if (what == "deleting" || what == "checking") && err != errSyncLeave {
					t.Error(label, "asked without leave:", err)
				}
				c.run()
				c.pass(time.Hour)
				if c.cloud.requests() != n {
					t.Errorf("%s: asked again: %v, %d before", label, c.cloud.asked, n)
					continue
				}
				if disk == "bad" {
					if err := os.Chmod(c.data.Dir(), 0o700); err != nil {
						t.Fatal(err)
					}
					// Written at last, with nothing asked for it.
					c.pass(2 * time.Minute)
					if c.cloud.requests() != n && c.account.running == 0 && c.sync.wish == nil {
						t.Errorf("%s: asked once written: %v", label, c.cloud.asked)
						continue
					}
				}
				if !c.account.view.Peek().Waiting {
					c.signInToSync()
				}
				c.signInAnswers()
				if err := c.beginSync(false); err != nil && c.status().Mode != syncer.On {
					t.Fatal(label, err)
				}
				c.run()
				v = c.sync.view.Peek()
				if v.NeedsLeave || v.Status.Failed != "" || v.Status.Preview == nil && v.Status.Mode != syncer.On {
					t.Errorf("%s, signed in anew: %+v %v", label, v, c.cloud.asked)
				}
			}
		}
	}
}

// A refusal is not carried to another sign-in, written or not.
func TestARefusalStaysWithItsSignIn(t *testing.T) {
	for source := range refusedSources {
		for _, disk := range []string{"good", "bad", "mended"} {
			for name, change := range map[string]func(st *account.Status){
				"another grant":   func(st *account.Status) { st.Grant = "grant-other" },
				"another account": func(st *account.Status) { st.Account, st.Grant = "mark-other", "grant-other" },
			} {
				c, _ := refused(t, source, disk)
				c.cloud.srv.Admit("token", "mark-other")
				c.signInChanges(change)
				c.run()
				if v := c.sync.view.Peek(); v.NeedsLeave || v.Status.Failed == syncer.Unpermitted {
					t.Errorf("%s, %s, %s: %+v", source, disk, name, v)
				}
			}
		}
	}
}
