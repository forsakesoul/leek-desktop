// Package updates decides when and whether the app may update itself, with
// no dependency on the UI: mygo.Updater does the updating.
package updates

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	Every   = 24 * time.Hour // between checks
	Retry   = 6 * time.Hour  // after one that failed
	Delay   = time.Minute    // from the start to the first check
	Timeout = time.Minute    // of a whole check in the background
)

// Place is whether the app can be updated where it is.
type Place int

const (
	Fine         Place = iota
	NotInstalled       // not in Applications, or run from a temporary directory
	ReadOnly           // installed, where this account cannot write
)

// Where judges the place of the executable exe. writable is asked only of an
// installed app: asking elsewhere, as of Downloads, can prompt the user.
func Where(exe string, writable func(dir string) bool) Place {
	home, _ := os.UserHomeDir()
	// Both in full, or Windows' short names keep them from matching.
	return where(runtime.GOOS, home, resolve(os.TempDir()), resolve(exe), writable)
}

func resolve(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

func where(goos, home, temp, exe string, writable func(string) bool) Place {
	switch goos {
	case "darwin":
		// Name.app/Contents/MacOS/name
		bundle := path.Dir(path.Dir(path.Dir(exe)))
		if !strings.HasSuffix(bundle, ".app") || strings.Contains(exe, "/AppTranslocation/") ||
			!within(bundle, "/Applications") && !within(bundle, path.Join(home, "Applications")) {
			return NotInstalled
		}
		// The bundle is swapped from beside it; a probe inside it would
		// break its signature.
		if !writable(path.Dir(bundle)) {
			return ReadOnly
		}
	case "windows":
		slash := strings.ReplaceAll(exe, `\`, "/")
		dir := path.Dir(slash)
		if within(strings.ToLower(dir), strings.ToLower(strings.TrimRight(strings.ReplaceAll(temp, `\`, "/"), "/"))) {
			return NotInstalled
		}
		// mygo unpacks an update beside the app's directory, then moves its
		// files into it: both have to be writable. The slash after the parent
		// keeps a drive's root one.
		native := func(p string) string { return strings.ReplaceAll(p, "/", `\`) }
		if !writable(native(dir)) || !writable(native(path.Dir(dir)+"/")) {
			return ReadOnly
		}
	default:
		return NotInstalled
	}
	return Fine
}

func within(p, dir string) bool { return strings.HasPrefix(p, dir+"/") }

// Writable reports whether a file can be made in dir.
func Writable(dir string) bool {
	probe, err := os.MkdirTemp(dir, ".pulse-probe-")
	if err != nil {
		return false
	}
	_ = os.Remove(probe)
	return true
}

// Record is what is kept of updates between runs.
type Record struct {
	Checked, Failed time.Time // the last check that was answered, and that was not
	Installing      string    // the version installed, to take over at the next start
}

// Due reports whether to check in the background. Nothing is checked while a
// version waits for a restart: the running one would find it again.
func Due(r Record, off bool, now time.Time) bool {
	if off || r.Installing != "" {
		return false
	}
	last, wait := r.Checked, Every
	if r.Failed.After(last) {
		last, wait = r.Failed, Retry
	}
	// A time ahead of the clock is of a clock that has since been set back.
	return last.After(now) || now.Sub(last) >= wait
}

// Result is what became of the last update, as seen at a start.
type Result int

const (
	None       Result = iota
	Succeeded         // the running version is the one installed, or newer
	NotApplied        // still the old one: replacing it failed
	RolledBack        // the new one did not start and was undone
)

// Outcome is asked at the start, with what mygo.Updater.RolledBack returned;
// the caller then clears r.Installing.
func Outcome(r Record, running, rolledBack string) Result {
	switch {
	case rolledBack != "":
		return RolledBack
	case r.Installing == "":
		return None
	case mygo.CompareUpdateVersions(running, r.Installing) >= 0:
		return Succeeded
	}
	return NotApplied
}

// State is what the settings, the menu and the sidebar show.
type State int

const (
	Idle         State = iota
	Checking           // the user asked
	NoUpdate           // not "up to date": a version put back is not offered
	Available          //
	Downloading        //
	Ready              // installed, waiting for the user to restart
	CheckFailed        // only of a check the user asked for
	UpdateFailed       // of downloading or installing
	Misplaced          // NotInstalled
	NoAccess           // ReadOnly
	Undone             // RolledBack
)

// AtStart is the state to start with.
func AtStart(p Place, r Result) State {
	switch {
	case p == NotInstalled:
		return Misplaced
	case p == ReadOnly:
		return NoAccess
	case r == RolledBack:
		return Undone
	case r == NotApplied:
		return UpdateFailed
	}
	return Idle
}

// AfterCheck is the state after a check that found the version found, "" for
// none. manual is one the user asked for; one in the background says nothing
// but that there is a new version, and leaves was as it is otherwise.
func AfterCheck(was State, found string, err error, manual bool) State {
	switch {
	case err == nil && found != "":
		return Available
	case !manual && err == nil && was == Available: // taken back since
		return Idle
	case !manual:
		return was
	case err != nil:
		return CheckFailed
	}
	return NoUpdate
}
