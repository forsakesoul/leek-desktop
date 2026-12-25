package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
)

// guided reports whether to explain the veiled look. Only the plain look
// chosen does: holding Option over the veiled one shows none of it.
func (a *app) guided(l look.Look) bool { return !l.Veiled && a.saved.Peek().Plain }

// hint is the line of a first run, until it is dismissed.
func (a *app) hint(l look.Look) {
	ui.Dynamic(func() {
		data := a.saved.Get()
		if !a.guided(l) || !data.Hint {
			return
		}
		shortcut, _ := ui.ParseKeyShortcut(keyOr(data.LookKey, lookKey))
		ui.Row().Style(across, s.Gap(8), s.Padding(6, 16), s.Background(colorSel)).Children(func() {
			ui.Text(l.Hint(shortcut.String())).Style(s.Grow(1), s.MinWidth(0))
			ui.Button(l.Dismiss()).Key("dismiss-hint").OnClick(func() {
				a.save(func(d *store.Data) error { d.Hint = false; return nil })
			}).Style(small)
		})
	})
}

// comparison is the table of the settings.
func (a *app) comparison(l look.Look) {
	if !a.guided(l) {
		return
	}
	title, real, veiled := l.Comparison()
	ui.Text(title).Style(s.FontWeight(s.Semibold))
	line := func(left, right string, style s.Attr) {
		ui.Row().Style(s.Gap(8), s.Shrink(0)).Children(func() {
			ui.Text(left).Style(style, s.Grow(1), s.Width(150))
			ui.Text(right).Style(style, s.Grow(1), s.Width(150))
		})
	}
	line(real, veiled, muted)
	ui.ScrollView().Label(title).Style(s.MaxHeight(150)).Children(func() {
		for _, p := range look.Pairs() {
			line(p[0], p[1], digits)
		}
	})
}
