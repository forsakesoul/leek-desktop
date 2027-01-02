package app

import (
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/logs"
	"leek-desktop/internal/look"
	"leek-desktop/internal/pnl"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
	"leek-desktop/internal/updates"
	"leek-desktop/internal/vscode"
)

const (
	searchPause = 300 * time.Millisecond
	sideWidth   = 168
	detailWidth = 268
	wideEnough  = 880 // for the detail beside the list
	gainRoom    = 540 // the least a list with a gain column is read in
	pointsRoom  = 530 // and one with the points of three indexes
	// A second click on a row within this is the other half of a double one.
	doubleClick = 400 * time.Millisecond
)

// editor is the state of the main window.
type editor struct {
	filter   *ui.Signal[string] // "all", one of look.Markets, or "g0", "g1"…
	selected *ui.Signal[string] // the row the list marks
	opened   *ui.Signal[string] // the code of the detail, "" with none
	noList   *ui.Signal[bool]   // the list is put away beside the detail
	tapped   string             // the row last clicked, and when
	tappedAt time.Time
	toSearch bool            // the search field takes the keyboard as it is made
	hover    *ui.Signal[int] // the point of the chart under the pointer
	period   *ui.Signal[int] // live, daily or weekly
	note     *ui.Signal[say] // why the last action did nothing

	query   *ui.Signal[string]
	matches *ui.Signal[[]quote.Match]
	seq     int // of the query being typed, to drop late answers

	asking   *ui.Signal[bool]
	question say // put into words as drawn, so that letting go of Option veils it
	confirm  func()
	// syncAsked is that the question is one of the sync's.
	syncAsked bool

	naming   *ui.Signal[bool] // the dialog with one field is open
	name     *ui.Signal[string]
	nameHint func(look.Words) string
	named    func(string)

	holding        *ui.Signal[bool] // the dialog of one holding is open
	held           string           // its code
	quantity, cost *ui.Signal[string]
	holdingNote    *ui.Signal[say]
	holdingWay     *ui.Signal[int] // change what is held, or add to it
	bought, paid   *ui.Signal[string]

	facts   factsState
	notices noticesState
	movedAt time.Time // when buttons of the detail last moved on their own

	importing  *ui.Signal[bool] // the preview of a file to import is open
	plan       *ui.Signal[*vscode.Plan]
	importNote *ui.Signal[say] // why there is none

	restoring   *ui.Signal[bool] // the preview of a backup is open
	backup      *ui.Signal[*vscode.Backup]
	restoreNote *ui.Signal[say] // why there is none, or it was not taken
	backupNote  *ui.Signal[say] // why no backup was written
	undoNote    *ui.Signal[say] // why a restore was not undone
	takeHeld    *ui.Signal[bool]

	ruling            *ui.Signal[bool] // the dialog of a new rule is open
	ruled             string           // its code
	ruleKind, ruleWay *ui.Signal[int]
	ruleValue         *ui.Signal[string]
	ruleNote          *ui.Signal[say]
	alerting          *ui.Signal[bool] // the switch in the settings

	settings         *ui.Signal[bool]
	appearance       *ui.Signal[int]
	mode             *ui.Signal[int]
	tones            *ui.Signal[int]
	choosing         *ui.Signal[bool] // the small panel is being chosen for
	quiet            *ui.Signal[bool] // the icon alone while closed
	indexes          *ui.Signal[bool] // the line of them above the list
	protect          *ui.Signal[bool]
	pinned           *ui.Signal[bool]
	opacity          *ui.Signal[float64] // in percent
	atLogin          *ui.Signal[bool]    // the system's, not kept here
	autoCheck        *ui.Signal[bool]
	loginNote        *ui.Signal[say]
	updateNote       *ui.Signal[say] // why a restart did not happen
	logNote          *ui.Signal[say] // why the logs were not exported
	showKey          *ui.Signal[ui.KeyShortcut]
	hideKey, lookKey *ui.Signal[ui.KeyShortcut]
	prevKey, nextKey *ui.Signal[ui.KeyShortcut]
}

func newEditor() editor {
	return editor{
		filter: ui.NewSignal("all"), selected: ui.NewSignal(""), opened: ui.NewSignal(""), noList: ui.NewSignal(false), hover: ui.NewSignal(-1), period: ui.NewSignal(live),
		note: ui.NewSignalFunc(say(nil), nil), query: ui.NewSignal(""),
		matches:   ui.NewSignalFunc([]quote.Match(nil), nil),
		importing: ui.NewSignal(false), plan: ui.NewSignalFunc((*vscode.Plan)(nil), nil),
		importNote: ui.NewSignalFunc(say(nil), nil), takeHeld: ui.NewSignal(true),
		holdingWay: ui.NewSignal(0), bought: ui.NewSignal(""), paid: ui.NewSignal(""), facts: newFacts(), notices: newNotices(),
		ruling: ui.NewSignal(false), ruleKind: ui.NewSignal(0), ruleWay: ui.NewSignal(0), ruleValue: ui.NewSignal(""),
		ruleNote: ui.NewSignalFunc(say(nil), nil), alerting: ui.NewSignal(true),
		holding: ui.NewSignal(false), quantity: ui.NewSignal(""), cost: ui.NewSignal(""),
		holdingNote: ui.NewSignalFunc(say(nil), nil),
		asking:      ui.NewSignal(false), naming: ui.NewSignal(false), name: ui.NewSignal(""),
		settings: ui.NewSignal(false), appearance: ui.NewSignal(0), protect: ui.NewSignal(true),
		hideKey: ui.NewSignal(ui.KeyShortcut{}), lookKey: ui.NewSignal(ui.KeyShortcut{}), showKey: ui.NewSignal(ui.KeyShortcut{}),
		prevKey: ui.NewSignal(ui.KeyShortcut{}), nextKey: ui.NewSignal(ui.KeyShortcut{}),
		mode: ui.NewSignal(0), tones: ui.NewSignal(0), choosing: ui.NewSignal(false), quiet: ui.NewSignal(false), indexes: ui.NewSignal(false), pinned: ui.NewSignal(false), opacity: ui.NewSignal(0.0), atLogin: ui.NewSignal(false), autoCheck: ui.NewSignal(true),
		loginNote: ui.NewSignalFunc(say(nil), nil), updateNote: ui.NewSignalFunc(say(nil), nil),
		logNote:   ui.NewSignalFunc(say(nil), nil),
		restoring: ui.NewSignal(false), backup: ui.NewSignalFunc((*vscode.Backup)(nil), nil),
		restoreNote: ui.NewSignalFunc(say(nil), nil), backupNote: ui.NewSignalFunc(say(nil), nil), undoNote: ui.NewSignalFunc(say(nil), nil),
	}
}

// save edits the data and writes it. It reports whether the edit was made.
func (a *app) save(edit func(*store.Data) error) bool {
	if err := edit(&a.data.Data); err != nil {
		a.edit.note.Set(saying(err))
		return false
	}
	a.edit.note.Set(nil)
	a.write()
	return true
}

// write puts the data on disk and on show, leaving what was said standing.
func (a *app) write() {
	a.persist()
	a.saved.Set(a.data.Clone())
	a.expireUndo()
	a.update()
}

// persist is write for what no view shows.
func (a *app) persist() {
	// A failed write keeps the change in memory, to go out with the next.
	err := a.data.Save()
	a.unsaved = err != nil
	switch {
	case a.data.Broken != nil:
		a.problem.Set(saying(a.data.Broken))
	case err != nil:
		a.problem.Set(func(l look.Look) string { return l.NotSaved(err) })
	default:
		a.problem.Set(nil)
	}
	if err == nil {
		a.syncSaved()
	}
}

// flush writes what has yet to reach the disk, before the app goes away, and
// reports whether nothing is left that could. A data file that cannot be
// taken is never written over.
func (a *app) flush() bool {
	if !a.unsaved || a.data.Broken != nil {
		return true
	}
	if err := a.data.Save(); err != nil {
		log.Print(err)
		a.problem.Set(func(l look.Look) string { return l.NotSaved(err) })
		return false
	}
	a.unsaved = false
	a.syncSaved()
	return true
}

// change is save for what edits the lists, which a data file that cannot be
// taken forbids.
func (a *app) change(edit func(*store.Data) error) bool {
	if err := a.data.Broken; err != nil {
		a.edit.note.Set(saying(err))
		return false
	}
	at := slices.Index(a.listed(), a.edit.opened.Peek())
	if !a.save(edit) {
		return false
	}
	a.expireDrag()
	a.resortNew()
	a.settle(at)
	a.tick()
	a.backfill()
	return true
}

// group is the fund group a filter names.
func group(filter string, data store.Data) (int, bool) {
	rest, ok := strings.CutPrefix(filter, "g")
	g, err := strconv.Atoi(rest)
	return g, ok && err == nil && g >= 0 && g < len(data.FundGroups)
}

// shown is the codes listed under filter, in order.
func shown(data store.Data, filter string) []string {
	if g, ok := group(filter, data); ok {
		return data.FundGroups[g].Codes
	}
	if slices.Contains(look.Markets, filter) {
		var out []string
		for _, c := range data.Stocks {
			if look.Market(c) == filter {
				out = append(out, c)
			}
		}
		return out
	}
	return data.Codes()
}

// move puts the rows of what filter shows before to, both as on screen, and
// makes the order seen the order by hand. Those on top and the rest are moved
// among themselves, a move past their part stopping at its edge. Across stocks
// and funds there is no order to write, so in "all" funds do not move. It
// reports whether anything was written: a move that changes no order is not.
func (a *app) move(filter string, rows []int, to int) bool {
	by := direction(a.data.Sort)
	disp := a.arrange(shown(a.data.Data, filter), a.data.Top, by)
	if len(rows) == 0 || to < 0 || to > len(disp) || rows[0] < 0 || rows[0] >= len(disp) {
		return false
	}
	code := disp[rows[0]]
	top := slices.Contains(a.data.Top, code)
	// The part of disp that is of codes and on top, or not.
	part := func(codes []string, top bool) []string {
		return slices.DeleteFunc(slices.Clone(disp), func(c string) bool {
			return !slices.Contains(codes, c) || slices.Contains(a.data.Top, c) != top
		})
	}
	writable := a.data.Stocks
	if g, ok := group(filter, a.data.Data); ok {
		writable = a.data.FundGroups[g].Codes
	}
	dragged := part(writable, top)
	at := make([]int, len(rows))
	for n, i := range rows {
		if i < 0 || i >= len(disp) {
			return false
		}
		if at[n] = slices.Index(dragged, disp[i]); at[n] < 0 {
			return false
		}
	}
	before := 0
	for _, c := range disp[:to] {
		if slices.Contains(dragged, c) {
			before++
		}
	}
	moved := store.Reorder(dragged, dragged, at, before)
	if slices.Equal(moved, dragged) {
		return false
	}
	var was *dragUndo
	if by != 0 {
		was = a.beforeDrag()
	}
	if !a.change(func(d *store.Data) error {
		// write puts the part in the order given into the places it has.
		write := func(all, order []string) []string { return store.Reorder(all, order, nil, 0) }
		sets := []*[]string{&d.Stocks}
		g, grouped := group(filter, *d)
		if grouped {
			sets = []*[]string{&d.FundGroups[g].Codes}
		} else if filter == "all" && by != 0 {
			for i := range d.FundGroups {
				sets = append(sets, &d.FundGroups[i].Codes)
			}
		}
		for _, set := range sets {
			// By hand only what was dragged: a fund of two groups shows in
			// "all" where the first has it.
			if by != 0 {
				for _, on := range []bool{true, false} {
					if p := part(*set, on); !slices.Contains(p, code) {
						*set = write(*set, p)
					}
				}
			}
			if slices.Contains(*set, code) {
				*set = write(*set, moved)
			}
		}
		if by != 0 {
			d.Sort = "hand"
		}
		return nil
	}) {
		return false
	}
	if was != nil {
		a.undo.Set(nil) // one undo at a time
		a.dragged.Set(was)
	}
	return true
}

