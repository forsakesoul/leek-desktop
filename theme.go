package main

import (
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// palette is the colors of one appearance of a theme.
type palette struct{ win, side, ink, ink2, line, sel, acc, up, down, on string }

// Themes are listed in the order offered; the first is the default.
var themeNames = []string{"slate", "graphite", "paper", "console"}

// on is under the choice taken of a dark segmented control.
var palettes = map[string][2]palette{
	"slate": {
		{"#ffffff", "#f5f6f7", "#1c1e21", "#626870", "#e6e8eb", "#eceff3", "#386ab0", "#c93629", "#087a5a", "#ffffff"},
		{"#1e1f22", "#191a1d", "#e9eaec", "#9aa0a9", "#2d2f34", "#2a2d32", "#7da7e0", "#f37267", "#2db592", "#4a4f58"},
	},
	"graphite": {
		{"#f1f1f1", "#e6e6e6", "#1a1a1a", "#5a5a5a", "#d9d9d9", "#dedede", "#3d3d3d", "#a93229", "#256048", "#f1f1f1"},
		{"#0f0f0f", "#080808", "#ededed", "#9c9c9c", "#262626", "#242424", "#d0d0d0", "#e5776d", "#62b592", "#4c4c4c"},
	},
	"paper": {
		{"#fbf8f1", "#f3eee2", "#2b2620", "#6f6556", "#e7dfcf", "#ece4d3", "#8a5a2b", "#b5382a", "#3a7048", "#fbf8f1"},
		{"#24201b", "#1d1915", "#ece4d6", "#a89c8a", "#38322a", "#332d25", "#d3a06a", "#ec7a66", "#7fb98a", "#574d40"},
	},
	"console": {
		{"#f6faf9", "#eaf2f0", "#12302d", "#4b6965", "#d8e5e2", "#deebe8", "#0b716c", "#b93a34", "#266f2f", "#f6faf9"},
		{"#0d1416", "#0a1012", "#cfe0dd", "#83a09c", "#1d2a2c", "#18262a", "#55c2be", "#f2766c", "#7acb78", "#2f4a4e"},
	},
}

func themeName(name string) string {
	if slices.Contains(themeNames, name) {
		return name
	}
	return themeNames[0]
}

func themeOf(p palette, dark bool) *ui.Theme {
	t := *ui.LightTheme()
	if dark {
		t = *ui.DarkTheme()
	}
	acc := s.Hex(p.acc)
	t.Background, t.Surface, t.Text, t.TextMuted = s.Hex(p.win), s.Hex(p.side), s.Hex(p.ink), s.Hex(p.ink2)
	// A segment taken fills with Background in light, SurfacePressed in dark.
	t.SurfaceHover, t.SurfacePressed, t.Border = s.Hex(p.sel), s.Hex(p.line), s.Hex(p.line)
	if dark {
		t.SurfacePressed = s.Hex(p.on)
	}
	t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = acc, acc.Mix(s.Hex(p.ink), .12), acc.Mix(s.Hex(p.ink), .24), s.Hex(p.win)
	t.InactiveAccent = s.Hex(p.ink2)
	t.Danger, t.Success = s.Hex(p.up), s.Hex(p.down)
	t.Selection, t.Focus = acc.Alpha(.3), acc.Alpha(.6)
	return &t
}

// The smoke build narrows them to picture one appearance whatever the system has.
var themes = func(name string) (light, dark *ui.Theme) {
	p := palettes[themeName(name)]
	return themeOf(p[0], false), themeOf(p[1], true)
}

// tones are the colors of a rise and a fall offered, the default first.
var tones = []string{"", "green", "none"}

// tinted is t with those colors as chosen. Both looks take it: veiled, nothing
// is drawn in them.
func tinted(t ui.Theme, tone string) *ui.Theme {
	switch tone {
	case "green":
		t.Danger, t.Success = t.Success, t.Danger
	case "none":
		t.Danger, t.Success = t.Text, t.Text
	}
	return &t
}

// useTheme keeps a window in the theme and colors chosen, as they are changed.
func (a *app) useTheme(c *ui.Context) {
	ui.Effect(func() {
		data := a.saved.Get()
		light, dark := themes(data.Theme)
		c.SetThemes(tinted(*light, data.Tones), tinted(*dark, data.Tones))
	})
}

// applyMode sets the light or dark of the whole app, menus and dialogs too.
func (a *app) applyMode() {
	source := mygo.ThemeSystem
	switch a.data.Mode {
	case "light":
		source = mygo.ThemeLight
	case "dark":
		source = mygo.ThemeDark
	}
	mygo.Theme.SetSource(source)
}
