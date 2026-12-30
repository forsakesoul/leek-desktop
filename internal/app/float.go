// The floating panel, and what calls it up and puts it away.
package app

import (
	"log"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
)

const (
	floatWidth = 220
	floatRow   = 24
	floatRows  = 10 // more scroll
	floatFoot  = 26
	floatPad   = 4
	floatFile  = "float.json"
	hoverAfter = 200 * time.Millisecond
	saveAfter  = 500 * time.Millisecond
	sayPercent = 1200 * time.Millisecond
)

// floatState is what of the panel outlives the run. It is kept apart from the
// data file, which every showing would rewrite.
type floatState struct {
	X, Y   int
	Placed bool // moved or shown once, so that X and Y mean something
	Shown  bool // was on screen, and comes back with the app
	Hidden bool // everything was hidden
}

func (a *app) keepFloat() {
	if err := a.data.WriteCache(floatFile, a.state); err != nil {
		log.Print(err)
	}
}

// placeFloat moves a window at at into a work area: unchanged if it lies in
// one, else into the one it overlaps most, or else the nearest.
func placeFloat(at mygo.Rectangle, areas []mygo.Rectangle) mygo.Rectangle {
	if len(areas) == 0 {
		return at
	}
	best, overlap, away := areas[0], -1, math.MaxInt
	for _, w := range areas {
		o := max(0, min(at.X+at.Width, w.X+w.Width)-max(at.X, w.X)) * max(0, min(at.Y+at.Height, w.Y+w.Height)-max(at.Y, w.Y))
		dx, dy := at.X+at.Width/2-(w.X+w.Width/2), at.Y+at.Height/2-(w.Y+w.Height/2)
		if d := dx*dx + dy*dy; o > overlap || o == overlap && d < away {
			best, overlap, away = w, o, d
		}
	}
	at.X = max(best.X, min(at.X, best.X+best.Width-at.Width))
	at.Y = max(best.Y, min(at.Y, best.Y+best.Height-at.Height))
	return at
}

func workAreas() (areas []mygo.Rectangle) {
	// The primary one first: where a panel never placed goes.
	primary := mygo.Screen.PrimaryDisplay()
	areas = append(areas, primary.WorkArea)
	for _, d := range mygo.Screen.Displays() {
		if d.ID != primary.ID {
			areas = append(areas, d.WorkArea)
		}
	}
	return areas
}

func floatHeight(rows int) int {
	return min(max(rows, 1), floatRows)*floatRow + floatFoot + 2*floatPad
}

// floatBounds is where the panel goes: where it was left, or the top right of
// the primary display.
func (a *app) floatBounds() mygo.Rectangle {
	areas := workAreas()
	at := mygo.Rectangle{X: a.state.X, Y: a.state.Y, Width: floatWidth, Height: floatHeight(len(a.data.PanelCodes()))}
	if !a.state.Placed && len(areas) > 0 {
		at.X, at.Y = areas[0].X+areas[0].Width-floatWidth-24, areas[0].Y+80
	}
	return placeFloat(at, areas)
}

// opacity is the one set, which the pointer resting on the panel lifts.
func (a *app) opacity() float64 { return 1 - float64(a.data.Faded())/100 }

func (a *app) showFloat() {
	if a.float != nil {
		return
	}
	at := a.floatBounds()
	a.state.X, a.state.Y, a.state.Placed, a.state.Shown = at.X, at.Y, true, true
	a.over.Set(false)
	a.hovers++
	a.resortSide()
	a.floatTall = at.Height
	a.float = mygo.NewWindow(mygo.WindowOptions{
		Title:             look.AppName,
		Width:             at.Width,
		Height:            at.Height,
		Position:          &mygo.Point{X: at.X, Y: at.Y},
		Panel:             true, // over every desktop and full-screen app
		AlwaysOnTop:       true,
		DisableFocus:      true,
		Frameless:         true,
		CornerRadius:      10,
		DisableResize:     true,
		Hidden:            true,
		ContentProtection: !a.data.Unprotected,
		Opacity:           a.opacity(),
		Content:           ui.View(a.floatView),
	})
	w := a.float
	w.OnClosed(func() {
		if a.float == w {
			a.float = nil
			a.over.Set(false)
		}
	})
	w.OnMove(func() {
		if a.float == w {
			b := w.Bounds()
			a.state.X, a.state.Y = b.X, b.Y
		}
	})
	w.ShowInactive()
	a.fetchSeries()
}

