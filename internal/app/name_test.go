package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"leek-desktop/internal/look"
)

// The app is shown under its new name, with its records where the versions
// before kept them.
func TestTheNewNameKeepsTheOldPlaces(t *testing.T) {
	// The lock is a socket in the temporary folder, which two runs at once
	// would share. A socket's path is short.
	tmp, err := os.MkdirTemp("/tmp", "pulse")
	if err != nil {
		tmp = t.TempDir()
	}
	defer os.RemoveAll(tmp)
	t.Setenv("TMPDIR", tmp)
	was := mygo.App.Name()
	defer func() { mygo.App.SetPath(mygo.PathUserData, ""); mygo.App.SetName(was) }()
	if !claim() {
		t.Fatal("another copy holds the lock")
	}
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || dir != filepath.Join(config, "Pulse") || mygo.App.Name() != "Probelet" || look.AppName != "Probelet" {
		t.Errorf("%q in %q %v", mygo.App.Name(), dir, err)
	}
}