// movable is where on screen, by hand, the part of code is, on top or not:
// from its first row to end, the first of them being those with an order to
// write, which across stocks and funds are the stocks.
func movable(d store.Data, filter, code string) (from, end int, part []string) {
	codes := shown(d, filter)
	_, grouped := group(filter, d)
	top := slices.Contains(d.Top, code)
	for i, c := range project(codes, nil, d.Top, 0) {
		if slices.Contains(d.Top, c) != top {
			continue
		}
		if end == 0 {
			from = i
		}
		end = i + 1
		if grouped || slices.Contains(d.Stocks, c) {
			part = append(part, c)
		}
	}
	return from, end, part
}

func (a *app) ask(question say, confirm func()) {
	a.edit.question, a.edit.confirm, a.edit.syncAsked = question, confirm, false
	a.edit.asking.Set(true)
}

// askName opens the dialog with one field.
func (a *app) askName(value string, hint func(look.Words) string, named func(string)) {
	a.edit.name.Set(value)
	a.edit.nameHint, a.edit.named = hint, named
	a.edit.naming.Set(true)
}

func (a *app) rename(code string) {
	current := a.data.Aliases[code]
	a.askName(current, func(w look.Words) string { return w.Alias }, func(alias string) {
		// Saving nothing brings back the automatic name.
		if a.save(func(d *store.Data) error { return d.SetAlias(code, alias) }) && a.data.Aliases[code] == "" {
			delete(a.abbrTried, code)
			a.backfill()
		}
	})
}

// renameGroup starts from an empty field while veiled: the name there is
// the user's own. Saving nothing keeps it.
func (a *app) renameGroup(g int, name string) {
	if a.look().Veiled {
		name = ""
	}
	a.askName(name, func(w look.Words) string { return w.GroupName }, func(name string) {
		if name != "" {
			a.change(func(d *store.Data) error { return d.RenameGroup(g, name) })
		}
	})
}

// removeFrom takes code off what filter shows.
func removeFrom(d *store.Data, filter, code string) error {
	if g, ok := group(filter, *d); ok {
		return d.RemoveFund(g, code)
	}
	d.RemoveStock(code)
	for g := range d.FundGroups {
		if err := d.RemoveFund(g, code); err != nil {
			return err
		}
	}
	return nil
}

// remove is removeFrom, after asking. A holding that would go with it is
// said to.
func (a *app) remove(filter, code string) { a.removeThen(filter, code, func() {}) }

// removeThen is remove, with then run once the code is off.
func (a *app) removeThen(filter, code string, then func()) {
	after := a.data.Clone()
	_ = removeFrom(&after, filter, code)
	_, held := a.data.Holdings[code]
	_, kept := after.Holdings[code]
	ruled := len(a.data.Alerts.Rules[code]) > 0 && len(after.Alerts.Rules[code]) == 0
	a.ask(func(l look.Look) string {
		question := l.AskRemove(l.Title(quoteOf(a.prices.Peek(), code), a.data.Aliases[code]))
		if held && !kept {
			question += l.AlsoHeld()
		}
		if ruled {
			question += l.AlsoRules()
		}
		return question
	}, func() {
		if a.change(func(d *store.Data) error { return removeFrom(d, filter, code) }) {
			then()
		}
	})
}

// editHolding opens the dialog of the holding of code. While veiled its
// fields start empty: what is owned is not to be read off them.
func (a *app) editHolding(code string) {
	e := &a.edit
	e.held = code
	e.quantity.Set("")
	e.cost.Set("")
	e.holdingNote.Set(nil)
	e.holdingWay.Set(0)
	a.clearBought()
	if h, ok := a.data.Holdings[code]; ok && !a.look().Veiled {
		e.quantity.Set(strconv.FormatFloat(h.Quantity, 'f', -1, 64))
		e.cost.Set(strconv.FormatFloat(h.Cost, 'f', -1, 64))
	}
	e.holding.Set(true)
}

// saveHolding takes the two fields. Emptying both removes the holding,
// unless they started empty for being veiled.
func (a *app) saveHolding() {
	e := &a.edit
	if e.holdingWay.Peek() == 1 && !a.addingTo() {
		e.holding.Set(false) // what was to be added to is gone
		return
	}
	if a.addingTo() {
		// Of what is held now, not of what was as the dialog opened.
		if h, ok := a.bigger(); ok {
			a.setHolding(h)
		}
		return
	}
	var h store.Holding
	if strings.TrimSpace(e.quantity.Peek()+e.cost.Peek()) == "" {
		if a.look().Veiled {
			e.holding.Set(false)
			return
		}
	} else {
		var err error
		if h, err = store.ParseHolding(e.quantity.Peek(), e.cost.Peek()); err != nil {
			e.holdingNote.Set(saying(err))
			return
		}
	}
	a.setHolding(h)
}

func (a *app) setHolding(h store.Holding) {
	a.edit.holding.Set(false)
	a.change(func(d *store.Data) error { d.SetHolding(a.edit.held, h); return nil })
}

// addingTo reports whether the dialog of a holding adds to it. Veiled it
// never does: the sums would show what is held.
func (a *app) addingTo() bool {
	_, held := a.data.Holdings[a.edit.held]
	return held && !a.look().Veiled && a.edit.holdingWay.Peek() == 1
}

// bigger is the holding with what is typed as bought, if both fields will do.
func (a *app) bigger() (store.Holding, bool) {
	more, err := store.ParseHolding(a.edit.bought.Peek(), a.edit.paid.Peek())
	if err != nil {
		return store.Holding{}, false
	}
	h, err := a.data.Holdings[a.edit.held].Add(more)
	return h, err == nil
}

func (a *app) clearBought() {
	a.edit.bought.Set("")
	a.edit.paid.Set("")
}

// holdingFields is the dialog of a holding between its title and its buttons.
func (a *app) holdingFields(l look.Look, held, adding bool) {
	e, w := &a.edit, l.Words()
	if held && !l.Veiled && !a.look().Veiled {
		ui.Row().Children(func() {
			ui.Segmented(e.holdingWay, l.HoldingWays()...).Label(l.HoldingWay()).OnChange(func() {
				e.holdingNote.Set(nil) // it was of the other way
			})
		})
	}
	if !adding {
		ui.Text(w.Quantity).Style(muted)
		ui.TextInput(e.quantity).OnSubmit(a.saveHolding).Label(w.Quantity).Key("quantity").AutoFocus()
		ui.Text(w.Cost).Style(muted)
		ui.TextInput(e.cost).OnSubmit(a.saveHolding).Label(w.Cost).Key("cost")
		return
	}
	ui.Text(l.AddQuantity()).Style(muted)
	ui.TextInput(e.bought).OnSubmit(a.saveHolding).Label(l.AddQuantity()).Key("bought").AutoFocus()
	ui.Text(l.AddPrice()).Style(muted)
	ui.TextInput(e.paid).OnSubmit(a.saveHolding).Label(l.AddPrice()).Key("paid")
	ui.Text(l.FeeHint()).Style(muted)
	ui.Column().Style(s.Height(52), s.Gap(6), s.Shrink(0)).Children(func() {
		ui.Dynamic(func() {
			e.bought.Get()
			e.paid.Get()
			is, ok := a.bigger()
			if !ok {
				hint := l.AddHint()
				if strings.TrimSpace(e.bought.Peek()) != "" && strings.TrimSpace(e.paid.Peek()) != "" {
					hint = l.Error(store.ErrHolding)
				}
				ui.Text(hint).Style(muted)
				return
			}
			was := a.data.Holdings[e.held]
			line := func(name string, was, is float64) {
				ui.Row().Style(s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(name).Style(s.TextColor(s.Palette.TextMuted))
					ui.Text(l.Became(was, is)).Style(digits, s.FontWeight(s.Semibold))
				})
			}
			line(w.Quantity, was.Quantity, is.Quantity)
			line(w.Cost, was.Cost, is.Cost)
		})
	})
}

// summary is what the holdings have gained, at the prices shown.
func (a *app) summary() pnl.Summary {
	return pnl.Compute(a.saved.Get().Holdings, a.prices.Get(), a.rates.Get(), time.Now())
}

// totals is the two sums, when there is anything held. Veiled it is a count of
// what the filter chosen lists, under its name in the sidebar.
func (a *app) totals(l look.Look, filter string) {
	ui.Dynamic(func() {
		if l.Veiled {
			data := a.saved.Get()
			name, count := l.Words().All, len(data.Codes())
			if g, ok := group(filter, data); ok {
				name, count = l.Group(g, data.FundGroups[g].Name), len(data.FundGroups[g].Codes)
			} else if filter != "all" {
				name, count = l.MarketName(filter), len(shown(data, filter))
			}
			ui.Row().Style(s.Padding(0, 18, 8)).Children(func() {
				ui.Text(name+" "+strconv.Itoa(count)).Style(digits, s.FontWeight(s.Semibold))
			})
			return
		}
		if len(a.saved.Get().Holdings) == 0 {
			return
		}
		sum := a.summary()
		today, total, notes := l.Totals(sum)
		ui.Row().Style(across, s.GapX(14), s.GapY(2), s.Padding(0, 18, 8), s.Wrap(true)).Children(func() {
			ui.Text(today).Style(digits, s.FontWeight(s.Semibold))
			ui.Text(total).Style(digits)
			if notes != "" {
				ui.Text(notes).Style(muted)
			}
			if at := a.rates.Get().At; at != "" {
				ui.Text(l.RateAt(at)).Style(muted, digits)
			}
		})
	})
}

