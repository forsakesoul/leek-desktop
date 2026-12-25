// Updating from the releases: what is shown of it, and what drives mygo.Updater.
// Nothing here opens a window or tells of anything by itself.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/egoist/mygo"

	"leek-desktop/internal/look"
	"leek-desktop/internal/updates"
)

const (
	updateFile   = "update.json"
	confirmAfter = 5 * time.Second // a start that lasts this long went well
	releasesPage = "https://github.com/forsakesoul/leek-desktop/releases"
)

// found is a newer version, and how to install it.
type found struct {
	version string
	install func(ctx context.Context, progress func(downloaded, total int64)) error
}

// updateView is what the settings, the menu and the sidebar show.
type updateView struct {
	State   updates.State
	Version string // found, installed or undone
	Percent int    // downloaded
}

type updating struct {
	// find asks for a newer version, nil for none. With no find set, as in
	// tests and the smoke build, nothing is ever asked.
	find     func(context.Context) (*found, error)
	relaunch func()
	place    updates.Place
	record   updates.Record
	next     *found // what Download installs
	before   updates.State
	checking bool
	manual   bool // the user waits for the check under way
	install  bool // and for what it finds to be installed
	started  time.Time
}

func findUpdate(ctx context.Context) (*found, error) {
	up, err := mygo.Updater.Check(ctx)
	if errors.Is(err, mygo.ErrUpdatesDisabled) {
		return nil, nil
	}
	if up == nil || err != nil {
		return nil, err
	}
	return &found{up.Version, up.Install}, nil
}

// updateFinder is taken away by the smoke build: no trial run asks the feed.
var updateFinder = findUpdate

// startUpdates takes in what became of the last update and begins to look for
// the next one.
func (a *app) startUpdates() {
	if updateFinder == nil {
		return
	}
	a.updating.find = updateFinder
	a.updating.relaunch = func() { mygo.App.Relaunch(os.Args[1:]...) }
	exe, err := os.Executable()
	if err != nil {
		log.Print(err)
	}
	a.updating.started = time.Now()
	a.resumeUpdates(updates.Where(exe, updates.Writable), mygo.App.Version(), mygo.Updater.RolledBack())
	// A window confirms a start too; with only the icon up, nothing else does.
	time.AfterFunc(confirmAfter, func() { a.onMain(mygo.Updater.ConfirmStart) })
	time.AfterFunc(updates.Delay, func() { a.onMain(func() { a.checkDue(time.Now()) }) })
}

func (a *app) resumeUpdates(place updates.Place, running, rolledBack string) {
	u := &a.updating
	u.place = place
	a.data.ReadCache(updateFile, &u.record)
	v := updateView{State: updates.AtStart(place, updates.Outcome(u.record, running, rolledBack))}
	switch v.State {
	case updates.Undone:
		v.Version = rolledBack
	case updates.UpdateFailed:
		v.Version = u.record.Installing
	}
	u.record.Installing = ""
	a.keepRecord()
	a.upd.Set(v)
}

func (a *app) keepRecord() {
	if err := a.data.WriteCache(updateFile, a.updating.record); err != nil {
		log.Print(err)
	}
}

func (a *app) setUpdate(v updateView) {
	a.upd.Set(v)
	a.wake()
}

// checkDue checks in the background, once a day.
func (a *app) checkDue(now time.Time) {
	u := &a.updating
	s := a.upd.Peek().State
	if u.find == nil || u.place != updates.Fine || s == updates.Downloading || s == updates.Ready ||
		now.Sub(u.started) < updates.Delay || !updates.Due(u.record, a.data.NoUpdateCheck, now) {
		return
	}
	a.checkUpdate(false)
}

// checkUpdate asks for a newer version. One the user did not ask for says
// nothing unless there is one.
func (a *app) checkUpdate(manual bool) {
	u := &a.updating
	v := a.upd.Peek()
	if u.find == nil || v.State == updates.Downloading || v.State == updates.Ready {
		return
	}
	if manual {
		if !u.manual {
			u.before = v.State
		}
		u.manual = true
		v.State = updates.Checking
		a.setUpdate(v)
	}
	if u.checking {
		return
	}
	u.checking = true
	find := u.find
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updates.Timeout)
		defer cancel()
		next, err := find(ctx)
		a.onMain(func() { a.answered(next, err) })
	}()
}

