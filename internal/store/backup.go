package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// Lists is what d lists and holds: all that a backup has, and all that a
// restore or its undo puts back. The settings stay with the computer.
func (d Data) Lists() Data {
	d = d.Clone()
	return Data{Version: version, Stocks: d.Stocks, FundGroups: d.FundGroups, MenuBar: d.MenuBar,
		Aliases: d.Aliases, Holdings: d.Holdings, Alerts: Alerts{Rules: d.Alerts.Rules}, Panel: d.Panel, Top: d.Top}
}

// SetLists puts the lists of from in place of those of d.
func (d *Data) SetLists(from Data) {
	from = from.Lists()
	d.Stocks, d.FundGroups, d.MenuBar = from.Stocks, from.FundGroups, from.MenuBar
	d.Aliases, d.Holdings, d.Panel, d.Top = from.Aliases, from.Holdings, from.Panel, from.Top
	d.Alerts.Rules = from.Alerts.Rules
	d.fixMenuBar()
}

// Export is the backup of the lists of d, saved at at.
func (d Data) Export(at time.Time) ([]byte, error) {
	d = d.Lists()
	// Both are what tells a backup from any other file.
	if d.Stocks == nil {
		d.Stocks = []string{}
	}
	if d.FundGroups == nil {
		d.FundGroups = []Group{}
	}
	return json.MarshalIndent(struct {
		Data
		SavedAt time.Time `json:"savedAt"`
	}{d, at}, "", "  ")
}

// Replace puts what edit makes of the data in its place, all of it or none:
// a copy of the file is kept first, named after kind, and nothing changes
// unless the new one is written. What is written has no Link. added is what is
// listed now and was not.
func (s *Store) Replace(kind string, edit func(*Data)) (added []string, err error) {
	if s.Broken != nil {
		return nil, s.Broken
	}
	if err := s.Keep(kind); err != nil {
		return nil, err
	}
	was := s.Codes()
	if err := s.Swap(func(d *Data) {
		edit(d)
		d.Link = ""
	}); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(s.Codes(), func(c string) bool { return slices.Contains(was, c) }), nil
}

// Keep copies the data file aside under a name of its own, before all of it
// is replaced: .bak is gone with the next change. No copy is written over.
func (s *Store) Keep(kind string) error {
	b, err := os.ReadFile(s.path("data.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	base := "data.json.before-" + kind + "-" + time.Now().Format("20060102-150405")
	name := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(s.path(name)); err != nil {
			break
		}
		name = base + "-" + strconv.Itoa(n)
	}
	return s.write(name, b)
}

// Swapped by a test, to fail a write. The syncer's tests reach it by name, to
// spare themselves the wait on the disk.
var syncFile = (*os.File).Sync

// ExportFile is WriteFile for a file the user chose. One not there yet is
// made under its own name: a second file beside it is one more for the system
// to ask leave for.
func ExportFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return WriteFile(path, b)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = syncFile(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(path)
	}
	return err
}

// WriteFile writes beside path and renames over it, readable by the user
// alone: what was there stays unless all of b is on disk.
func WriteFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp") // made with 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone already once renamed
	_, err = f.Write(b)
	if err == nil {
		err = syncFile(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