// holdingOf is the holding of the detail.
func (a *app) holdingOf(l look.Look, code string) {
	if l.Veiled || !quote.Holdable(code) {
		return
	}
	w := l.Words()
	h, held := a.layout.Get().Holdings[code]
	divider()
	ui.Column().Style(s.Padding(10, 0), s.Gap(6)).Children(func() {
		label := w.AddHolding
		if held {
			label = w.EditHolding
		}
		// The sums move with prices and rates; the button stays.
		ui.Dynamic(func() {
			if !held {
				return
			}
			it := a.summary().Items[code]
			line := func(name, value string, tone look.Tone) {
				ui.Row().Style(s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(name).Style(s.TextColor(s.Palette.TextMuted))
					ui.Text(value).Style(digits, s.TextColor(toned(tone)))
				})
			}
			line(w.Quantity, l.Own(h.Quantity), look.Plain)
			line(w.Cost, l.In(l.Own(h.Cost), it.Currency), look.Plain)
			if it.Missing != pnl.NoPrice {
				line(w.Worth, l.In(l.Amount(it.Value, 2), it.Currency), look.Plain)
				total, tone := l.Gain(it.Total)
				line(w.TotalGain, l.In(total, it.Currency), tone)
			}
			today, tone := l.Today(it)
			line(w.Today, today, tone)
			if basis := l.Basis(it); basis != "" {
				ui.Text(basis).Style(muted)
			}
		})
		ui.Row().Children(func() {
			ui.Button(label).Key("holding").OnClick(a.calm(func() { a.editHolding(code) })).Style(small)
		})
	})
}

// toggleTop puts code before the rest, or back.
func (a *app) toggleTop(code string) {
	a.save(func(d *store.Data) error {
		if i := slices.Index(d.Top, code); i >= 0 {
			d.Top = slices.Delete(d.Top, i, i+1)
		} else {
			d.Top = append(d.Top, code)
		}
		return nil
	})
}

func (a *app) pin(code string) {
	a.showTitle()
	a.save(func(d *store.Data) error { d.MenuBar = code; return nil })
}

// searchChanged looks up what is typed once typing pauses.
func (a *app) searchChanged() {
	e := &a.edit
	e.seq++
	seq, query := e.seq, strings.TrimSpace(e.query.Peek())
	e.matches.Set(nil)
	e.note.Set(nil)
	if code := quote.Futures(query); code != "" {
		e.matches.Set([]quote.Match{{Code: code}})
		return
	}
	if query == "" {
		return
	}
	time.AfterFunc(searchPause, func() {
		a.onMain(func() {
			if seq != e.seq {
				return
			}
			go func() {
				matches, err := a.quotes.Find(query)
				a.onMain(func() { a.searched(seq, matches, err) })
			}()
		})
	})
}

// searched shows the answer to a query, unless another was typed since.
func (a *app) searched(seq int, matches []quote.Match, err error) {
	switch {
	case seq != a.edit.seq:
		return
	case err != nil:
		a.edit.note.Set(saying(err))
	case len(matches) == 0:
		a.edit.note.Set(func(l look.Look) string { return l.Words().NotFound })
	default:
		a.edit.matches.Set(matches)
	}
	a.wake()
}

func (a *app) clearSearch() {
	a.edit.seq++
	a.edit.query.Set("")
	a.edit.matches.Set(nil)
}

func (a *app) addStock(m quote.Match) {
	// Futures are added by the code typed, which nothing has checked.
	if m.Name != "" || look.Market(m.Code) != "futures" {
		a.add(m)
		return
	}
	a.edit.note.Set(func(l look.Look) string { return l.Searching() })
	seq := a.edit.seq
	go func() {
		known := a.quotes.Known(m.Code)
		a.onMain(func() { a.checked(seq, m, known) })
	}()
}

// checked adds a code the source answered for, unless another was typed.
func (a *app) checked(seq int, m quote.Match, known bool) {
	switch {
	case seq != a.edit.seq:
		return
	case known:
		a.add(m)
	default:
		a.edit.note.Set(func(l look.Look) string { return l.NotAnswered() })
	}
	a.wake()
}

func (a *app) add(m quote.Match) {
	added := a.change(func(d *store.Data) error {
		if err := d.AddStock(m.Code); err != nil {
			return err
		}
		if market := look.Market(m.Code); m.Abbr != "" && d.Aliases[m.Code] == "" && (market == "a" || market == "hk") {
			// A name the search gave badly only loses the abbreviation.
			_ = d.SetAlias(m.Code, look.Unique(m.Code, m.Abbr, d.Aliases))
		}
		return nil
	})
	if added {
		a.clearSearch()
	}
}

// addFund adds to group g, making one if there is none.
func (a *app) addFund(g int, code string) {
	added := a.change(func(d *store.Data) error {
		if len(d.FundGroups) == 0 {
			if err := d.AddGroup(look.DefaultGroup()); err != nil {
				return err
			}
		}
		return d.AddFund(g, code)
	})
	if added {
		a.clearSearch()
	}
}

func (a *app) newGroup() {
	a.askName("", func(w look.Words) string { return w.GroupName }, func(name string) {
		a.change(func(d *store.Data) error { return d.AddGroup(name) })
	})
}

func (a *app) openSettings() {
	e := &a.edit
	e.appearance.Set(0)
	if a.data.Plain {
		e.appearance.Set(1)
	}
	e.protect.Set(!a.data.Unprotected)
	e.alerting.Set(!a.data.Alerts.Off)
	hide, _ := ui.ParseKeyShortcut(keyOr(a.data.HideKey, hideKey))
	toggle, _ := ui.ParseKeyShortcut(keyOr(a.data.LookKey, lookKey))
	show, _ := ui.ParseKeyShortcut(keyOr(a.data.ShowKey, showKey))
	e.hideKey.Set(hide)
	e.lookKey.Set(toggle)
	e.showKey.Set(show)
	prev, _ := ui.ParseKeyShortcut(keyOr(a.data.PrevKey, prevKey))
	next, _ := ui.ParseKeyShortcut(keyOr(a.data.NextKey, nextKey))
	e.prevKey.Set(prev)
	e.nextKey.Set(next)
	e.mode.Set(max(0, slices.Index(modes, a.data.Mode)))
	e.tones.Set(max(0, slices.Index(tones, a.data.Tones)))
	e.pinned.Set(a.data.Pinned)
	e.quiet.Set(a.data.QuietClosed)
	e.indexes.Set(!a.data.NoMarket)
	e.opacity.Set(float64(100 - a.data.Faded()))
	e.atLogin.Set(mygo.App.OpenAtLogin())
	e.loginNote.Set(nil)
	e.updateNote.Set(nil)
	e.logNote.Set(nil)
	e.backupNote.Set(nil)
	e.autoCheck.Set(!a.data.NoUpdateCheck)
	e.settings.Set(true)
}

// applySettings takes what the settings dialog holds.
func (a *app) applySettings() {
	e := &a.edit
	e.settings.Set(false)
	wasPlain := a.data.Plain
	a.save(func(d *store.Data) error {
		d.Alerts.Off = !e.alerting.Peek()
		plain := e.appearance.Peek() == 1
		d.Hint = d.Hint && plain == d.Plain
		d.Plain = plain
		d.Unprotected = !e.protect.Peek()
		d.ShowKey = e.showKey.Peek().Accelerator()
		d.HideKey = e.hideKey.Peek().Accelerator()
		d.LookKey = e.lookKey.Peek().Accelerator()
		// A default left alone stays unset: only keys chosen by hand are
		// told of when taken.
		chosen := func(k *ui.Signal[ui.KeyShortcut], fallback string) string {
			if v := k.Peek().Accelerator(); v != fallback {
				return v
			}
			return ""
		}
		d.PrevKey = chosen(e.prevKey, prevKey)
		d.NextKey = chosen(e.nextKey, nextKey)
		return nil
	})
	a.applyLook()
	if wasPlain && a.look().Veiled {
		mygo.ClearNotifications()
	}
	a.applyProtection()
	if a.tray != nil {
		a.registerShortcuts()
	}
}

// unapplied reports whether the settings hold what Done has yet to take.
func (a *app) unapplied() bool {
	e := &a.edit
	key := func(k *ui.Signal[ui.KeyShortcut], stored, fallback string) bool {
		was, _ := ui.ParseKeyShortcut(keyOr(stored, fallback))
		return k.Peek() != was
	}
	return e.appearance.Peek() == 1 != a.data.Plain || e.protect.Peek() == a.data.Unprotected ||
		e.alerting.Peek() == a.data.Alerts.Off || key(e.showKey, a.data.ShowKey, showKey) ||
		key(e.hideKey, a.data.HideKey, hideKey) || key(e.lookKey, a.data.LookKey, lookKey) ||
		key(e.prevKey, a.data.PrevKey, prevKey) || key(e.nextKey, a.data.NextKey, nextKey)
}

// updateRows are the version, where an update stands, and the daily check.
func (a *app) updateRows(l look.Look, row func(label, note string, control func())) {
	e := &a.edit
	ui.Dynamic(func() {
		v := a.upd.Get()
		running := mygo.App.Version()
		status := l.UpdateStatus(v.State, v.Version, running, v.Percent, runtime.GOOS == "windows")
		row(l.VersionLine(running), status, func() {
			button := func(label string, fn func()) {
				ui.Button(label).Key("update").Disabled(fn == nil).OnClick(func() {
					if fn != nil {
						fn()
					}
				}).Style(small)
			}
			switch v.State {
			case updates.Misplaced, updates.NoAccess:
			case updates.Checking:
				button(l.CheckNow(), nil)
			case updates.Available:
				button(l.UpdateNow(), a.download)
			case updates.Downloading:
				button(l.UpdateNow(), nil)
			case updates.Ready:
				button(l.RestartNow(), a.restart)
			case updates.CheckFailed:
				button(l.RetryNow(), func() { a.checkUpdate(true) })
			case updates.UpdateFailed:
				button(l.RetryNow(), a.download)
			default:
				button(l.CheckNow(), func() { a.checkUpdate(true) })
			}
		})
		if label, url := updateLink(l, v); label != "" {
			ui.Link(label, url).Key("update-link").Style(s.FontSize(11.5))
		}
	})
	ui.Dynamic(func() {
		if n := e.updateNote.Get(); n != nil {
			ui.Text(n(l)).Style(muted)
		}
	})
	row(l.AutoCheck(), l.AutoCheckNote(), func() {
		// Where no update can be taken none is looked for.
		ui.Switch(e.autoCheck, "").Label(l.AutoCheck()).Disabled(a.updating.place != updates.Fine).OnChange(func() {
			a.save(func(d *store.Data) error { d.NoUpdateCheck = !e.autoCheck.Peek(); return nil })
		})
	})
}

