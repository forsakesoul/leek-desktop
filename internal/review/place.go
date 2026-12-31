package review

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Set by a test, to try the rules of another system.
var goos = runtime.GOOS

// place is the root as an absolute path, if it is one reviews may be kept in:
// not a link, and not in a folder known to be synced elsewhere. Folders synced
// by other means are not recognised.
func (l *Library) place() (string, error) {
	root, err := filepath.Abs(l.root)
	if err != nil || l.root == "" || unc(root) {
		return "", ErrPlace
	}
	switch fi, err := os.Lstat(root); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil || !fi.IsDir():
		return "", ErrPlace
	}
	actual, err := resolve(root)
	if err != nil {
		return "", ErrPlace
	}
	dirs, err := syncedDirs()
	if err != nil {
		return "", ErrPlace
	}
	if synced(root, dirs) || synced(actual, dirs) {
		return "", ErrPlace
	}
	return root, nil
}

// A share on another machine; it is not to be so much as looked at.
func unc(path string) bool {
	return goos == "windows" && strings.HasPrefix(filepath.VolumeName(path), `\\`)
}

// synced says whether path is in one of dirs or in a folder named as synced
// ones are.
func synced(path string, dirs []string) bool {
	if unc(path) {
		return true
	}
	for _, name := range parts(path) {
		for _, n := range []string{"Dropbox", "Google Drive", "iCloud Drive", "iCloudDrive", "坚果云", "Nutstore Files"} {
			if same(name, n) {
				return true
			}
		}
		if len(name) >= len("OneDrive") && same(name[:len("OneDrive")], "OneDrive") {
			return true
		}
	}
	return slices.ContainsFunc(dirs, func(dir string) bool { return within(path, dir) })
}

// syncedDirs are the folders known to be synced, each as it is named and as
// its links lead: any of them may itself be a link.
func syncedDirs() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	mobile := filepath.Join(home, "Library", "Mobile Documents")
	named := []string{mobile, filepath.Join(home, "Library", "CloudStorage")}
	for _, env := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if dir := os.Getenv(env); dir != "" {
			named = append(named, filepath.Clean(dir))
		}
	}
	if goos == "darwin" && desktopSynced(filepath.Join(mobile, "com~apple~CloudDocs")) {
		named = append(named, filepath.Join(home, "Desktop"), filepath.Join(home, "Documents"))
	}
	var dirs []string
	for _, dir := range named {
		dirs = append(dirs, dir)
		if unc(dir) {
			continue
		}
		// One that is not there, as on a drive taken out, has only its name.
		switch actual, err := resolve(dir); {
		case err == nil:
			dirs = append(dirs, actual)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}
	return dirs, nil
}

// desktopSynced says whether iCloud holds the desktop and documents. Not being
// able to tell counts as yes.
func desktopSynced(drive string) bool {
	for _, n := range []string{"Desktop", "Documents"} {
		if _, err := os.Lstat(filepath.Join(drive, n)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// resolve follows the links of as much of path as is there and puts the rest
// back after it.
func resolve(path string) (string, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		_, err := os.Lstat(dir)
		if err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if !errors.Is(err, fs.ErrNotExist) || parent == dir {
			return "", err
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if rest != "" {
		if fi, err := os.Stat(actual); err != nil || !fi.IsDir() {
			return "", fs.ErrInvalid
		}
	}
	return filepath.Join(actual, rest), nil
}

func parts(path string) []string {
	sep := string(filepath.Separator)
	return strings.Split(strings.TrimRight(filepath.Clean(path), sep), sep)
}

// same compares names as the file systems of macOS and Windows do.
func same(a, b string) bool {
	if goos == "darwin" || goos == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func within(path, dir string) bool {
	p, d := parts(path), parts(dir)
	return len(p) >= len(d) && slices.EqualFunc(p[:len(d)], d, same)
}

// Protects says whether path is the library or in it, there yet or not, under
// whatever alias. When that cannot be told it says yes.
func (l *Library) Protects(path string) bool {
	// ".." after a link does not lead where it reads.
	if path == "" || l.root == "" || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return true
	}
	root, err := filepath.Abs(l.root)
	if err != nil {
		return true
	}
	abs, err := filepath.Abs(path)
	if err != nil || unc(abs) {
		return true
	}
	if within(abs, root) {
		return true
	}
	realRoot, err := resolve(root)
	if err != nil {
		return true
	}
	actual, err := resolve(abs)
	if err != nil {
		return true
	}
	if within(actual, realRoot) {
		return true
	}
	// Names that differ may still be one directory to the system.
	ri, err := os.Stat(realRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	for dir := actual; ; dir = filepath.Dir(dir) {
		if fi, err := os.Stat(dir); err == nil && os.SameFile(fi, ri) {
			return true
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}