// closeFloat takes the panel off the screen; whether it comes back is the
// caller's to record.
func (a *app) closeFloat() {
	if w := a.float; w != nil {
		a.float = nil
		a.over.Set(false)
		w.Close()
	}
}

// fitFloat follows the number of rows. It leaves the panel where it is, which
// may be in the middle of a drag.
func (a *app) fitFloat() {
	h := floatHeight(len(a.data.PanelCodes()))
	if a.float == nil || h == a.floatTall {
		return
	}
	at := a.float.Bounds()
	at.Height, a.floatTall = h, h
	a.float.SetBounds(at)
}

// replaceFloat brings the panel back onto the displays there are.
func (a *app) replaceFloat() {
	if a.float == nil {
		return
	}
	at := a.float.Bounds()
	if to := placeFloat(at, workAreas()); to != at {
		a.float.SetBounds(to)
	}
}

// unhide brings back the menu bar, and leaves the windows to the caller.
func (a *app) unhide() {
	a.hidden, a.state.Hidden = false, false
	a.restorePanel, a.restoreWindow, a.restoreFloat = false, false, false
	a.retitle()
}

// summon is what the shortcut and a click on the icon do: show or put away the
// floating panel if pinned, the small panel if not. From hidden it brings
// back that and the menu bar, never the main window.
func (a *app) summon() {
	if a.hidden {
		a.unhide()
		if a.data.Pinned {
			a.showFloat()
		} else if a.panel == nil {
			a.togglePanel()
		}
	} else if !a.data.Pinned {
		a.togglePanel()
	} else if a.float == nil {
		a.showFloat()
	} else {
		a.closeFloat()
		a.state.Shown = false
	}
	a.keepFloat()
}

// setPinned swaps the small panel for the floating one, or back. fromFloat
// says the pin on the panel itself was pressed, which opens the other.
func (a *app) setPinned(pinned, fromFloat bool) {
	a.save(func(d *store.Data) error { d.Pinned = pinned; return nil })
	a.edit.pinned.Set(pinned) // the settings may be open beside the panel
	if pinned {
		if a.panel != nil {
			a.panel.Close()
		}
		a.showFloat()
	} else {
		a.closeFloat()
		a.state.Shown = false
		if fromFloat && a.panel == nil {
			a.togglePanel()
		}
	}
	a.keepFloat()
}

// applyFloat puts the panel as the data says, after the whole of it changed.
func (a *app) applyFloat() {
	switch {
	case !a.data.Pinned:
		a.closeFloat()
		a.state.Shown = false
	case a.float != nil:
		a.float.SetOpacity(a.opacity())
	case !a.hidden:
		a.showFloat()
	}
	a.keepFloat()
}

// startFloat takes up where the last run left off: the panel comes back only
// if it was pinned and on screen, and not if everything was hidden.
func (a *app) startFloat() {
	a.data.ReadCache(floatFile, &a.state)
	shown := a.data.Pinned && a.state.Shown
	switch {
	case a.state.Hidden:
		a.hidden, a.restoreFloat = true, shown
		a.retitle()
	case shown:
		a.showFloat()
	}
}

// hoverFloat makes the panel solid once the pointer rests on it.
func (a *app) hoverFloat(in bool) {
	a.over.Set(in)
	a.hovers++
	if !in {
		if a.float != nil {
			a.float.SetOpacity(a.opacity())
		}
		a.retry(&a.side)
		return
	}
	seq := a.hovers
	time.AfterFunc(hoverAfter, func() {
		a.onMain(func() {
			if seq == a.hovers && a.float != nil {
				a.float.SetOpacity(1)
			}
		})
	})
}