// modes are the choices of light and dark, the system's first.
var modes = []string{"", "light", "dark"}

// setOpenAtLogin asks the system, and shows what it says, not what was asked.
func (a *app) setOpenAtLogin() {
	e := &a.edit
	err := mygo.App.SetOpenAtLogin(e.atLogin.Peek())
	e.atLogin.Set(mygo.App.OpenAtLogin())
	if err != nil {
		e.loginNote.Set(func(l look.Look) string { return l.LoginFailed(err) })
		return
	}
	e.loginNote.Set(nil)
}

// settingsDialog groups the settings. The theme, light or dark, the panel and
// opening at login take effect as they are set; the rest on Done.
func (a *app) settingsDialog(l look.Look) {
	e := &a.edit
	w := l.Words()
	ui.Dialog(e.settings, func(panel ui.Element) {
		panel.Label(w.Settings).Style(s.Width(380), s.Gap(12))
		ui.Text(w.Settings).Style(s.FontWeight(s.Semibold))
		// The rest of the window's height, around the title and the buttons.
		size := ui.Current().Size()
		tall := s.Dynamic(func() s.Attr { return s.MaxHeight(max(320, size.Get().Height-170)) })
		ui.ScrollView().Label(w.Settings).Style(tall).Children(func() {
			ui.Column().Style(s.Gap(10), s.Padding(0, 18, 0, 0)).Children(func() {
				heading := func(text string) {
					ui.Text(text).Style(muted, s.FontWeight(s.Medium), s.Padding(6, 0, 0))
				}
				row := func(label, note string, control func()) {
					ui.Row().Style(across, s.Justify(s.SpaceBetween), s.Shrink(0)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(label)
							if note != "" {
								ui.Text(note).Style(muted)
							}
						})
						control()
					})
				}
				if a.account.client != nil && a.guided(l) {
					heading(l.AccountHeading())
					a.accountCard(l)
					a.syncRows(l)
				}
				heading(w.LookSection)
				row(w.View, "", func() { ui.Segmented(e.appearance, w.Veiled, w.Real).Label(w.View) })
				row(w.ColorMode, "", func() {
					ui.Segmented(e.mode, w.Auto, w.Light, w.Dark).Label(w.ColorMode).OnChange(func() {
						a.save(func(d *store.Data) error { d.Mode = modes[e.mode.Peek()]; return nil })
						a.applyMode()
					})
				})
				// Veiled nothing has such a color, and the row would tell of it.
				if !l.Veiled {
					row(w.Tones, "", func() {
						ui.Segmented(e.tones, w.ToneNames[:]...).Label(w.Tones).OnChange(func() {
							a.save(func(d *store.Data) error { d.Tones = tones[e.tones.Peek()]; return nil })
						})
					})
					row(l.MarketHead(), "", func() {
						ui.Switch(e.indexes, "").Label(l.MarketHead()).OnChange(func() {
							a.save(func(d *store.Data) error { d.NoMarket = !e.indexes.Peek(); return nil })
						})
					})
				}
				ui.Text(w.Theme)
				ui.Dynamic(func() { a.themeCards(w) })
				heading(w.Floating)
				row(w.KeepOnTop, w.KeepOnTopNote, func() {
					ui.Switch(e.pinned, "").Label(w.KeepOnTop).OnChange(func() { a.setPinned(e.pinned.Peek(), false) })
				})
				row(w.Opacity, w.OpacityNote, func() {
					ui.Slider(e.opacity, 100-store.MaxFade, 100).Label(w.Opacity).Style(s.Width(110)).OnChange(func() {
						e.opacity.Set(math.Round(e.opacity.Peek()))
						a.setFade(100 - int(e.opacity.Peek()))
					})
					ui.Dynamic(func() {
						ui.Text(strconv.Itoa(int(e.opacity.Get()))+"%").Style(digits, s.Width(38), s.TextAlign(s.End))
					})
				})
				// Only macOS has a title beside the icon.
				if look.Mac {
					heading(w.MenuBar)
					row(w.QuietClosed, "", func() {
						ui.Switch(e.quiet, "").Label(w.QuietClosed).OnChange(func() {
							a.save(func(d *store.Data) error { d.QuietClosed = e.quiet.Peek(); return nil })
						})
					})
				}
				heading(w.Shortcuts)
				row(w.ShowKey, "", func() { ui.ShortcutRecorder(e.showKey).Label(w.ShowKey) })
				row(w.HideKey, "", func() { ui.ShortcutRecorder(e.hideKey).Label(w.HideKey) })
				row(w.LookKey, "", func() { ui.ShortcutRecorder(e.lookKey).Label(w.LookKey) })
				row(w.StepKeys, "", func() {
					// Two share the line of one: narrower, or the label is squeezed.
					ui.ShortcutRecorder(e.prevKey).Label(w.PrevCode).Style(s.Width(92), s.MinWidth(0))
					ui.ShortcutRecorder(e.nextKey).Label(w.NextCode).Style(s.Width(92), s.MinWidth(0))
				})
				heading(w.General)
				a.updateRows(l, row)
				hide, _ := ui.ParseKeyShortcut(keyOr(a.saved.Peek().HideKey, hideKey))
				row(w.Protect, l.ProtectNote(hide.String()), func() { ui.Switch(e.protect, "").Label(w.Protect) })
				row(w.AtLogin, "", func() { ui.Switch(e.atLogin, "").Label(w.AtLogin).OnChange(a.setOpenAtLogin) })
				ui.Dynamic(func() {
					if n := e.loginNote.Get(); n != nil {
						ui.Text(n(l)).Style(muted)
					}
				})
				row(l.AlertRules(), "", func() { ui.Switch(e.alerting, "").Label(l.AlertRules()) })
				heading(l.DataHeading())
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button(l.ExportBackup()).Key("export-backup").OnClick(a.exportBackup).Style(small)
					ui.Button(l.RestoreEntry()).Key("open-restore").OnClick(a.openRestore).Style(small)
				})
				ui.Text(l.BackupWarning()).Style(muted)
				ui.Dynamic(func() {
					if n := e.backupNote.Get(); n != nil {
						ui.Text(n(l)).Style(muted)
					}
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button(l.ImportEntry()).Key("open-import").OnClick(a.openImport).Style(small)
					ui.Button(w.ExportLogs).Key("export-logs").OnClick(a.exportLogs).Style(small)
				})
				ui.Dynamic(func() {
					if n := e.logNote.Get(); n != nil {
						ui.Text(n(l)).Style(muted)
					}
				})
				a.comparison(l)
			})
		})
		ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(w.Cancel).OnClick(func() { e.settings.Set(false) })
			ui.Button(w.Done).Key("done").OnClick(a.applySettings)
		})
	})
}

// themeCards are the themes, each a swatch of its own colors and a name.
func (a *app) themeCards(w look.Words) {
	chosen := themeName(a.layout.Get().Theme)
	ui.Row().Style(s.Gap(8), s.Shrink(0)).Children(func() {
		for i, name := range themeNames {
			card := ui.ButtonBase().Key("theme-"+name).Label(w.Themes[i]).Checked(name == chosen).
				Style(s.Direction(s.Vertical), s.Align(s.Center), s.Gap(4), s.Padding(5), s.Grow(1), s.Width(0), s.Radius(7), s.BorderWidth(1.5), s.BorderColor(colorLine))
			if name == chosen {
				card.Style(s.BorderColor(colorAccent))
			}
			card.Children(func() {
				p := palettes[name]
				ui.Row().Style(s.Width(s.Fill), s.Height(18), s.Radius(3), s.Overflow(s.Clip)).Children(func() {
					for _, c := range []string{p[0].win, p[0].acc, p[1].win} {
						ui.Box().Style(s.Grow(1), s.Height(s.Fill), s.Background(s.Hex(c)))
					}
				})
				ui.Text(w.Themes[i]).Style(s.FontSize(11.5))
			})
			card.OnClick(func() { a.save(func(d *store.Data) error { d.Theme = name; return nil }) })
		}
	})
}

// openImport previews VS Code's own settings file, or has one picked.
func (a *app) openImport() {
	a.edit.settings.Set(false)
	if err := a.data.Broken; err != nil {
		a.edit.note.Set(saying(err))
		return
	}
	if _, err := os.Stat(a.settingsPath); err != nil {
		a.pickImport()
		return
	}
	a.loadImport(a.settingsPath)
}

func (a *app) pickImport() {
	options := mygo.OpenDialogOptions{Parent: a.window}
	if a.settingsPath != "" {
		options.DefaultPath = filepath.Dir(a.settingsPath)
	}
	// Dialog.Open waits for the main thread, so it is not called on it.
	a.picking = true
	go func() {
		paths, err := askOpen(options)
		refused := len(paths) > 0 && a.protected(paths[0])
		a.onMain(func() {
			a.picking = false
			if err != nil {
				log.Print(err)
			}
			switch {
			case refused:
				a.edit.plan.Set(nil)
				a.edit.importNote.Set(look.Look.PathRefused)
				a.edit.importing.Set(true)
				a.wake()
			case len(paths) > 0:
				a.loadImport(paths[0])
			}
		})
	}()
}

// exportLogs puts the logs in a file of the user's choosing.
func (a *app) exportLogs() {
	options := mygo.SaveDialogOptions{Parent: a.window, DefaultPath: "probelet-logs.txt"}
	// As pickImport: the dialog waits for the main thread.
	a.picking = true
	dir, version := a.logDir, mygo.App.Version()
	go func() {
		path, err := askSave(options)
		refused := err == nil && a.protectedSave(path)
		if err == nil && path != "" && !refused {
			err = logs.Export(path, dir, version)
		}
		a.onMain(func() {
			a.picking = false
			a.edit.logNote.Set(nil)
			if refused {
				a.edit.logNote.Set(look.Look.PathRefused)
			}
			if err != nil {
				log.Print(err)
				a.edit.logNote.Set(func(l look.Look) string { return l.NotExported(err) })
			}
			a.wake()
		})
	}()
}

// loadImport reads path, which is never written, into a preview.
func (a *app) loadImport(path string) {
	e := &a.edit
	plan, err := vscode.Load(path)
	if err != nil {
		e.plan.Set(nil)
		e.importNote.Set(saying(err))
	} else {
		plan.Unlisted(a.data.Data)
		e.takeHeld.Set(!plan.Newer)
		e.plan.Set(&plan)
		e.importNote.Set(nil)
	}
	e.importing.Set(true)
	a.wake()
}

