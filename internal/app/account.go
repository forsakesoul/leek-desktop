// The account: what is shown of it, and when internal/account is asked to act.
// Nothing of it is there until an issuer is set, and nothing of the app hangs
// on it.
package app

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/look"
	"leek-desktop/internal/syncer"
)

// The account service, "" while it is not in service: then there is no entry,
// the keychain is not read and nothing is asked. The smoke build takes a
// service of this computer from LEEK_ISSUER.
var accountIssuer = ""

const (
	// How long after starting before a renewal.
	accountFirst = time.Minute
	// How long quitting waits for what has been sent to be stored.
	accountQuit = 5 * time.Second
)

var (
	// Swapped by tests, which have no browser and no keychain.
	openBrowser                     = func(address string) error { return mygo.Shell.OpenExternal(address) }
	accountSecrets  account.Secrets = systemSecrets{}
	accountStartsAt                 = time.Now
)

// systemSecrets is the system's store of secrets.
type systemSecrets struct{}

func (systemSecrets) Get(key string) ([]byte, error) {
	b, err := mygo.Secrets.Get(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, account.ErrNotFound
	}
	return b, err
}

func (systemSecrets) Set(key string, value []byte) error { return mygo.Secrets.Set(key, value) }
func (systemSecrets) Delete(key string) error            { return mygo.Secrets.Delete(key) }

type accountView struct {
	Status account.Status
	Read   bool // the store has been read once
	// What the user has asked for and not yet had.
	Waiting, Canceling, Leaving, Retrying bool
	// Asked is that the failure in Status is of leave to sync the user asked
	// for, and not of a renewal.
	Asked bool
}

type accounts struct {
	client  *account.Client // nil while there are no accounts
	view    *ui.Signal[accountView]
	started time.Time
	last    int // the action whose answer counts
	running int // actions yet to answer
	// quitting is canceled on the way out, and canceled by cancelSignIn.
	quitting context.Context
	quit     context.CancelFunc
	cancel   context.CancelFunc // of the sign-in waited for
	work     sync.WaitGroup
	closed   bool
	front    func() // brings the main window forward
}

func newAccounts() accounts {
	return accounts{view: ui.NewSignal(accountView{})}
}

// startAccount reads how the sign-in stands, if there are accounts at all.
func (a *app) startAccount() {
	if accountIssuer == "" {
		return
	}
	client, err := account.New(accountIssuer, accountSecrets, netproxy.Transport(), look.Look{}.CallbackPages())
	if err != nil {
		log.Print("account: not an issuer")
		return
	}
	u := &a.account
	u.client, u.started, u.front = client, accountStartsAt(), a.open
	u.quitting, u.quit = context.WithCancel(context.Background())
	a.startSync(client)
	a.runAccount(func(*accountView) {}, func() account.Status { return client.Load() })
	time.AfterFunc(accountFirst, func() { a.onMain(func() { a.checkAccount(time.Now()) }) })
}

// runAccount does one thing with the account off the main thread. begin marks
// what is shown meanwhile. The answer of an action overtaken is dropped.
func (a *app) runAccount(begin func(*accountView), do func() account.Status) {
	u := &a.account
	u.last++
	u.running++
	n := u.last
	v := u.view.Peek()
	begin(&v)
	u.view.Set(v)
	a.wake()
	start := func() {
		u.work.Add(1)
		go func() {
			status := do()
			// Quitting waits for this on the main thread, so before going there.
			u.work.Done()
			a.onMain(func() { a.accountDone(n, status) })
		}()
	}
	// A request of the sync's may be renewing the sign-in: one at a time.
	if y := &a.sync; y.cancel != nil {
		y.queued = append(y.queued, queuedAction{start, v.Leaving})
		return
	}
	start()
}

func (a *app) accountDone(n int, status account.Status) {
	u := &a.account
	u.running--
	if n != u.last || u.closed {
		a.syncSoon()
		return
	}
	u.cancel = nil
	// Only a sign-in the user is waiting for brings the app back: not what was
	// given up on and stored all the same.
	was := u.view.Peek()
	back := was.Waiting && !was.Canceling && status.State == account.SignedIn && status.Failure == account.NoFailure
	u.view.Set(accountView{Status: status, Read: true, Asked: n == a.sync.leaveAction})
	// Fixed words only: nothing an address or an answer held.
	switch {
	case status.State == account.Unreadable:
		log.Print("account: the store cannot be read")
	case status.State == account.Uncleared:
		log.Print("account: the store cannot be cleared")
	case status.Failure != account.NoFailure:
		log.Print("account: ", look.Look{}.AccountFailure(status.Failure))
	}
	a.syncAnswered(n, status)
	a.syncSignedIn(n, status)
	if back {
		a.comeBack()
	}
	a.wake()
}

// comeBack brings the app forward from the browser, on the settings that say
// it is signed in. Where that would show what is out of sight on purpose, or
// get in the way of a file being chosen, nothing is done, now or later.
func (a *app) comeBack() {
	if !a.data.Plain || a.hidden || a.picking {
		return
	}
	a.account.front()
	e := &a.edit
	// Settings already open hold what Done has yet to take, and another dialog
	// what is being filled in: either is left as it is.
	if !e.settings.Peek() && !a.busy() && !e.restoring.Peek() && !a.reviews.open.Peek() {
		a.openSettings()
	}
}

// checkAccount renews the sign-in when it is due. It is asked on every tick.
func (a *app) checkAccount(now time.Time) {
	u := &a.account
	if u.client == nil || u.closed || u.running > 0 || a.sync.cancel != nil || now.Sub(u.started) < accountFirst || !u.view.Peek().Status.Due(now) {
		return
	}
	client, ctx := u.client, u.quitting
	a.runAccount(func(*accountView) {}, func() account.Status { return client.Renew(ctx) })
}

