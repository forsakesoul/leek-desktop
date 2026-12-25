package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/store"
)

func TestTheColorsOfARiseAndAFall(t *testing.T) {
	up, down, ink := palettes["slate"][0].up, palettes["slate"][0].down, palettes["slate"][0].ink
	for _, c := range []struct{ tones, rise, fall string }{
		{"", up, down}, {"green", down, up}, {"none", ink, ink}, {"purple", up, down},
	} {
		for _, name := range themeNames {
			light, dark := themes(name)
			for i, theme := range []*ui.Theme{tinted(*light, c.tones), tinted(*dark, c.tones)} {
				want, p := light, palettes[name][i]
				if i == 1 {
					want = dark
				}
				swapped := c.tones == "green"
				switch {
				case c.tones == "none" && (theme.Danger != want.Text || theme.Success != want.Text),
					swapped && (theme.Danger != want.Success || theme.Success != want.Danger),
					!swapped && c.tones != "none" && (theme.Danger != want.Danger || theme.Success != want.Success):
					t.Errorf("%q %s %v: %v %v", c.tones, name, p.win, theme.Danger, theme.Success)
				}
			}
		}
		// Drawn: the first of the colors counted is that of a rise.
		a := newTestApp(t)
		a.data.Plain, a.data.Tones = true, c.tones
		a.saved.Set(a.data.Clone())
		prices := a.prices.Peek()
		for code, q := range prices {
			q.Percent = 1 // all of them rise
			prices[code] = q
		}
		a.prices.Set(prices)
		tt := ui.NewTester(a.floatView, floatWidth, float32(floatHeight(len(a.data.Codes()))))
		tt.Frame()
		only := func(hex string) int {
			p := palettes["slate"][0]
			p.up, p.down = hex, hex
			return colorsOf(tt.Image(), p)
		}
		if c.tones != "none" && (only(c.rise) == 0 || only(c.fall) != 0) {
			t.Errorf("%q: %d pixels of a rise, %d of a fall", c.tones, only(c.rise), only(c.fall))
		}
		if c.tones == "none" && (only(up) != 0 || only(down) != 0) {
			t.Errorf("colored with none")
		}
	}
}

func TestTheColorsAreChosenWhileNotVeiled(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.mainView, 980, 900)
	a.openSettings()
	tt.Advance(time.Second)
	if tt.HasText("Tones") || tt.HasText("涨跌色") {
		t.Errorf("veiled: %q", tt.Texts())
	}
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	tt.Advance(time.Second)
	if err := tt.Click("绿涨红跌"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Advance(time.Second)
	if kept := store.Open(a.data.Dir()); kept.Tones != "green" {
		t.Errorf("kept %q", kept.Tones)
	}
}