// applyImport replaces the data with the previewed, keeping a copy first.
func (a *app) applyImport() {
	e := &a.edit
	plan := e.plan.Peek()
	if plan == nil {
		return
	}
	err := a.replace("import", func(d *store.Data) { plan.Apply(d, e.takeHeld.Peek()) })
	if err != nil {
		e.importNote.Set(func(l look.Look) string { return l.NotSaved(err) })
		return
	}
	e.importing.Set(false)
}

func (a *app) importDialog(l look.Look) {
	e := &a.edit
	w := l.Words()
	ui.Dialog(e.importing, func(panel ui.Element) {
		panel.Label(l.ImportTitle()).Style(s.Width(420), s.Gap(10))
		ui.Text(l.ImportTitle()).Style(s.FontWeight(s.Semibold))
		ui.Dynamic(func() {
			plan := e.plan.Get()
			if n := e.importNote.Get(); n != nil {
				ui.Text(n(l))
			}
			if plan == nil {
				return
			}
			ui.ScrollView().Style(s.MaxHeight(260)).Children(func() {
				held, rules := plan.Lost(a.data.Data, e.takeHeld.Get())
				for _, line := range append(l.Preview(*plan, held, rules), l.Skipped(plan.Skipped)...) {
					ui.Text(line).Style(s.Padding(2, 0))
				}
			})
			if plan.Newer {
				ui.Row().Style(across, s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text(l.TakeHoldings())
					ui.Switch(e.takeHeld, "").Label(l.TakeHoldings())
				})
			}
		})
		ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(l.ChooseFile()).Key("choose").OnClick(a.pickImport)
			ui.Spacer()
			ui.Button(w.Cancel).OnClick(func() { e.importing.Set(false) })
			ui.Dynamic(func() {
				ui.Button(l.ImportNow()).Key("import").Disabled(e.plan.Get() == nil).OnClick(a.applyImport)
			})
		})
	})
}

func (a *app) problemBanner(l look.Look) {
	ui.Dynamic(func() {
		style := s.Of(s.FontSize(12), s.Padding(4, 16))
		for _, p := range []say{a.problem.Get(), a.taken.Get()} {
			if p != nil {
				ui.Text(p(l)).Style(style, s.FontWeight(s.Medium))
			}
		}
		if a.muted.Get() {
			ui.Text(l.NotificationsOff()).Style(style)
		}
		// The problem changes when the data file is restored.
		if a.problem.Get() != nil && a.data.Broken != nil {
			where := l.BackupAt(a.data.Backup())
			if _, err := os.Stat(a.data.Backup()); err == nil && !a.data.Restorable() &&
				(errors.Is(a.data.Broken, store.ErrDamaged) || errors.Is(a.data.Broken, store.ErrMissing)) {
				where = l.BackupUnreadable(a.data.Backup())
				// The file beside a bad copy is in the way as well.
				if errors.Is(a.data.Broken, store.ErrDamaged) {
					where = l.BackupUnreadable(filepath.Join(a.data.Dir(), "data.json") + " + " + a.data.Backup())
				}
			}
			ui.Text(where).Style(style)
			if a.data.Restorable() {
				ui.Row().Style(s.Padding(2, 16)).Children(func() {
					ui.Button(l.Restore()).Key("restore").OnClick(a.restore).Style(small)
				})
			}
		}
	})
}

// status is where the newest data is from and when.
// brief leaves out that a value is estimated, for where there is no room.
func (a *app) status(l look.Look, brief bool) {
	ui.Dynamic(func() {
		var newest quote.Quote
		for _, q := range a.prices.Get() {
			if !q.DateOnly && q.Time.After(newest.Time) {
				newest = q
			}
		}
		ui.Row().Style(across, s.Gap(6)).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(colorAccent))
			if brief {
				newest.Estimated = false
			}
			ui.Text(l.Status(newest)).Style(muted, digits, oneRow)
		})
	})
}

func nav(key, label string, count int, on bool, pick func()) ui.Element {
	// -1 is a count not had yet.
	style := s.Of(across, s.Width(s.Fill), s.Padding(6, 8), s.Radius(6))
	if on {
		style = s.Of(style, s.Background(colorSel), s.FontWeight(s.Medium))
	}
	// Not Selected, which the theme paints in the accent.
	b := ui.ButtonBase().Key("nav-" + key).Label(label).Checked(on).Style(style)
	b.Children(func() {
		ui.Text(label).Style(s.Grow(1), oneRow)
		if count >= 0 {
			ui.Text(strconv.Itoa(count)).Style(muted, digits)
		}
	})
	return b.OnClick(pick)
}

// textButton is a button that reads as a line of the sidebar.
func textButton(key, label string, pick func()) {
	b := ui.ButtonBase().Key(key).Label(label).Style(across, s.Width(s.Fill), s.Padding(5, 8), s.Radius(6), s.Hover(s.Background(colorSel)))
	b.Children(func() { ui.Text(label).Style(s.Grow(1), muted) })
	b.OnClick(pick)
}

func (a *app) sidebar(c *ui.Context, l look.Look, data store.Data, filter string) {
	w := l.Words()
	pick := func(f string) func() {
		return func() { a.pickFilter(f, c.Size().Peek().Width >= wideEnough) }
	}
	heading := func(text string) {
		ui.Text(text).Style(muted, s.FontWeight(s.Medium), s.Padding(12, 8, 4))
	}
	top := max(14, c.TitleBar().Get().Height-6)
	ui.Column().Style(s.Width(sideWidth), s.Shrink(0), s.Height(s.Fill), s.Padding(top, 10, 10), s.Background(colorSide)).Children(func() {
		reviewing := a.reviewing()
		if reviewing {
			filter = "" // none of the lists is on show
		}
		nav("all", w.All, len(data.Codes()), filter == "all", pick("all"))
		if data.Plain {
			ui.Dynamic(func() {
				count := -1
				if a.reviews.loaded.Get() {
					count = len(a.reviews.list.Get())
				}
				nav("reviews", l.ReviewWords().Title, count, reviewing, a.showReviews)
			})
		}
		heading(w.Stocks)
		for _, m := range look.Markets {
			nav(m, l.MarketName(m), len(shown(data, m)), filter == m, pick(m))
		}
		heading(w.Funds)
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			for g, fg := range data.FundGroups {
				key := "g" + strconv.Itoa(g)
				nav(key, l.Group(g, fg.Name), len(fg.Codes), filter == key, pick(key)).ContextMenu(func(m *ui.Menu) {
					m.Item(w.Rename).OnClick(a.current(func() { a.renameGroup(g, fg.Name) }))
					m.Item(w.DeleteGroup).Disabled(len(fg.Codes) > 0).OnClick(a.current(func() {
						a.pickFilter("all", c.Size().Peek().Width >= wideEnough)
						a.change(func(d *store.Data) error { return d.RemoveGroup(g) })
					}))
				})
			}
			textButton("new-group", w.NewGroup, a.newGroup)
		})
		ui.Dynamic(func() {
			a.upd.Get()
			if label, fn := a.updateAction(l); label != "" {
				if fn == nil {
					ui.Text(label).Style(muted, s.Padding(5, 8))
				} else {
					textButton("update-line", label, fn)
				}
			}
		})
		a.status(l, l.Veiled)
		a.settingsEntry(l)
	})
}

// item is one row of the list, comparable so that only changed ones are
// made again.
type item struct {
	Code   string
	Row    look.Row
	Pinned bool
	Points int
	Last   float64
	Narrow bool   // beside a chart, which takes the room of two columns
	Gain   string // of today, for a holding
	Tone   look.Tone
	Owned  bool // anything is, which gives every row the column
	Shown  bool // in the panels
	Marked bool // not all of them are, so say which
	Top    bool // before the rest
}

// itemOf is what the row of code shows.
func (a *app) itemOf(l look.Look, code string, shape listShape) item {
	data := a.saved.Get()
	picked := data.PanelCodes()
	in := slices.Contains(picked, code)
	it := item{Code: code, Row: l.Row(quoteOf(a.prices.Get(), code), data.Aliases[code]), Pinned: code == data.MenuBar, Owned: !shape.noGain && !l.Veiled && len(data.Holdings) > 0, Narrow: shape.tight, Shown: in, Marked: in && len(picked) < len(data.Codes()), Top: slices.Contains(data.Top, code)}
	if p := a.series.Get()[code].Prices; len(p) > 0 {
		it.Points, it.Last = len(p), p[len(p)-1]
	}
	if held, ok := a.summary().Items[code]; ok {
		it.Gain, it.Tone = l.Today(held)
	}
	return it
}

// columns lays out a row of the list. gain is nil without holdings.
func (a *app) columns(name, trend, price, change, gain func()) {
	ui.Row().Style(across, s.Padding(0, 18)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(name)
		if trend != nil {
			ui.Row().Style(s.Width(84), s.Shrink(0)).Children(trend)
		}
		ui.Row().Style(s.Width(92), s.Shrink(0), s.Justify(s.End)).Children(price)
		ui.Row().Style(s.Width(64), s.Shrink(0), s.Justify(s.End)).Children(change)
		if gain != nil {
			ui.Row().Style(s.Width(112), s.Shrink(0), s.Justify(s.End)).Children(gain)
		}
	})
}

func (a *app) list(l look.Look, filter string, shape func() listShape) {
	w := l.Words()
	head := func(text string) func() {
		return func() { ui.Text(text).Style(muted) }
	}
	ui.Column().Style(s.Padding(5, 0)).Children(func() {
		ui.Dynamic(func() {
			var gain func()
			narrow := shape().tight
			if !shape().noGain && !l.Veiled && len(a.layout.Get().Holdings) > 0 {
				gain = head(w.Today)
			}
			trend := head(w.Trend)
			if narrow {
				trend = nil
			}
			a.columns(head(w.Name), trend, head(w.Price), func() { a.sortHead(l) }, gain)
		})
	})
	divider()
	ui.Dynamic(func() {
		switch {
		case len(shown(a.layout.Get(), filter)) > 0:
		case filter == "all" && a.emptyEntry(l):
		case filter == "crypto" && !l.Veiled:
			a.coinsToAdd(l)
		default:
			ui.Text(w.NoneYet).Style(muted, s.Padding(18))
		}
	})
	// The rows are of codes alone, and only what is in them follows the
	// quotes: a row made anew between press and release loses the click.
	codes := func() []string {
		data := a.layout.Get()
		return a.arrange(shown(data, filter), data.Top, a.by.Get())
	}
	// A list is made for each order, and starts at its top unless a drag made
	// it.
	ui.DynamicOn(a.by.Get, func(by int) { a.rows(l, filter, shape, codes, by) })
}

