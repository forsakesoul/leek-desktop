package app

import (
	"cmp"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/look"
)

const (
	highFirst = 1
	lowFirst  = -1

	resortEvery = 10 * time.Second
)

// sorting orders the main window's list by the change of each row. The order
// is taken at a moment and held, so that rows do not move under the pointer
// as quotes arrive. It is not kept.
type sorting struct {
	by      *ui.Signal[int]      // 0 is the order by hand
	order   *ui.Signal[[]string] // as last taken
	at      time.Time            // when
	touched time.Time            // the last click or key on the list or ‹ ›
	lists   int                  // lists on screen
	inside  bool                 // the pointer is in the list
	blank   []string             // those without a price when it was
}

func newSorting() sorting {
	return sorting{by: ui.NewSignal(0), order: ui.NewSignalFunc([]string(nil), slices.Equal[[]string])}
}

// arrange puts codes as last sorted, any that came since after them.
func (a *app) arrange(codes []string) []string {
	if a.sort.by.Get() == 0 {
		return codes
	}
	order := a.sort.order.Get()
	out := make([]string, 0, len(codes))
	for _, c := range order {
		if slices.Contains(codes, c) {
			out = append(out, c)
		}
	}
	for _, c := range codes {
		if !slices.Contains(order, c) {
			out = append(out, c)
		}
	}
	return out
}

// resort takes the order anew from the figures the rows show. A code with no
// price goes last, and equals stay as they were by hand.
func (a *app) resort() {
	by := a.sort.by.Peek()
	if by == 0 {
		return
	}
	prices := a.prices.Peek()
	codes := slices.Clone(shown(a.data.Data, filterOf(a.data.Data, a.edit.filter.Peek())))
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
	a.sort.blank = slices.DeleteFunc(slices.Clone(codes), func(c string) bool { return prices[c].Price > 0 })
	a.sort.order.Set(codes)
	a.sort.at = a.now()
}

// settled resorts when nobody can be about to click a row. A code's first
// price does not wait out the time since the last sort, or one just added
// would stay at the bottom until the quotes of closed markets come round.
func (a *app) settled() {
	s, e, now := &a.sort, &a.edit, a.now()
	prices := a.prices.Peek()
	priced := slices.ContainsFunc(s.blank, func(c string) bool { return prices[c].Price > 0 })
	busy := s.lists == 0 || s.inside || !priced && now.Sub(s.at) < resortEvery || now.Sub(s.touched) < resortEvery
	for _, open := range []*ui.Signal[bool]{e.asking, e.naming, e.holding, e.importing, e.restoring, e.ruling, e.settings, e.choosing} {
		busy = busy || open.Peek()
	}
	if !busy {
		a.resort()
	}
}

func (a *app) touch() { a.sort.touched = a.now() }

// sortNext goes on from the order by hand to high first, low first and back.
func (a *app) sortNext() {
	next := map[int]int{0: highFirst, highFirst: lowFirst, lowFirst: 0}[a.sort.by.Peek()]
	a.sort.by.Set(next)
	a.resort()
}

// sortHead is the head of the change column, which sorts by it.
func (a *app) sortHead(l look.Look) {
	ui.Dynamic(func() {
		by := a.sort.by.Get()
		style := []s.Attr{muted, s.Radius(4), s.Shrink(0), s.Hover(s.TextColor(s.Palette.Text))}
		if by != 0 {
			style = append(style, s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
		}
		b := ui.ButtonBase().Key("change").Label(l.SortBy(by)).Tooltip(l.SortBy(by)).Style(style...)
		b.Children(func() { ui.Text(l.ChangeHead(by)).Style(s.NoWrap(true)) })
		b.OnClick(a.sortNext)
	})
}

// resortNew takes the order anew if something is listed that it has not
// placed. A code taken off only drops out.
func (a *app) resortNew() {
	order := a.sort.order.Peek()
	if slices.ContainsFunc(shown(a.data.Data, filterOf(a.data.Data, a.edit.filter.Peek())), func(c string) bool { return !slices.Contains(order, c) }) {
		a.resort()
	}
}
