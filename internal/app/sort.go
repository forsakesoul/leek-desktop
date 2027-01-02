package app

import (
	"cmp"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
	"leek-desktop/internal/store"
)

const (
	highFirst = 1
	lowFirst  = -1

	resortEvery = 10 * time.Second
)

// sorting is an order of the codes by their change. It is taken at a moment
// and held, so that rows do not move under the pointer as quotes arrive. The
// main window has one, and the small and the floating panel share another.
type sorting struct {
	order   *ui.Signal[[]string] // as last taken
	at      time.Time            // when
	touched time.Time            // the last click or key on the rows, or ‹ ›
	lists   int                  // views of it on screen
	inside  bool                 // the pointer is in the main list or the small panel
	held    bool                 // a row of the main list is being dragged
	pressed bool                 // a row of it, or of the small panel, is held down
	lifter  int                  // the row being dragged, by rowHold's number
	presser int                  // the row held down, likewise
	blank   []string             // those without a price when it was
	pending bool                 // quotes have come that it was not taken of
	armed   bool                 // a later try is on its way
}

// rowHold sets a flag of sorting for the row being made. A row that goes lets
// go of what it holds, which MyGo tells no one, and of no other row's.
func (a *app) rowHold(flag *bool, owner *int) func(bool) {
	a.rowHolds++
	id := a.rowHolds
	release := func() {
		if *owner == id {
			*flag, *owner = false, 0
		}
	}
	ui.OnCleanup(release)
	return func(on bool) {
		if on {
			*flag, *owner = true, id
		} else {
			release()
		}
	}
}

func newSorting() sorting {
	return sorting{order: ui.NewSignalFunc([]string(nil), slices.Equal[[]string])}
}

// direction is the way Data.Sort says, 0 for the order by hand.
func direction(way string) int {
	switch way {
	case "low":
		return lowFirst
	case "hand":
		return 0
	}
	return highFirst
}

// project puts codes, listed as they are by hand, in the order to show: those
// of top first, and within both parts as order has them unless by hand, any
// that came since after them.
func project(codes, order, top []string, by int) []string {
	part := func(c string) int {
		if slices.Contains(top, c) {
			return 0
		}
		return 1
	}
	place := func(c string) int {
		if i := slices.Index(order, c); i >= 0 {
			return i
		}
		return len(order)
	}
	out := slices.Clone(codes)
	slices.SortStableFunc(out, func(x, y string) int {
		if n := cmp.Compare(part(x), part(y)); n != 0 || by == 0 {
			return n
		}
		return cmp.Compare(place(x), place(y))
	})
	return out
}

// arrange is project for the main window.
func (a *app) arrange(codes, top []string, by int) []string {
	return project(codes, a.sort.order.Get(), top, by)
}

// beside is project for the small and the floating panel.
func (a *app) beside(codes, top []string, by int) []string {
	return project(codes, a.side.order.Get(), top, by)
}

// take takes the order of s anew from the figures of codes. A code with no
// price goes last, and equals stay as they were by hand.
func (a *app) take(s *sorting, codes []string) {
	by := direction(a.data.Sort)
	if by == 0 {
		return
	}
	prices := a.prices.Peek()
	codes = slices.Clone(codes)
	slices.SortStableFunc(codes, func(x, y string) int {
		p, q := prices[x], prices[y]
		switch {
		case p.Price <= 0 && q.Price <= 0:
			return 0
		case p.Price <= 0:
			return 1
		case q.Price <= 0:
			return -1
		}
		return by * cmp.Compare(q.Percent, p.Percent)
	})
	s.blank = slices.DeleteFunc(slices.Clone(codes), func(c string) bool { return prices[c].Price > 0 })
	s.order.Set(codes)
	s.at, s.pending = a.now(), false
}

// inMain is what the main window's order is taken of.
func (a *app) inMain() []string {
	return shown(a.data.Data, filterOf(a.data.Data, a.edit.filter.Peek()))
}

func (a *app) resort()     { a.take(&a.sort, a.inMain()) }
func (a *app) resortSide() { a.take(&a.side, a.data.Codes()) }

func (a *app) resortAll() {
	a.resort()
	a.resortSide()
}

// settled has both orders due to be taken anew, as quotes have come, and takes
// those that nobody can be about to click. It reports whether one was.
func (a *app) settled() bool {
	a.sort.pending, a.side.pending = true, true
	main, side := a.try(&a.sort), a.try(&a.side)
	return main || side
}

// retry tries s once more, after something that held it up is gone.
func (a *app) retry(s *sorting) {
	if a.try(s) {
		a.wake()
	}
}

// try takes s anew if it is due and nothing is in the way. Out of sight, or in
// use, it stays due for whatever ends that to call retry. Held up by the time
// alone, it is tried again when that has passed: while markets are closed the
// next quotes are minutes away. A code's first price does not wait out the time
// since the last sort, or one just added would stay at the bottom as long.
func (a *app) try(s *sorting) bool {
	if !s.pending || direction(a.data.Sort) == 0 || !a.inSight(s) || a.inUse(s) {
		return false
	}
	until := s.touched.Add(resortEvery)
	prices := a.prices.Peek()
	priced := slices.ContainsFunc(s.blank, func(c string) bool { return prices[c].Price > 0 })
	if next := s.at.Add(resortEvery); !priced && next.After(until) {
		until = next
	}
	if wait := until.Sub(a.now()); wait > 0 {
		if !s.armed {
			s.armed = true
			a.later(wait, func() {
				s.armed = false
				a.retry(s)
			})
		}
		return false
	}
	if s == &a.sort {
		a.resort()
	} else {
		a.resortSide()
	}
	return true
}