func (a *app) rows(l look.Look, filter string, shape func() listShape, codes func() []string, by int) {
	w := l.Words()
	a.sort.lists++
	ui.OnCleanup(func() { a.sort.lists, a.sort.inside = a.sort.lists-1, false })
	// A drop made by writing keeps the next list where this one is scrolled.
	at := a.keptScroll
	if at == nil {
		at = ui.NewScrollState()
	}
	a.keptScroll = nil
	// MyGo tells a list by a number it uses again: a drop from the list this
	// one took the place of must not pass for one of its own.
	lifted := false
	var liftedFrom int // the lists the drag began on
	// Quotes may have come while the list was put away.
	fresh := true
	ui.AfterFrame(func() {
		if fresh {
			fresh = false
			a.retry(&a.sort)
		}
	})
	// The arrows move the mark without a click.
	ui.Watch(a.edit.selected.Get, func(code, _ string) {
		if code != a.edit.opened.Peek() {
			a.touch()
		}
	})
	list := ui.List(codes, func(code string) string { return code }, func(code string, r ui.ListRow) {
		r.Element().ContextMenu(func(m *ui.Menu) {
			a.touch()
			i := slices.Index(project(shown(a.data.Data, filter), nil, a.data.Top, 0), code)
			from, _, part := movable(a.data.Data, filter, code)
			top, fixed := slices.Contains(a.data.Top, code), !slices.Contains(part, code)
			if a.data.Plain {
				m.Item(l.ReviewWords().Today).OnClick(a.current(func() { a.addToday(code) }))
				m.Separator()
			}
			m.Item(l.Top(top)).OnClick(a.current(func() { a.toggleTop(code) }))
			m.Item(w.Pin).Disabled(code == a.data.MenuBar).OnClick(a.current(func() { a.pin(code) }))
			m.Item(w.ShowInPanel).Checked(slices.Contains(a.data.PanelCodes(), code)).OnClick(a.current(func() { a.pick(code) }))
			m.Separator()
			if by != 0 {
				m.Item(l.ManualOrder()).OnClick(a.current(func() { a.setSort("hand") }))
			} else {
				m.Item(w.MoveUp).Disabled(fixed || i <= from).OnClick(a.current(func() { a.move(filter, []int{i}, i-1) }))
				m.Item(w.MoveDown).Disabled(fixed || i+1 >= from+len(part)).OnClick(a.current(func() { a.move(filter, []int{i}, i+2) }))
			}
			m.Item(w.Rename).OnClick(a.current(func() { a.rename(code) }))
			if a.guided(l) && a.keptCode(code) {
				m.Item(l.ResumeSync()).OnClick(a.current(a.owned(func() {
					a.syncDo(func() {
						if err := a.resumeKept(code); err != nil {
							a.failed(err)
						}
					})
				})))
			}
			m.Separator()
			m.Item(w.Remove).OnClick(a.current(func() { a.remove(filter, code) }))
		})
		r.Element().Style(s.Hover(s.Background(colorSel))).OnClick(func() { a.tap(code) })
		// The list marks a row as the press begins, clicked or not in the end.
		press := a.rowHold(&a.sort.pressed, &a.sort.presser)
		lift := a.rowHold(&a.sort.held, &a.sort.lifter)
		r.Element().OnPress(func(down bool) {
			a.touch()
			press(down)
			if !down {
				a.edit.selected.Set(a.edit.opened.Peek())
			}
		})
		// The order holds still until the drag ends, which is told before the
		// drop: nothing is taken here, only tried once the time has passed.
		r.Element().OnDragging(func(on bool) {
			if on {
				lifted = true
				lift(true)
				liftedFrom = a.swapped.Peek()
				return
			}
			a.touch()
			lift(false)
			a.retry(&a.sort)
		})
		made := ui.NewMemo(func() item { return a.itemOf(l, code, shape()) })
		ui.DynamicOn(made.Get, func(it item) {
			var gain func()
			if it.Owned && !it.Narrow {
				gain = func() { ui.Text(it.Gain).Style(digits, s.NoWrap(true), s.TextColor(toned(it.Tone))) }
			}
			var trend func()
			if !it.Narrow {
				trend = func() { spark(a.series.Peek()[code], it.Row.Line, 84) }
			}
			ui.Column().Style(s.Padding(7, 0)).Children(func() {
				a.columns(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
						ui.Text(it.Row.Name).Style(oneRow, s.FontWeight(s.Medium))
						if it.Top {
							topMark(l.Topped())
						}
						if it.Marked {
							windowMark(w.InPanel)
						}
					})
					ui.Text(it.Row.Sub).Style(oneRow, muted)
				}, trend, func() {
					ui.Text(it.Row.Price).Style(digits, s.NoWrap(true))
				}, func() {
					ui.Text(it.Row.Change).Style(digits, s.NoWrap(true), s.TextColor(toned(it.Row.Tone)))
				}, gain)
			})
		})
	}).SelectionColor(colorSel).Select(a.edit.selected).OnActivate(a.tap)
	list.Reorder(func(rows []int, to int) {
		if lifted && liftedFrom == a.swapped.Peek() {
			a.keptScroll = at
			if !a.move(filter, rows, to) {
				a.keptScroll = nil
			}
		}
		a.edit.selected.Set(a.edit.opened.Peek()) // the drag marked its row
	})
	list.TrackScroll(at)
	list.Label(w.List).Style(s.Grow(1), s.MinHeight(0)).OnHover(func(in bool) {
		a.sort.inside = in
		if !in {
			a.retry(&a.sort)
		}
	})
}

// filterOf is filter, or "all" once what it names is gone.
func filterOf(data store.Data, filter string) string {
	if _, ok := group(filter, data); !ok && !slices.Contains(look.Markets, filter) {
		return "all"
	}
	return filter
}

// listed is the codes under the filter chosen.
func (a *app) listed() []string {
	return a.arrange(a.inMain(), a.data.Top, direction(a.data.Sort))
}

// detailCode is what the detail is of: the code opened if the filter lists
// it, else "".
func detailCode(data store.Data, filter, opened string) string {
	if slices.Contains(shown(data, filter), opened) {
		return opened
	}
	return ""
}

// openCode shows the detail of code.
func (a *app) openCode(code string) {
	a.edit.hover.Set(-1)
	a.edit.opened.Set(code)
	a.edit.selected.Set(code)
	a.touch()
}

// closeDetail leaves the list alone on show.
func (a *app) closeDetail() {
	a.edit.opened.Set("")
	a.edit.selected.Set("")
	a.edit.noList.Set(false)
	a.touch()
	a.wantCandles("", live)
	a.wantFacts("")
	a.wantNotices("")
}

// tap is a click on a row, or Enter: it opens the detail, or closes the one
// of that row. It is heard as the button is let go of, not as the list marks
// the row, so that dragging one to reorder opens nothing.
func (a *app) tap(code string) {
	e := &a.edit
	now := a.now()
	twice := code == e.tapped && now.Sub(e.tappedAt) < doubleClick
	e.tapped, e.tappedAt = code, now
	switch {
	case twice:
	case code == e.opened.Peek():
		a.closeDetail()
	default:
		a.openCode(code)
	}
}

// justTapped is whether a click may still be the second of a double click on
// a row, landing on what has taken the list's place.
func (a *app) justTapped() bool { return a.now().Sub(a.edit.tappedAt) < doubleClick }

// settle keeps the detail on something listed once the lists have changed. at
// is where its code was.
func (a *app) settle(at int) {
	code := a.edit.opened.Peek()
	if code == "" {
		return
	}
	codes := a.listed()
	switch {
	case slices.Contains(codes, code):
	case a.edit.noList.Peek() && len(codes) > 0:
		a.openCode(codes[max(0, min(at, len(codes)-1))])
	default:
		a.closeDetail()
	}
}

// pickFilter lists what f names. A detail beside a list stays if the list has
// it; with the list put away the first takes its place; in a narrow window
// the list comes back.
func (a *app) pickFilter(f string, wide bool) {
	e := &a.edit
	a.leaveReviews()
	e.filter.Set(f)
	a.resort()
	e.hover.Set(-1)
	switch codes := a.listed(); {
	case e.opened.Peek() == "":
	case !wide:
		a.closeDetail()
	case slices.Contains(codes, e.opened.Peek()):
	case e.noList.Peek() && len(codes) > 0:
		a.openCode(codes[0])
	default:
		a.closeDetail()
	}
}

// around opens the code before or after the one opened, going around.
func (a *app) around(by int) {
	codes := a.listed()
	if i := slices.Index(codes, a.edit.opened.Peek()); i >= 0 {
		a.openCode(codes[(i+by+len(codes))%len(codes)])
	}
}

