package app

import (
	"cmp"
	"log"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
	"leek-desktop/internal/vscode"
)

// Swapped by tests, which have no dialog of the system's.
var askOpen = mygo.Dialog.Open

// undone is what a restore replaced, for as long as it can be put back.
type undone struct {
	lists   store.Data // as before
	after   store.Data // what the restore left, to tell of an edit since
	savedAt time.Time  // of the file restored from
}

// editable is what of the lists the user edits. What goes in the menu bar and
// the names, some given by the app, take no undo away.
func editable(d store.Data) store.Data {
	d = d.Lists()
	d.MenuBar, d.Aliases = "", nil
	return d
}

// expireUndo forgets the undo once the user has edited what it would put back.
func (a *app) expireUndo() {
	if u := a.undo.Peek(); u != nil && !reflect.DeepEqual(u.after, editable(a.data.Data)) {
		a.undo.Set(nil)
	}
}

// replace puts what edit makes of the data in its place: a restore, its undo
// or an import. A copy named after kind is kept, and on an error nothing has
// changed.
func (a *app) replace(kind string, edit func(*store.Data)) error {
	a.syncReplacing()
	added, err := a.data.Replace(kind, edit)
	if err != nil {
		return err
	}
	a.unsaved = false
	a.syncSaved()
	a.problem.Set(nil)
	// Before anything looks at the prices: see Forget.
	a.quotes.Forget(added)
	a.edit.filter.Set("all") // a group's filter is by its place
	a.edit.note.Set(nil)
	clear(a.abbrTried)
	a.closeDetail()
	a.sort.touched = time.Time{} // that was no click on the list
	a.dragged.Set(nil)
	a.saved.Set(a.data.Clone())
	a.expireUndo()
	a.update()
	a.resortAll()
	a.tick()
	a.backfill()
	return nil
}

// exportBackup writes the lists to a file of the user's choosing.
func (a *app) exportBackup() {
	a.edit.backupNote.Set(nil)
	// Nothing is listed of a file that cannot be taken, and that would be
	// written over a good backup.
	if err := a.data.Broken; err != nil {
		a.edit.settings.Set(false)
		a.edit.note.Set(saying(err))
		return
	}
	now := a.now()
	b, err := a.data.Data.Export(now)
	if err != nil {
		a.edit.backupNote.Set(func(l look.Look) string { return l.NotBackedUp(err) })
		return
	}
	options := mygo.SaveDialogOptions{Parent: a.window, DefaultPath: "probelet-config-" + now.Format("20060102") + ".json"}
	// As pickImport: the dialog waits for the main thread.
	a.picking = true
	go func() {
		path, err := askSave(options)
		refused := err == nil && a.protectedSave(path)
		if err == nil && path != "" && !refused {
			err = store.ExportFile(path, b)
		}
		a.onMain(func() {
			a.picking = false
			if refused {
				a.edit.backupNote.Set(look.Look.PathRefused)
			}
			if err != nil {
				log.Print(err)
				a.edit.backupNote.Set(func(l look.Look) string { return l.NotBackedUp(err) })
			}
			a.wake()
		})
	}()
}

// openRestore has a backup picked, and previews it.
func (a *app) openRestore() {
	a.edit.settings.Set(false)
	if err := a.data.Broken; err != nil {
		a.edit.note.Set(saying(err))
		return
	}
	a.pickBackup()
}

func (a *app) pickBackup() {
	options := mygo.OpenDialogOptions{Parent: a.window}
	a.picking = true
	go func() {
		paths, err := askOpen(options)
		refused := len(paths) > 0 && a.protected(paths[0])
		a.onMain(func() {
			a.picking = false
			if err != nil {
				log.Print(err)
			}
			switch {
			case refused:
				a.edit.backup.Set(nil)
				a.edit.restoreNote.Set(look.Look.PathRefused)
				a.edit.restoring.Set(true)
				a.wake()
			case len(paths) > 0:
				a.loadBackup(paths[0])
			}
		})
	}()
}

// loadBackup reads path into a preview. A dialog of the system's may answer
// after the look was veiled; the preview is then of the veiled one.
func (a *app) loadBackup(path string) {
	e := &a.edit
	b, err := vscode.ReadBackup(path)
	if err != nil {
		e.backup.Set(nil)
		e.restoreNote.Set(func(l look.Look) string { return l.BackupError(err) })
	} else {
		e.backup.Set(&b)
		e.restoreNote.Set(nil)
	}
	e.restoring.Set(true)
	a.wake()
}