func (a *app) inSight(s *sorting) bool {
	// Calling up the floating panel alone ends hiding with the main window
	// still away, so its own window is what tells.
	return s.lists > 0 && (s != &a.sort || a.listSeen())
}

// mainDialogs are those that hold up the order of the main window alone,
// but for choosing, which holds up the panels' too.
func (a *app) mainDialogs() []*ui.Signal[bool] {
	e := &a.edit
	return []*ui.Signal[bool]{e.asking, e.naming, e.holding, e.importing, e.restoring, e.ruling, e.settings, e.choosing, a.reviews.open}
}

func (a *app) inUse(s *sorting) bool {
	if s != &a.sort {
		return s.inside || a.over.Peek() || a.edit.choosing.Peek()
	}
	return s.inside || s.held || slices.ContainsFunc(a.mainDialogs(), func(o *ui.Signal[bool]) bool { return o.Peek() })
}

func (a *app) touch() { a.sort.touched = a.now() }

// setSort is the one way the order is chosen.
func (a *app) setSort(way string) {
	a.dragged.Set(nil)
	a.data.Sort = way
	a.persist()
	a.saved.Set(a.data.Clone())
	a.resortAll()
	a.wake()
}

// sortNext goes on from high first to low first, the order by hand and back.
func (a *app) sortNext() {
	a.setSort(map[int]string{highFirst: "low", lowFirst: "hand", 0: ""}[direction(a.data.Sort)])
}

// sortHead is the head of the change column, which sorts by it.
func (a *app) sortHead(l look.Look) {
	ui.Dynamic(func() {
		by := a.by.Get()
		style := []s.Attr{muted, s.Radius(4), s.Shrink(0), s.Hover(s.TextColor(s.Palette.Text))}
		if by != 0 {
			style = append(style, s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
		}
		b := ui.ButtonBase().Key("change").Label(l.SortBy(by)).Tooltip(l.SortBy(by)).Style(style...)
		b.Children(func() { ui.Text(l.ChangeHead(by)).Style(s.NoWrap(true)) })
		b.OnClick(a.sortNext)
	})
}

// resortNew takes an order anew if something is listed that it has not
// placed. A code taken off only drops out, so that one added again is new.
func (a *app) resortNew() {
	unplaced := func(s *sorting, codes []string) bool {
		gone := func(c string) bool { return !slices.Contains(codes, c) }
		s.blank = slices.DeleteFunc(slices.Clone(s.blank), gone)
		s.order.Set(slices.DeleteFunc(slices.Clone(s.order.Peek()), gone))
		order := s.order.Peek()
		return slices.ContainsFunc(codes, func(c string) bool { return !slices.Contains(order, c) })
	}
	if unplaced(&a.sort, a.inMain()) {
		a.resort()
	}
	if unplaced(&a.side, a.data.Codes()) {
		a.resortSide()
	}
}

// dragUndo is the orders as they were before a drag left the sorted list.
type dragUndo struct {
	sort   string
	stocks []string
	groups [][]string
}

func (a *app) beforeDrag() *dragUndo {
	u := &dragUndo{sort: a.data.Sort, stocks: slices.Clone(a.data.Stocks)}
	for _, g := range a.data.FundGroups {
		u.groups = append(u.groups, slices.Clone(g.Codes))
	}
	return u
}

// expireDrag forgets the undo of a drag once something is listed or no longer:
// its orders would not be of what there is.
func (a *app) expireDrag() {
	u := a.dragged.Peek()
	if u == nil {
		return
	}
	same := len(u.stocks) == len(a.data.Stocks) && slices.EqualFunc(u.groups, a.data.FundGroups, func(codes []string, g store.Group) bool {
		return len(codes) == len(g.Codes)
	})
	if !same {
		a.dragged.Set(nil)
	}
}

func (a *app) undoDrag() {
	u := a.dragged.Peek()
	if u == nil {
		return
	}
	a.dragged.Set(nil)
	if a.change(func(d *store.Data) error {
		d.Sort, d.Stocks = u.sort, u.stocks
		for i, codes := range u.groups {
			d.FundGroups[i].Codes = codes
		}
		return nil
	}) {
		a.resortAll()
		a.wake()
	}
}

// dragBanner is never up with undoBanner: a restore's undo does not look at
// the way of sorting, so a drag that changes only that would leave it standing.
func (a *app) dragBanner(l look.Look) {
	ui.Dynamic(func() {
		if a.dragged.Get() == nil {
			return
		}
		ui.Row().Style(across, s.Gap(8), s.Padding(6, 16), s.Background(colorSel)).Children(func() {
			ui.Text(l.NowManual()).Style(s.Grow(1), s.MinWidth(0))
			ui.Button(l.Undo()).Key("undo-drag").OnClick(a.undoDrag).Style(small)
			ui.Button(l.GotIt()).Key("keep-drag").OnClick(func() { a.dragged.Set(nil) }).Style(small)
		})
	})
}