// A detail with the window to itself beside the sidebar puts the figures and
// the holding side by side; one beside the list has a button to close it.
func (a *app) detail(l look.Look, filter string, width float32, alone bool) {
	w := l.Words()
	// A click is lost, and the focus with it, on a button made anew between
	// press and release: only what shows the quote is made again with it.
	ui.Dynamic(func() {
		data := a.layout.Get()
		code := detailCode(data, filter, a.edit.opened.Get())
		if code == "" {
			return
		}
		period := live
		if quote.HasCandles(code) && !data.NoChart {
			period = a.edit.period.Get()
		}
		a.wantCandles(code, period)
		if l.Veiled {
			a.wantFacts("")
		} else {
			a.wantFacts(code)
		}
		quoted := func(fn func(q quote.Quote, r look.Row)) {
			ui.Dynamic(func() {
				q := quoteOf(a.prices.Get(), code)
				fn(q, l.Row(q, a.saved.Get().Aliases[code]))
			})
		}
		ui.Row().Style(s.Gap(8), s.Shrink(0)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				quoted(func(_ quote.Quote, r look.Row) {
					ui.Text(r.Name).Style(s.FontSize(15), s.FontWeight(s.Semibold), oneRow)
					line := r.Status
					switch {
					case l.Veiled:
					case quote.IsCoin(code):
						line = l.Ticker(code) + " · " + w.Dollar + " · " + line
					default:
						line = code + " · " + line
					}
					ui.Text(line).Style(muted, digits)
				})
			})
			if !alone {
				iconButton("close", w.Close, "×", a.closeDetail)
			}
		})
		quoted(func(_ quote.Quote, r look.Row) {
			ui.Text(r.Price).Style(s.FontSize(26), s.FontWeight(s.Semibold), s.Margin(8, 0, 0), digits)
			ui.Row().Style(across, s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Text(r.Delta).Style(digits, s.TextColor(toned(r.Tone)))
				// A coin changes from a time of day, not from a close.
				if quote.IsCoin(code) && !l.Veiled {
					ui.Text(w.SinceEight).Style(muted)
				}
			})
		})
		if quote.HasMinutes(code) || quote.HasCandles(code) {
			// Out by the padding of the button, or the periods do not fit.
			ui.Row().Style(s.Align(s.Center), s.Margin(6, 0, 0, -5), s.Shrink(0)).Children(func() {
				sign := "⌄ "
				if data.NoChart {
					sign = "› "
				}
				iconButton("chart", w.ChartRow, sign+w.ChartRow, func() {
					if a.justTapped() {
						return
					}
					a.save(func(d *store.Data) error { d.NoChart = !d.NoChart; return nil })
				})
				ui.Spacer()
				if quote.HasCandles(code) && !data.NoChart {
					chosen := period
					ui.Segmented(a.edit.period, l.Periods()...).Label(l.Period()).OnChange(func() {
						if a.justTapped() {
							a.edit.period.Set(chosen)
						}
					})
				}
			})
		}
		if !data.NoChart {
			ui.Column().Style(s.Margin(12, 0), s.Gap(4)).Children(func() {
				quoted(func(q quote.Quote, r look.Row) {
					if period != live {
						a.drawn.Get()
						a.candleChart(l, code, q, period, width)
					} else if series := a.series.Get()[code]; len(series.Prices) > 1 {
						base := l.Baseline(series.Prev, q.Decimals)
						if quote.IsCoin(code) && !l.Veiled {
							base = w.AtEight + " " + l.Value(series.Prev, q.Decimals)
						}
						marks, room := a.marks(l, code, q, live)
						lo, hi := bigChart(l, series, q.Decimals, r.Line, a.edit.hover, base, marks)
						markNotes(l, marks, room, live, lo, hi, width)
					} else {
						ui.Text(w.NoSeries).Style(muted)
					}
				})
			})
		}
		figures := func() {
			divider()
			ui.Column().Style(s.Padding(10, 0), s.Gap(6)).Children(func() {
				quoted(func(q quote.Quote, _ look.Row) { a.figures(l, code, q) })
			})
		}
		if _, held := data.Holdings[code]; alone && held && !l.Veiled && width >= 480 {
			ui.Row().Style(s.Gap(32), s.Align(s.Start)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Width(0)).Children(figures)
				ui.Column().Style(s.Grow(1), s.Width(0)).Children(func() { a.holdingOf(l, code) })
			})
		} else {
			figures()
			a.holdingOf(l, code)
		}
		a.reviewsOf(l, code)
		a.rulesOf(l, code)
		if a.guided(l) {
			ui.Text(func() string { return l.VeiledName(code, a.saved.Get().Aliases[code]) }).Style(muted, s.Padding(6, 0, 0))
		}
		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
			top := slices.Contains(data.Top, code)
			ui.Button(l.Top(top)).Key("top").OnClick(a.calm(func() { a.toggleTop(code) })).Style(small)
			if code == data.MenuBar {
				ui.Button(w.Pinned).Key("pin").Disabled(true).Style(small)
			} else {
				ui.Button(w.Pin).Key("pin").OnClick(a.calm(func() { a.pin(code) })).Style(small)
			}
			ui.Button(w.Rename).Key("rename").OnClick(a.calm(func() { a.rename(code) })).Style(small)
			ui.Button(w.Remove).Key("remove").OnClick(a.calm(func() { a.remove(filter, code) })).Style(small)
		})
		a.noticesOf(l, code, width)
	})
}

// coinsToAdd is the coins not listed yet, to add with a click.
func (a *app) coinsToAdd(l look.Look) {
	ui.Dynamic(func() {
		listed := a.layout.Get().Stocks
		left := slices.DeleteFunc(quote.Coins(), func(m quote.Match) bool { return slices.Contains(listed, m.Code) })
		if len(left) == 0 {
			return
		}
		if len(shown(a.layout.Get(), "crypto")) > 0 {
			divider()
		}
		ui.Column().Style(s.Padding(10, 18, 14), s.Gap(6), s.Shrink(0)).Children(func() {
			ui.Text(l.Words().TapToAdd).Style(muted)
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				for _, m := range left {
					ui.Button(l.Chip(m)).Key("coin-" + m.Code).OnClick(func() { a.addStock(m) }).Style(small)
				}
			})
		})
	})
}

// sides tells the two rows of a fund sold on and off an exchange apart.
func sides(l look.Look, m quote.Match, matches []quote.Match) string {
	for _, other := range matches {
		switch {
		case m.OTC() && !other.OTC() && other.Fund && other.Code[2:] == m.Code:
			return l.OffExchange()
		case !m.OTC() && m.Fund && other.OTC() && m.Code[2:] == other.Code:
			return l.OnExchange()
		}
	}
	return ""
}

// addFirst is Enter in the search field.
func (a *app) addFirst(filter string) {
	matches := a.edit.matches.Peek()
	if len(matches) == 0 {
		return
	}
	if m := matches[0]; m.OTC() {
		g, _ := group(filter, a.data.Data)
		a.addFund(g, m.Code)
	} else {
		a.addStock(m)
	}
}

func (a *app) searchResults(l look.Look, filter string) {
	e := &a.edit
	ui.Dynamic(func() {
		data := a.layout.Get()
		a.swapped.Get() // the buttons are of these lists
		result := func(label string, buttons func()) {
			ui.Row().Style(across, s.Padding(2, 18)).Children(func() {
				ui.Text(label).Style(s.Grow(1), oneRow)
				buttons()
			})
		}
		matches := e.matches.Get()
		if len(matches) > 0 {
			ui.ScrollView().Style(s.MaxHeight(230), s.Shrink(0)).Children(func() {
				for _, m := range matches {
					label := l.Found(m)
					if tag := sides(l, m, matches); tag != "" {
						label += "  " + tag
					}
					result(label, func() {
						if !m.OTC() {
							ui.Button(l.Add()).Key("add-" + m.Code).OnClick(a.current(func() { a.addStock(m) }))
							return
						}
						groups := data.FundGroups
						switch g, ok := group(filter, data); {
						case ok:
							ui.Button(l.Add()).Key("fund-" + m.Code).OnClick(a.current(func() { a.addFund(g, m.Code) }))
						case len(groups) == 0:
							ui.Button(l.Add()).Key("fund-" + m.Code).OnClick(a.current(func() { a.addFund(0, m.Code) }))
						default:
							for g, fg := range groups {
								ui.Button(l.AddTo(l.Group(g, fg.Name))).Key("fund-" + m.Code + "-" + strconv.Itoa(g)).OnClick(a.current(func() { a.addFund(g, m.Code) }))
							}
						}
					})
				}
			})
		}
		if n := e.note.Get(); n != nil {
			ui.Text(n(l)).Style(muted, s.Padding(2, 18))
		}
	})
}

func (a *app) dialogs(l look.Look) {
	e := &a.edit
	w := l.Words()
	// Not Destructive: that is drawn in red.
	// The question is no signal: it is read again as the dialog opens.
	ui.Dynamic(func() {
		question := ""
		if e.asking.Get() && e.question != nil {
			question = e.question(l)
		}
		ui.AlertDialog(e.asking, question, "",
			ui.AlertButton{Label: w.Cancel},
			ui.AlertButton{Label: w.Confirm, OnClick: func() { e.confirm() }},
		)
	})
	ui.Dialog(e.naming, func(panel ui.Element) {
		label := e.nameHint(w)
		panel.Label(label).Style(s.Width(300), s.Gap(10))
		ui.Text(label).Style(s.FontWeight(s.Semibold))
		done := func() {
			e.naming.Set(false)
			e.named(e.name.Peek())
		}
		ui.TextInput(e.name).OnSubmit(done).Label(label).Key("name").AutoFocus()
		if label == w.Alias {
			ui.Text(w.AliasHint).Style(muted)
		}
		ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(w.Cancel).OnClick(func() { e.naming.Set(false) })
			ui.Button(w.Save).Key("save-name").OnClick(done)
		})
	})
	ui.Dialog(e.holding, func(panel ui.Element) {
		panel.Label(w.Holding).Style(s.Width(320), s.Gap(10))
		ui.Text(l.Title(quoteOf(a.prices.Peek(), e.held), a.data.Aliases[e.held])).Style(s.FontWeight(s.Semibold))
		ui.Dynamic(func() {
			e.holdingWay.Get()
			_, held := a.data.Holdings[e.held]
			adding := a.addingTo()
			a.holdingFields(l, held, adding)
			ui.Dynamic(func() {
				if n := e.holdingNote.Get(); n != nil {
					ui.Text(n(l)).Style(muted)
				}
			})
			ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
				if held && !adding {
					ui.Button(w.ClearHolding).Key("clear-holding").OnClick(func() { a.setHolding(store.Holding{}) })
					ui.Spacer()
				}
				ui.Button(w.Cancel).OnClick(func() { e.holding.Set(false) })
				ui.Dynamic(func() {
					ok := true
					if adding {
						e.bought.Get()
						e.paid.Get()
						_, ok = a.bigger()
					}
					ui.Button(w.Save).Key("save-holding").OnClick(a.saveHolding).Disabled(!ok)
				})
			})
		})
	})
	a.ruleDialog(l)
	a.settingsDialog(l)
	a.syncDialogs(l)
}

// listShape is what of the list the room allows.
type listShape struct {
	tight, noGain bool
	bare          bool // too narrow for the points of the indexes
}

// panes is what of the window shows beside the sidebar.
type panes struct {
	list, detail, wide bool
}

