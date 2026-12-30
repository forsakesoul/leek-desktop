package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
)

func inPanels(a *app) (*ui.Tester, *ui.Tester) {
	panel := ui.NewTester(a.panelView, panelWidth, panelHeight)
	float := ui.NewTester(a.floatView, floatWidth, float32(floatHeight(len(a.data.PanelCodes()))))
	panel.Advance(time.Second)
	float.Advance(time.Second)
	return panel, float
}

func TestWhatIsChosenForThePanels(t *testing.T) {
	// A short panel has the last rows under the foot, as taller rows do on
	// some platforms.
	for name, height := range map[string]float32{"full": panelHeight, "short": panelHeight - 60} {
		t.Run(name, func(t *testing.T) { choosing(t, height) })
	}
}

// scrollTo brings the row showing name towards the middle of the panel's list.
func scrollTo(t *testing.T, tt *ui.Tester, name string, height float32) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no %s in %q", name, tt.Texts())
	}
	mid := ui.Point{X: panelWidth / 2, Y: height / 2}
	tt.Scroll(mid, 0, r.Y+r.H/2-mid.Y)
	tt.Advance(time.Second)
}

func choosing(t *testing.T, height float32) {
	name := func(code string, a *app) string { return look.Alias(code, a.data.Aliases[code]) }
	a := newTestApp(t)
	panel, float := inPanels(a)
	all := len(a.data.Codes())
	if !float.HasText(name("hf_CL", a)) || !panel.HasText("Choose") {
		t.Fatalf("nothing chosen: %q", float.Texts())
	}
	if err := panel.Click("Choose"); err != nil {
		t.Fatal(err, panel.Texts())
	}
	panel.Resize(panelWidth, height)
	panel.Advance(time.Second)
	codes := a.data.Codes()
	last := name(codes[len(codes)-1], a)
	below, _ := panel.Find(last)
	// Ticking off all but two: a tick is not lost to a refresh.
	for _, code := range codes[2:] {
		scrollTo(t, panel, name(code, a), height)
		clickAcross(t, a, panel, name(code, a))
	}
	scrollTo(t, panel, last, height)
	if at, _ := panel.Find(last); height < panelHeight && at.Y >= below.Y {
		t.Errorf("the last row did not move up: %v %v", below, at)
	}
	want := []string{"sh600519", "sh000001"}
	if got := a.data.PanelCodes(); !slices.Equal(got, want) {
		t.Fatalf("chosen %q", got)
	}
	if !panel.HasText("2 of 8 shown") || !panel.HasText(name("hf_CL", a)) {
		t.Errorf("choosing: %q", panel.Texts())
	}
	noneRevealing(t, "choosing", panel.Texts())
	if err := panel.Click("Done"); err != nil {
		t.Fatal(err)
	}
	panel, float = inPanels(a)
	for i, tt := range []*ui.Tester{panel, float} {
		if !tt.HasText(name("sh000001", a)) || tt.HasText(name("hf_CL", a)) {
			t.Errorf("panel %d: %q", i, tt.Texts())
		}
	}
	if !panel.HasText("2 / 8") || floatHeight(len(a.data.PanelCodes())) != floatHeight(2) {
		t.Errorf("head: %q", panel.Texts())
	}
	// What is not shown still counts for alerts and sums.
	if len(a.data.Codes()) != all {
		t.Errorf("listed %d", len(a.data.Codes()))
	}
	// The last one stays; all ticked is none, so that new ones show.
	a.pick("sh000001")
	a.pick("sh600519")
	if got := a.data.PanelCodes(); !slices.Equal(got, []string{"sh600519"}) {
		t.Errorf("the last: %q", got)
	}
	for _, code := range a.data.Codes()[1:] {
		a.pick(code)
	}
	if len(a.data.Panel) != 0 {
		t.Errorf("all ticked: %q", a.data.Panel)
	}
	// Chosen ones removed from the list leave everything shown.
	a.pick("hf_CL")
	a.change(func(d *store.Data) error {
		for _, code := range d.Codes() {
			if code != "hf_CL" {
				if err := removeFrom(d, "all", code); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if got := a.data.PanelCodes(); !slices.Equal(got, []string{"hf_CL"}) {
		t.Errorf("after removing: %q", got)
	}
}

func TestShowInPanelFromTheList(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 600)
	tt.Advance(time.Second)
	if _, ok := tt.Find("In panel"); ok {
		t.Error("marked with all shown")
	}
	if err := tt.RightClick("edge/txkg"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	if err := tt.ChooseMenuItem("Show in panel"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	if slices.Contains(a.data.PanelCodes(), "hk00700") || len(a.data.Panel) != 7 {
		t.Errorf("chosen %q", a.data.Panel)
	}
	if _, ok := tt.Find("In panel"); !ok {
		t.Error("no mark")
	}
}

// A row of the small panel opens the window on it, through a refresh.
func TestARowOfTheSmallPanelOpensIt(t *testing.T) {
	for _, plain := range []bool{false, true} {
		// The window it opens is drawn on the main thread, so all of it is
		// done there.
		mygo.RunOnMain(func() {
			a := newTestApp(t)
			a.data.Plain = plain
			a.saved.Set(a.data.Clone())
			defer func() {
				if a.window != nil {
					a.window.Close()
				}
			}()
			tt := ui.NewTester(a.panelView, panelWidth, panelHeight)
			tt.Advance(time.Second)
			row := func(code string) string {
				if plain {
					return code
				}
				return look.Alias(code, a.data.Aliases[code])
			}
			a.edit.filter.Set("a")
			clickAcross(t, a, tt, row("sh000001"))
			if a.window == nil || a.edit.selected.Peek() != "sh000001" || a.edit.filter.Peek() != "a" {
				t.Errorf("plain %v: %v %q under %q", plain, a.window != nil, a.edit.selected.Peek(), a.edit.filter.Peek())
				return
			}
			// Open already, and the filter has no such code.
			clickAcross(t, a, tt, row("hk00700"))
			if a.edit.selected.Peek() != "hk00700" || a.edit.filter.Peek() != "all" {
				t.Errorf("plain %v: %q under %q", plain, a.edit.selected.Peek(), a.edit.filter.Peek())
			}
		})
	}
}