func (a *app) applyRestore() {
	e := &a.edit
	b := e.backup.Peek()
	if b == nil {
		return
	}
	was := a.data.Data.Lists()
	if err := a.replace("restore", func(d *store.Data) { d.SetLists(b.Data) }); err != nil {
		e.restoreNote.Set(func(l look.Look) string { return l.NotSaved(err) })
		return
	}
	e.restoring.Set(false)
	e.backup.Set(nil)
	e.undoNote.Set(nil)
	a.undo.Set(&undone{was, editable(a.data.Data), b.SavedAt})
}

func (a *app) undoRestore() {
	u := a.undo.Peek()
	if u == nil {
		return
	}
	// Gone first: what is put back is no edit of what the restore left.
	a.undo.Set(nil)
	if err := a.replace("restore", func(d *store.Data) { d.SetLists(u.lists) }); err != nil {
		a.undo.Set(u)
		a.edit.undoNote.Set(func(l look.Look) string { return l.NotSaved(err) })
	}
}

// undoBanner is the line over the window while a restore can be undone.
func (a *app) undoBanner(l look.Look) {
	ui.Dynamic(func() {
		u := a.undo.Get()
		if u == nil {
			return
		}
		ui.Row().Style(across, s.Gap(8), s.Padding(6, 16), s.Background(colorSel)).Children(func() {
			ui.Text(l.Restored(u.savedAt, a.now())).Style(s.Grow(1), s.MinWidth(0))
			ui.Button(l.Undo()).Key("undo-restore").OnClick(a.undoRestore).Style(small)
			ui.Button(l.GotIt()).Key("keep-restore").OnClick(func() { a.undo.Set(nil) }).Style(small)
		})
		ui.Dynamic(func() {
			if n := a.edit.undoNote.Get(); n != nil {
				ui.Text(n(l)).Style(muted, s.Padding(2, 16))
			}
		})
	})
}

// counted is what the preview of a restore sets side by side.
func counted(d store.Data) [4]int {
	rules := 0
	for _, list := range d.Alerts.Rules {
		rules += len(list)
	}
	return [4]int{len(d.Codes()), len(d.FundGroups), len(d.Holdings), rules}
}

// removed is the names of what is listed now and not in after.
func (a *app) removed(l look.Look, after store.Data) []string {
	kept := after.Codes()
	var names []string
	for _, c := range a.data.Codes() {
		if !slices.Contains(kept, c) {
			// A source may answer with no name.
			names = append(names, cmp.Or(quoteOf(a.prices.Peek(), c).Name, c))
		}
	}
	return names
}

func (a *app) restoreDialog(l look.Look) {
	e := &a.edit
	w := l.Words()
	ui.Dialog(e.restoring, func(panel ui.Element) {
		panel.Label(l.RestoreTitle()).Style(s.Width(420), s.Gap(10))
		ui.Text(l.RestoreTitle()).Style(s.FontWeight(s.Semibold))
		ui.Dynamic(func() {
			b := e.backup.Get()
			if n := e.restoreNote.Get(); n != nil {
				ui.Text(n(l))
			}
			if b == nil {
				return
			}
			if at := l.SavedAt(b.SavedAt, a.now()); at != "" {
				ui.Text(at).Style(muted)
			}
			counts := func() {
				line := func(name, now, after string, style s.Attr) {
					ui.Row().Style(s.Padding(3, 0), s.Shrink(0)).Children(func() {
						ui.Text(name).Style(style, s.Grow(1))
						ui.Text(now).Style(style, digits, s.Width(72), s.TextAlign(s.End))
						ui.Text(after).Style(style, digits, s.Width(72), s.TextAlign(s.End))
					})
					divider()
				}
				now, after := l.Compared()
				line("", now, after, muted)
				have, will := counted(a.data.Data), counted(b.Data)
				for i, name := range l.Counted() {
					line(name, strconv.Itoa(have[i]), strconv.Itoa(will[i]), s.Of())
				}
			}
			ui.Column().Style(s.Shrink(0)).Children(counts)
			if gone := l.Removed(a.removed(l, b.Data)); gone != "" {
				ui.Text(gone)
			}
			ui.Text(l.Replaced()).Style(muted)
			ui.Text(l.Unchanged()).Style(muted)
			skipped := l.Skipped(b.Skipped)
			if b.BadRules > 0 {
				skipped = append(skipped, l.BadRules(b.BadRules))
			}
			if len(skipped) > 0 {
				ui.ScrollView().Style(s.MaxHeight(120)).Children(func() {
					for _, line := range skipped {
						ui.Text(line).Style(muted, s.Padding(2, 0))
					}
				})
			}
		})
		ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(l.ChooseFile()).Key("choose-backup").OnClick(a.pickBackup)
			ui.Spacer()
			ui.Button(w.Cancel).OnClick(func() { e.restoring.Set(false) })
			ui.Dynamic(func() {
				ui.Button(l.RestoreNow()).Key("apply-restore").Disabled(e.backup.Get() == nil).OnClick(a.applyRestore)
			})
		})
	})
}