func (a *app) mainView() {
	c := ui.Current()
	a.useTheme(c)
	e := &a.edit
	size := c.Size()
	// Only a change of these lays anything out again, not every stock or chart
	// chosen: the keyboard would lose its place to that.
	show := ui.NewMemo(func() panes {
		data, wide := a.saved.Get(), size.Get().Width >= wideEnough
		detail := detailCode(data, filterOf(data, e.filter.Get()), e.opened.Get()) != ""
		return panes{list: !detail || wide && !e.noList.Get(), detail: detail, wide: wide}
	})
	side := ui.NewMemo(func() float32 {
		data, width, p := a.saved.Get(), size.Get().Width, show.Get()
		switch {
		case !p.list:
			return width - sideWidth
		case e.period.Get() != live && !data.NoChart && quote.HasCandles(detailCode(data, filterOf(data, e.filter.Get()), e.opened.Get())):
			return chartWidth(width)
		}
		return detailWidth
	})
	shape := ui.NewMemo(func() listShape {
		width, p := size.Get().Width-sideWidth, show.Get()
		charted := p.detail && side.Get() > detailWidth
		if p.detail {
			width -= side.Get()
		}
		return listShape{tight: charted, noGain: charted || width < gainRoom, bare: width < pointsRoom}
	})
	// The indexes that come into sight are asked for without the wait.
	type sight struct {
		list    bool
		indexes string
	}
	// A dialog put away, however it was, lets the order be taken.
	ui.Watch(func() bool {
		open := false
		for _, o := range a.mainDialogs() {
			open = o.Get() || open // all are followed
		}
		return open
	}, func(open, _ bool) {
		if !open {
			a.retry(&a.sort)
		}
	})
	ui.Watch(func() sight {
		return sight{show.Get().list && !a.reviewing(), strings.Join(indexes(a.saved.Get(), e.filter.Get()), ",")}
	}, func(v, _ sight) {
		a.listOn = v.list
		a.wantMarket()
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Dynamic(func() {
			l, data := a.viewLook(c), a.layout.Get()
			filter := filterOf(data, e.filter.Get())
			ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				a.sidebar(c, l, data, filter)
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					// Above both panes: whichever is put away, these are seen.
					a.hint(l)
					a.undoBanner(l)
					a.dragBanner(l)
					a.syncBanners(l)
					a.problemBanner(l)
					if a.reviewing() {
						a.reviewPage(c, l)
						return
					}
					ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
						ui.DynamicOn(func() bool { return show.Get().list }, func(on bool) {
							if on {
								a.listPane(c, l, filter, show.Get, shape.Get)
							}
						})
						ui.DynamicOn(show.Get, func(p panes) {
							if p.detail {
								a.detailPane(c, l, filter, p, side.Get)
							}
						})
					})
				})
			})
		})
		a.syncWatch()
		// Apart from the window's body, which every write remakes: a dialog
		// made anew loses its scrolling, the focus and a slider in hand.
		ui.DynamicOn(func() look.Look { return a.viewLook(c) }, func(l look.Look) {
			a.dialogs(l)
			a.importDialog(l)
			a.restoreDialog(l)
			a.reviewDialogs(l)
		})
	})
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		if a.window != nil {
			a.window.Close()
		}
	})
}

// listPane is the list, and what is asked and said above it.
func (a *app) listPane(c *ui.Context, l look.Look, filter string, show func() panes, shape func() listShape) {
	w := l.Words()
	e := &a.edit
	ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		ui.Row().Style(across, s.Padding(14, 18, 10)).DragWindow().Children(func() {
			ui.Dynamic(func() {
				if p := show(); p.detail && p.wide {
					a.listButton(l)
				}
			})
			// The field takes the room first: an even share would cut its
			// placeholder short beside a chart.
			ui.Spacer().Style(s.Grow(.001))
			search := ui.SearchField(e.query).Placeholder(w.Search).OnChange(a.searchChanged)
			// The filter as it is now: the sync may have moved the group.
			search.OnSubmit(func() { a.addFirst(filterOf(a.data.Data, e.filter.Peek())) })
			search.Label(w.Search).Key("search").Style(s.Grow(1000), s.MaxWidth(260))
			if e.toSearch {
				e.toSearch = false
				search.Focus()
			}
			ui.Shortcut(ui.Cmd, ui.KeyF, func() { search.Focus() })
		})
		a.totals(l, filter)
		a.searchResults(l, filter)
		a.marketLine(l, filter, shape)
		a.list(l, filter, shape)
		ui.Dynamic(func() {
			if filter == "crypto" && !l.Veiled && len(shown(a.layout.Get(), filter)) > 0 {
				a.coinsToAdd(l)
			}
		})
	})
}

// listButton puts the list away, or brings it back. It stays in one place.
func (a *app) listButton(l look.Look) {
	e := &a.edit
	w := l.Words()
	label := w.HideList
	if e.noList.Peek() {
		label = w.ShowList
	}
	b := ui.ButtonBase().Key("list").Label(label).Tooltip(label).Style(s.Width(24), s.Height(22), s.Radius(5), s.Shrink(0), s.Hover(s.Background(colorSel)))
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		color := p.Theme().TextMuted
		box := ui.Rect{X: r.X + 5, Y: r.Y + 5, W: 14, H: 12}
		p.Border(box, color, 1.2, 2)
		p.Line(box.X+4.5, box.Y, box.X+4.5, box.Y+box.H, 1.2, color)
		p.Line(box.X+9.5, box.Y, box.X+9.5, box.Y+box.H, 1.2, color)
	})
	b.OnClick(func() { e.noList.Set(!e.noList.Peek()) })
}

// detailPane is the detail and the way out of it.
func (a *app) detailPane(c *ui.Context, l look.Look, filter string, p panes, side func() float32) {
	w := l.Words()
	e := &a.edit
	// Esc closes what is on top first: a dialog, a menu, the search typed.
	ui.Shortcut(0, ui.KeyEscape, func() {
		if p.list && e.query.Peek() != "" {
			a.clearSearch()
		} else {
			a.closeDetail()
		}
	})
	if !p.list {
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			e.toSearch = true
			if p.wide {
				e.noList.Set(false)
			} else {
				a.closeDetail()
			}
		})
	} else {
		ui.Box().Style(s.Width(1), s.Background(colorLine), s.Shrink(0))
	}
	column := ui.Column().Style(s.Shrink(0), s.MinHeight(0))
	if p.list {
		column.Style(s.Dynamic(func() s.Attr { return s.Width(side()) }))
	} else {
		column.Style(s.Grow(1), s.MinWidth(0))
	}
	column.Children(func() {
		if !p.list {
			ui.Row().Style(across, s.Gap(6), s.Padding(14, 18, 0)).DragWindow().Children(func() {
				if p.wide {
					a.listButton(l)
				} else {
					iconButton("back", w.Back, "‹ "+w.Back, a.closeDetail)
				}
				ui.Spacer()
				iconButton("previous", w.PrevCode, "‹", func() { a.around(-1) })
				ui.Dynamic(func() {
					data := a.saved.Get()
					codes := a.arrange(shown(data, filter), data.Top, a.by.Get())
					ui.Text(strconv.Itoa(slices.Index(codes, e.opened.Get())+1)+" / "+strconv.Itoa(len(codes))).Style(muted, digits)
				})
				iconButton("next", w.NextCode, "›", func() { a.around(1) })
				if p.wide {
					iconButton("close", w.Close, "×", a.closeDetail)
				}
			})
		}
		ui.ScrollView().Label(w.Detail).Style(s.Grow(1), s.MinHeight(0), s.Padding(18)).Children(func() {
			ui.Dynamic(func() { a.detail(l, filter, side(), !p.list) })
		})
	})
}

// iconButton is a button of one sign, or a word, read out as label.
func iconButton(key, label, text string, pick func()) {
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(s.Height(22), s.MinWidth(22), s.Padding(0, 5), s.Radius(5), s.Shrink(0), s.Justify(s.Center), s.Hover(s.Background(colorSel)))
	b.Children(func() { ui.Text(text).Style(s.TextColor(s.Palette.TextMuted)) })
	b.OnClick(pick)
}

// windowMark is the little window beside what the panels show.
func windowMark(label string) {
	ui.Box().Label(label).Tooltip(label).Style(s.Width(11), s.Height(9), s.Shrink(0), s.Radius(2), s.BorderWidth(1.2), s.BorderColor(s.Palette.TextMuted)).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 3}, p.Theme().TextMuted, 0)
	})
}

// topMark is an arrow up to a line, by the name of a row held on top.
func topMark(label string) {
	ui.Box().Label(label).Tooltip(label).Style(s.Width(9), s.Height(10), s.Shrink(0)).Draw(func(p *ui.Painter, r ui.Rect) {
		color := p.Theme().TextMuted
		p.Line(r.X+1, r.Y+1, r.X+8, r.Y+1, 1.4, color)
		p.Line(r.X+4.5, r.Y+3.5, r.X+4.5, r.Y+9.5, 1.4, color)
		p.StrokePath(new(ui.Path).MoveTo(r.X+1.5, r.Y+6.5).LineTo(r.X+4.5, r.Y+3.5).LineTo(r.X+7.5, r.Y+6.5), 1.4, color)
	})
}

// figures are the day's prices and, of the plain look, what else is told of
// code: two to a row, or veiled one.
func (a *app) figures(l look.Look, code string, q quote.Quote) {
	w := l.Words()
	var day []look.Figured
	stat := func(label string, v float64) {
		if v > 0 {
			day = append(day, look.Figured{Name: label, Value: l.Value(v, q.Decimals)})
		}
	}
	switch {
	case quote.IsCoin(code):
		// What it opened at is all but the price at eight.
		base := w.AtEight
		if l.Veiled {
			base = w.Prev
		}
		stat(base, q.DayClose)
		stat(w.High, q.High)
		stat(w.Low, q.Low)
	case l.Veiled:
		stat(w.Open, q.Open)
		stat(w.High, q.High)
		stat(w.Low, q.Low)
		stat(w.Prev, q.DayClose)
		stat(w.Nav, q.Nav)
	default:
		stat(w.Open, q.Open)
		stat(w.Prev, q.DayClose)
		stat(w.High, q.High)
		stat(w.Low, q.Low)
		stat(w.Nav, q.Nav)
	}
	cell := func(f look.Figured) {
		ui.Row().Style(s.Justify(s.SpaceBetween), s.Gap(6), s.Grow(1), s.Width(0)).Children(func() {
			ui.Text(f.Name).Style(s.TextColor(s.Palette.TextMuted), s.NoWrap(true))
			ui.Text(f.Value).Style(digits, s.NoWrap(true))
		})
	}
	rows := func(list []look.Figured, across int) {
		for i := 0; i < len(list); i += across {
			ui.Row().Style(s.Gap(16)).Children(func() {
				for n := range across {
					if i+n < len(list) {
						cell(list[i+n])
					} else {
						ui.Box().Style(s.Grow(1), s.Width(0))
					}
				}
			})
		}
	}
	if l.Veiled {
		rows(day, 1)
		return
	}
	across := 2
	// Seven figures before the point do not fit half the width.
	if max(q.Open, q.High, q.Low, q.DayClose) >= 1e6 {
		across = 1
	}
	facts, had := a.edit.facts.got.Get()[code]
	if !had {
		facts.Kind = quote.FactsKindOf(code)
	}
	rows(day, across)
	rows(l.Facts(facts), 2)
}

// calm is fn for a button of the detail that saves or asks: it does nothing
// while the click may be the second of a double click on a row, or meant for
// what stood there before the button moved under it.
func (a *app) calm(fn func()) func() {
	return func() {
		if !a.justTapped() && a.now().Sub(a.edit.movedAt) >= doubleClick {
			fn()
		}
	}
}
