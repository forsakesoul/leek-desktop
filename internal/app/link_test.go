package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The sync ties the data to itself at any moment, which nothing shows.
func TestAClickOutlastsTheDataBeingTiedAndUntied(t *testing.T) {
	a, tt, _ := window(t, wideW)
	for _, link := range []string{"one", ""} {
		tt.Advance(time.Second)
		r, ok := tt.Find("edge/txkg")
		if !ok {
			t.Fatal(tt.Texts())
		}
		at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		a.edit.opened.Set("")
		tt.Frame()
		tt.Press(at, 0)
		a.data.Link = link
		a.write()
		tt.Frame()
		tt.Release(at)
		tt.Advance(time.Second)
		if a.edit.opened.Peek() != "hk00700" {
			t.Errorf("the click is lost as the link becomes %q", link)
		}
	}
}
