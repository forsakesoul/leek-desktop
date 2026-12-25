package look

import (
	"strings"
	"testing"

	"leek-desktop/internal/updates"
)

// Each system is told the name it shows: the Mac the app's, Windows that of
// the folder.
func TestWhereToMoveItBySystem(t *testing.T) {
	for _, l := range []Look{{}, {Veiled: true}} {
		mac := l.UpdateStatus(updates.Misplaced, "", "", 0, false)
		win := l.UpdateStatus(updates.Misplaced, "", "", 0, true) + l.UpdateStatus(updates.NoAccess, "", "", 0, true)
		if !strings.Contains(mac, "Probelet") || strings.Contains(mac, "Pulse") || !strings.Contains(win, "Pulse") || strings.Contains(win, "Probelet") {
			t.Errorf("%q, %q", mac, win)
		}
	}
}
