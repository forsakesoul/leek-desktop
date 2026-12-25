package look

import (
	"regexp"
	"testing"

	"leek-desktop/internal/updates"
)

// Veiled, updating says nothing of what the app is: no address, no name of
// its repository and no Chinese.
func TestUpdatingGivesNothingAwayVeiled(t *testing.T) {
	l := Look{Veiled: true}
	said := []string{
		l.VersionLine("0.0.2"), l.CheckNow(), l.UpdateNow(), l.RestartNow(), l.RetryNow(),
		l.AutoCheck(), l.AutoCheckNote(), l.ReleaseNotes(), l.DownloadPage(), l.FinishFirst(),
	}
	for s := updates.Idle; s <= updates.Undone; s++ {
		for _, windows := range []bool{false, true} {
			said = append(said, l.UpdateStatus(s, "0.0.3", "0.0.2", 42, windows), l.UpdateLine(s, "0.0.3"))
		}
	}
	telling := regexp.MustCompile(`(?i)leek|github|http|\p{Han}`)
	for _, text := range said {
		if telling.MatchString(text) {
			t.Errorf("says %q", text)
		}
	}
}