func (a *app) signIn() { a.signInBy((*account.Client).SignIn) }

// signInToSync is signIn asking leave to keep the watchlist as well.
func (a *app) signInToSync() {
	was := a.account.last
	a.signInBy((*account.Client).SignInToSync)
	if a.account.last != was {
		a.sync.leaveAction = a.account.last
	}
}

func (a *app) signInBy(how func(*account.Client, context.Context, func(string) error) account.Status) {
	u := &a.account
	if u.client == nil || u.closed || u.running > 0 || !a.data.Plain {
		return
	}
	ctx, cancel := context.WithCancel(u.quitting)
	u.cancel = cancel
	client, open := u.client, a.opener(ctx)
	a.runAccount(
		func(v *accountView) { v.Waiting, v.Status.Failure = true, account.NoFailure },
		func() account.Status {
			defer cancel()
			return how(client, ctx, open)
		})
}

// opener opens the browser for the sign-in of ctx, on the main thread and only
// if it is still wanted there: it may have been given up on, veiled or quit
// since it was asked for.
func (a *app) opener(ctx context.Context) func(address string) error {
	return func(address string) error {
		opened := make(chan error, 1)
		a.onMain(func() {
			if ctx.Err() != nil || a.account.closed || !a.data.Plain {
				opened <- errors.New("no longer wanted")
				return
			}
			opened <- openBrowser(address)
		})
		// Quitting may drop what was sent there.
		select {
		case err := <-opened:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// cancelSignIn gives up on the browser. The answer still comes: a sign-in
// that has just been stored stays one.
func (a *app) cancelSignIn() {
	u := &a.account
	if u.cancel == nil {
		return
	}
	a.dropWish()
	u.cancel()
	u.cancel = nil
	v := u.view.Peek()
	v.Canceling = true
	u.view.Set(v)
	a.wake()
}

// signOut may be asked while a renewal is on its way, which it waits behind.
func (a *app) signOut() {
	u := &a.account
	v := u.view.Peek()
	if u.client == nil || u.closed || v.Waiting || v.Leaving || v.Status.State != account.SignedIn {
		return
	}
	client := u.client
	// The engine first, and the request under way is no use to anyone now.
	a.voidSync()
	a.dropWish()
	a.engine(func(e *syncer.Engine) { e.SignOut() })
	if cancel := a.sync.cancel; cancel != nil {
		cancel()
	}
	a.runAccount(
		func(v *accountView) { v.Leaving = true },
		// Quitting does not cancel it: this computer is cleared first.
		func() account.Status { return client.SignOut(context.Background()) })
}

// retryAccount reads the store again, clearing it if that is yet to be done.
func (a *app) retryAccount() {
	u := &a.account
	if u.client == nil || u.closed || u.running > 0 {
		return
	}
	client := u.client
	a.runAccount(func(v *accountView) { v.Retrying = true }, func() account.Status { return client.Load() })
}

// closeAccount gives up on the browser and waits, a little, for what has been
// sent to be stored: a refresh token is good once.
func (a *app) closeAccount() {
	u := &a.account
	if u.client == nil || u.closed {
		return
	}
	u.closed = true
	u.quit()
	// A sign-out still waiting its turn is made now; nothing else is.
	for _, q := range a.sync.queued {
		if q.out {
			q.start()
		}
	}
	a.sync.queued = nil
	done := make(chan struct{})
	go func() {
		u.work.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(accountQuit):
		log.Print("account: quit before it was done")
	}
}

// personIcon stands for the account.
var personIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="1.7" stroke-linecap="round"><circle cx="12" cy="8.5" r="3.7"/><path d="M4.8 19.5c.9-3.7 3.7-5.5 7.2-5.5s6.3 1.8 7.2 5.5"/></svg>`))

// signedInColor is the green of the theme, whichever way rises are colored.
// With colors off it has none, and the dot takes the ink's.
func signedInColor(tone string) s.Color {
	if tone == "green" {
		return colorUp
	}
	return colorDown
}

// accountCard is how the sign-in stands and the one thing to do about it.
func (a *app) accountCard(l look.Look) {
	ui.Dynamic(func() {
		v := a.account.view.Get()
		sync := a.sync.view.Get()
		card := l.SyncCard(v.Status, v.Read, v.Waiting, v.Asked, sync.Status, a.now())
		ui.Row().Style(across, s.Gap(11), s.Shrink(0), s.Padding(12), s.Radius(9),
			s.Background(colorSide), s.BorderWidth(1), s.BorderColor(colorLine)).Children(func() {
			ui.Row().Style(s.Width(32), s.Height(32), s.Shrink(0), s.Radius(16), s.Background(colorSel),
				s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(personIcon).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.TextMuted))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					if card.Green {
						ui.Box().Key("account-dot").Style(s.Width(7), s.Height(7), s.Shrink(0), s.Radius(4),
							s.Background(signedInColor(a.saved.Get().Tones)))
					}
					ui.Text(card.Title).Style(s.FontWeight(s.Medium))
				})
				if card.Note != "" {
					ui.Text(card.Note).Style(muted)
				}
			})
			if card.Button == "" {
				return
			}
			var off bool
			var press func()
			switch {
			case v.Waiting:
				off, press = v.Canceling, a.cancelSignIn
			case v.Status.State == account.SignedIn:
				off, press = v.Leaving, a.signOut
			case v.Status.State == account.SignedOut:
				press = a.userSignIn
			default:
				off, press = v.Retrying, a.retryAccount
			}
			button := ui.Button[string]
			if card.Primary {
				button = ui.PrimaryButton[string]
			}
			button(card.Button).Key("account").Disabled(off).OnClick(press).Style(small)
		})
	})
}