// answered takes in the answer of a check.
func (a *app) answered(next *found, err error) {
	u := &a.updating
	manual := u.manual
	install := u.install
	u.checking, u.manual, u.install = false, false, false
	v := a.upd.Peek()
	was := v.State
	if manual {
		was = u.before
	}
	version := ""
	switch {
	case err != nil:
		log.Print("update: ", err)
		u.record.Failed = time.Now()
	default:
		u.record.Checked = time.Now()
		u.next = next // none: what was found before has been taken back
		if next != nil {
			version = next.version
			v.Version = version
		}
	}
	a.keepRecord()
	if was == updates.Downloading || was == updates.Ready {
		return // overtaken by what was done meanwhile
	}
	v.State = updates.AfterCheck(was, version, err, manual)
	a.setUpdate(v)
	if install && v.State == updates.Available {
		a.download()
	}
}

// download installs what was found. The app goes on as it is until restarted.
func (a *app) download() {
	u := &a.updating
	next := u.next
	if next == nil { // it has failed: what there is may have changed since
		u.install = true
		a.checkUpdate(true)
		return
	}
	v := updateView{State: updates.Downloading, Version: next.version}
	if a.upd.Peek().State == updates.Downloading {
		return
	}
	a.setUpdate(v)
	go func() {
		last := 0
		err := next.install(context.Background(), func(done, total int64) {
			// It starts over if a delta fails and the whole is fetched.
			if total <= 0 {
				return
			}
			if p := int(done * 100 / total); p != last {
				last = p
				a.onMain(func() {
					if a.upd.Peek().State == updates.Downloading {
						a.setUpdate(updateView{updates.Downloading, next.version, p})
					}
				})
			}
		})
		a.onMain(func() { a.installed(next.version, err) })
	}()
}

func (a *app) installed(version string, err error) {
	v := updateView{State: updates.Ready, Version: version}
	if err != nil {
		log.Print("update: ", err)
		v.State = updates.UpdateFailed
		a.updating.next = nil
	} else {
		a.updating.record.Installing = version
		a.keepRecord()
	}
	a.setUpdate(v)
}

// busy reports whether a dialog holds something that a restart would lose.
func (a *app) busy() bool {
	e := &a.edit
	return a.picking || e.asking.Peek() || e.naming.Peek() || e.holding.Peek() || e.ruling.Peek() || e.importing.Peek()
}

// restart starts the version installed, unless something is being filled in or
// is not on disk, which is shown instead.
func (a *app) restart() {
	if a.upd.Peek().State != updates.Ready || a.updating.relaunch == nil {
		return
	}
	var note say
	switch {
	case a.busy():
		note = func(l look.Look) string { return l.FinishFirst() }
	case a.edit.settings.Peek() && a.unapplied():
		note = func(l look.Look) string { return l.DoneFirst() }
	}
	if note == nil && !a.flush() {
		note = a.problem.Peek() // the settings cover the banner
	}
	if note != nil {
		a.edit.updateNote.Set(note)
		a.open()
		a.wake()
		return
	}
	a.updating.relaunch()
}

// updateAction is the one thing to do from the menu or the sidebar: its label,
// and nil while there is nothing to press. No label, no line.
func (a *app) updateAction(l look.Look) (string, func()) {
	v := a.upd.Peek()
	label := l.UpdateLine(v.State, v.Version)
	if label == "" {
		return "", nil
	}
	switch v.State {
	case updates.Available, updates.UpdateFailed:
		return label, a.download
	case updates.Ready:
		return label, a.restart
	case updates.Undone:
		return label, func() { a.open(); a.openSettings(); a.wake() }
	}
	return label, nil
}

// updateLink is the page to open from the settings, and what to call it: the
// notes of the version found, or where to download by hand. Veiled there is
// none, as the address and the page say what the app is.
func updateLink(l look.Look, v updateView) (label, url string) {
	if l.Veiled {
		return "", ""
	}
	switch v.State {
	case updates.Available:
		return l.ReleaseNotes(), releasesPage + "/tag/v" + v.Version
	case updates.CheckFailed, updates.UpdateFailed, updates.NoAccess:
		return l.DownloadPage(), releasesPage + "/latest"
	}
	return "", ""
}