// setFade shows a new opacity at once, and writes it once the slider rests.
func (a *app) setFade(fade int) {
	a.data.Fade = &fade
	a.unsaved = true // no view shows it from saved, which would remake them
	if a.float != nil {
		a.hovers++ // a pending lift would undo it
		a.float.SetOpacity(a.opacity())
	}
	a.percent.Set(strconv.Itoa(100-a.data.Faded()) + "%")
	a.fades++
	seq := a.fades
	time.AfterFunc(saveAfter, func() {
		a.onMain(func() {
			if seq == a.fades {
				a.persist()
			}
		})
	})
	time.AfterFunc(sayPercent, func() {
		a.onMain(func() {
			if seq == a.fades {
				a.percent.Set("")
				a.wake()
			}
		})
	})
	a.wake()
}

// pinButton draws a pin, which the theme's text color tints.
func pinButton(key, label string, pinned bool, pick func()) {
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Checked(pinned).Style(s.Width(20), s.Height(20), s.Radius(5), s.Shrink(0), s.Hover(s.Background(colorSel)))
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		color := p.Theme().TextMuted
		if pinned {
			color = p.Theme().Accent
		}
		x, y := r.X+(r.W-16)/2, r.Y+(r.H-16)/2
		for _, l := range [][4]float32{{5.5, 2, 10.5, 2}, {6.2, 2, 6.2, 6.2}, {6.2, 6.2, 4, 9}, {4, 9, 12, 9}, {12, 9, 9.8, 6.2}, {9.8, 6.2, 9.8, 2}, {8, 9, 8, 14}} {
			p.Line(x+l[0], y+l[1], x+l[2], y+l[3], 1.4, color)
		}
	})
	b.OnClick(pick)
}

// floatView has no peek: a window without the keyboard does not hear Option
// being let go of.
func (a *app) floatView() {
	c := ui.Current()
	a.useTheme(c)
	c.Root().Style(s.Background(s.Transparent))
	a.side.lists++
	ui.OnCleanup(func() { a.side.lists-- })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(floatPad, 0), s.Background(s.Palette.Background)).DragWindow().OnHover(a.hoverFloat).Children(func() {
		ui.Dynamic(func() {
			data := a.layout.Get()
			l := look.Look{Veiled: !data.Plain}
			w := l.Words()
			codes := data.PanelCodes()
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Dynamic(func() {
					prices, aliases := a.prices.Get(), a.saved.Get().Aliases
					if len(codes) == 0 {
						ui.Text(w.Empty).Style(muted, s.Padding(4, 10))
					}
					for _, code := range a.beside(codes, data.Top, a.by.Get()) {
						r := l.Row(quoteOf(prices, code), aliases[code])
						ui.Row().Style(across, s.Gap(6), s.Height(floatRow), s.Shrink(0), s.Padding(0, 10)).Children(func() {
							ui.Text(r.Name).Style(oneRow, s.Width(0), s.Grow(1), s.FontSize(12))
							if !l.Veiled {
								ui.Text(r.Price).Style(digits, s.Shrink(0), s.NoWrap(true), s.FontSize(12))
							}
							ui.Text(r.Change).Style(digits, s.Width(52), s.Shrink(0), s.TextAlign(s.End), s.NoWrap(true), s.FontSize(12), s.TextColor(toned(r.Tone)))
						})
					}
				})
			})
			ui.Row().Style(across, s.Gap(6), s.Height(floatFoot), s.Shrink(0), s.Padding(0, 6, 0, 10)).Children(func() {
				ui.Dynamic(func() {
					if percent := a.percent.Get(); percent != "" {
						ui.Text(percent).Style(muted, digits)
					} else {
						a.status(l, false)
					}
				})
				ui.Spacer()
				ui.Dynamic(func() {
					if a.over.Get() {
						pinButton("unpin", w.Unpin, true, func() { a.setPinned(false, true) })
					}
				})
			})
		})
	})
}
