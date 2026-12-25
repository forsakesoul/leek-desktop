package main

import (
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/alert"
	"leek-desktop/internal/look"
	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// checkAlerts tells of the rules this round of quotes crossed. It runs with
// every window closed or hidden.
func (a *app) checkAlerts(quotes []quote.Quote) {
	rules := a.data.Alerts.Rules
	if a.data.Alerts.Off {
		rules = nil // and still remember the round
	}
	for _, hit := range a.judge.Check(quotes, rules, time.Now()) {
		a.notify(hit)
	}
}

// notify shows a hit in the look chosen now: holding Option has no say.
func (a *app) notify(hit alert.Hit) {
	l, code := a.look(), hit.Quote.Code
	// A banner over a screen meant to be empty says nothing of what it is.
	l.Veiled = l.Veiled || a.hidden
	title, body := l.Notice(hit.Quote, a.data.Aliases[code], hit.Rule)
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    code + "/" + strconv.FormatBool(hit.Rule.Change) + strconv.FormatBool(hit.Rule.Below) + strconv.FormatFloat(hit.Rule.Target, 'f', -1, 64),
		Title: title,
		Body:  body,
	})
	// The first Show waits for the user to answer the system.
	go func() {
		err := errUnsupported
		if mygo.NotificationsSupported() {
			err = n.Show()
		}
		onNotify(title, body, err)
		a.onMain(func() { a.notified(n, l, err) })
	}()
}

var errUnsupported = errors.New("notifications are not supported")

func (a *app) notified(n *mygo.Notification, sent look.Look, err error) {
	switch {
	case errors.Is(err, errUnsupported), errors.Is(err, mygo.ErrNotificationsDenied):
		a.muted.Set(true)
		a.wake()
	case err != nil:
		log.Print(err)
	default:
		a.muted.Set(false)
		// It may have waited past a switch to the veiled look.
		if !sent.Veiled && (a.look().Veiled || a.hidden) {
			n.Close()
		}
	}
}

// showNotified opens the window on what a clicked notification was about.
func (a *app) showNotified(id string) {
	code, _, _ := strings.Cut(id, "/")
	a.open()
	a.edit.filter.Set("all")
	a.edit.selected.Set(code)
	a.wake()
}

func (a *app) addRule(code string) {
	e := &a.edit
	e.ruled = code
	e.ruleKind.Set(0)
	e.ruleWay.Set(0)
	e.ruleValue.Set("")
	e.ruleNote.Set(nil)
	e.ruling.Set(true)
}

func (a *app) saveRule() {
	e := &a.edit
	r, err := store.ParseRule(e.ruleKind.Peek() == 1, e.ruleWay.Peek() == 1, e.ruleValue.Peek())
	if err == nil {
		if !a.change(func(d *store.Data) error { return d.AddRule(e.ruled, r) }) {
			err = store.ErrDuplicate
		}
	}
	if err != nil {
		e.ruleNote.Set(saying(err))
		return
	}
	e.ruling.Set(false)
}

// rulesOf is the rules of the detail.
func (a *app) rulesOf(l look.Look, code string) {
	data := a.saved.Get()
	divider()
	ui.Column().Style(s.Padding(10, 0), s.Gap(6)).Children(func() {
		rules := data.Alerts.Rules[code]
		for i, r := range rules {
			ui.Row().Style(across, s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
				ui.Text(l.Rule(r)).Style(digits)
				ui.Button(l.Words().Remove).Key("rule-" + strconv.Itoa(i)).OnClick(func() {
					a.change(func(d *store.Data) error { d.RemoveRule(code, r); return nil })
				}).Style(small)
			})
		}
		if len(rules) > 0 && data.Alerts.Off {
			ui.Text(l.RulesOff()).Style(muted)
		}
		ui.Row().Children(func() {
			ui.Button(l.AddRule()).Key("add-rule").OnClick(func() { a.addRule(code) }).Style(small)
		})
	})
}

func (a *app) ruleDialog(l look.Look) {
	e := &a.edit
	w := l.Words()
	ui.Dialog(e.ruling, func(panel ui.Element) {
		panel.Label(l.AddRule()).Style(s.Width(300), s.Gap(10))
		title := l.Title(quoteOf(a.prices.Peek(), e.ruled), a.data.Aliases[e.ruled])
		ui.Text(title).Style(s.FontWeight(s.Semibold))
		price, change := l.Kinds()
		above, below := l.Directions()
		ui.Segmented(e.ruleKind, price, change).Label(l.AddRule())
		ui.Segmented(e.ruleWay, above, below).Label(l.Threshold())
		ui.TextInput(e.ruleValue).OnSubmit(a.saveRule).Label(l.Threshold()).Key("threshold").AutoFocus()
		ui.Text(l.ThresholdHint()).Style(muted)
		ui.Dynamic(func() {
			if n := e.ruleNote.Get(); n != nil {
				ui.Text(n(l)).Style(muted)
			}
		})
		ui.Row().Style(s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(w.Cancel).OnClick(func() { e.ruling.Set(false) })
			ui.Button(w.Save).Key("save-rule").OnClick(a.saveRule)
		})
	})
}
