package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"leek-desktop/internal/account"
	"leek-desktop/internal/look"
)

type keychain struct {
	mu   sync.Mutex
	held map[string]string
	gets int
	// Fails every change.
	stuck bool
	// Fails every read.
	lost bool
}

func (k *keychain) Get(key string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.gets++
	if k.lost {
		return nil, errors.New("locked")
	}
	if v, ok := k.held[key]; ok {
		return []byte(v), nil
	}
	return nil, account.ErrNotFound
}

func (k *keychain) Set(key string, v []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stuck {
		return errors.New("locked")
	}
	k.held[key] = string(v)
	return nil
}

func (k *keychain) Delete(key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stuck {
		return errors.New("locked")
	}
	delete(k.held, key)
	return nil
}

func (k *keychain) stored() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var all []string
	for _, v := range k.held {
		all = append(all, v)
	}
	return strings.Join(all, "\n")
}

// accountService is as much of the account service as the app needs.
type accountService struct {
	*httptest.Server
	mu              sync.Mutex
	key             *ecdsa.PrivateKey
	nonce           string
	posts, requests int
	revoked         int
	hold            chan struct{} // the token answer waits for it
	holding         chan struct{}
	browsing        sync.WaitGroup // browsers yet to be answered
}

func newAccountService(t *testing.T) *accountService {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &accountService{key: key}
	b64 := base64.RawURLEncoding.EncodeToString
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests++
		hold, holding := f.hold, f.holding
		f.mu.Unlock()
		reply := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			reply(map[string]string{"issuer": f.URL, "authorization_endpoint": f.URL + "/auth",
				"token_endpoint": f.URL + "/token", "jwks_uri": f.URL + "/jwks", "revocation_endpoint": f.URL + "/revoke"})
		case "/jwks":
			pub, _ := f.key.PublicKey.Bytes()
			reply(map[string]any{"keys": []any{map[string]string{"kty": "EC", "crv": "P-256", "kid": "k",
				"x": b64(pub[1:33]), "y": b64(pub[33:])}}})
		case "/token":
			f.mu.Lock()
			f.posts++
			n, nonce := f.posts, f.nonce
			f.mu.Unlock()
			if hold != nil {
				holding <- struct{}{}
				<-hold
			}
			head, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": "k"})
			claims, _ := json.Marshal(map[string]any{"iss": f.URL, "aud": "probelet-desktop", "sub": "sub-secret",
				"nonce": nonce, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})
			signed := b64(head) + "." + b64(claims)
			sum := sha256.Sum256([]byte(signed))
			x, y, _ := ecdsa.Sign(rand.Reader, f.key, sum[:])
			sig := make([]byte, 64)
			x.FillBytes(sig[:32])
			y.FillBytes(sig[32:])
			reply(map[string]string{"refresh_token": "refresh-secret-" + strconv.Itoa(n), "id_token": signed + "." + b64(sig)})
		case "/revoke":
			f.mu.Lock()
			f.revoked++
			f.mu.Unlock()
		}
	}))
	t.Cleanup(f.Close)
	t.Cleanup(f.browsing.Wait)
	return f
}

func (f *accountService) counts() (requests, posts, revoked int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests, f.posts, f.revoked
}

// stall has the token endpoint wait until release is called.
func (f *accountService) stall() (holding <-chan struct{}, release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hold, f.holding = make(chan struct{}), make(chan struct{}, 4)
	hold := f.hold
	return f.holding, sync.OnceFunc(func() { close(hold) })
}

func (f *accountService) browser(address string) error {
	u, err := url.Parse(address)
	if err != nil {
		return err
	}
	q := u.Query()
	f.mu.Lock()
	f.nonce = q.Get("nonce")
	f.mu.Unlock()
	back := q.Get("redirect_uri") + "?" + url.Values{"code": {"c"}, "state": {q.Get("state")}, "iss": {f.URL}}.Encode()
	// On its own, as a browser is: the page comes once the sign-in is done.
	f.browsing.Add(1)
	go func() {
		defer f.browsing.Done()
		if res, err := http.Get(back); err == nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}()
	return nil
}

// withAccounts is a plain app with an account service, and what runs on its
// main thread what the account's actions send there.
type withAccounts struct {
	*app
	t      *testing.T
	s      *accountService
	keys   *keychain
	posted chan func()
	fronts int // times the window was brought forward
}

func accountApp(t *testing.T, s *accountService, keys *keychain) *withAccounts {
	was, secrets, open, starts := accountIssuer, accountSecrets, openBrowser, accountStartsAt
	t.Cleanup(func() { accountIssuer, accountSecrets, openBrowser, accountStartsAt = was, secrets, open, starts })
	accountIssuer, accountSecrets, openBrowser = s.URL, keys, s.browser
	accountStartsAt = func() time.Time { return time.Now().Add(-time.Hour) }
	a := &withAccounts{app: newTestApp(t), t: t, s: s, keys: keys, posted: make(chan func(), 32)}
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	a.onMain = func(f func()) { a.posted <- f }
	// The sync's timer is run by the tests of it alone.
	a.sync.after = func(time.Duration, func()) func() { return func() {} }
	a.startAccount()
	a.account.front = func() { a.fronts++ }
	a.answer()
	return a
}

// answer takes in the answer of one action, and whatever else is sent first.
func (a *withAccounts) answer() {
	a.t.Helper()
	for was := a.account.running; a.account.running == was; {
		select {
		case f := <-a.posted:
			f()
		case <-time.After(10 * time.Second):
			a.t.Fatal("no answer")
		}
	}
}

func (a *withAccounts) shown() accountView { return a.account.view.Peek() }

// aDayOn makes what is stored due for renewal.
func aDayOn(t *testing.T, k *keychain) {
	t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	for key, v := range k.held {
		var r map[string]any
		if err := json.Unmarshal([]byte(v), &r); err != nil {
			t.Fatal(err)
		}
		r["renewed"] = time.Now().Add(-25 * time.Hour)
		b, _ := json.Marshal(r)
		k.held[key] = string(b)
	}
}

func signedInAccount(t *testing.T) (*withAccounts, *accountService, *keychain) {
	s, k := newAccountService(t), &keychain{held: map[string]string{}}
	a := accountApp(t, s, k)
	a.signIn()
	a.answer()
	if a.shown().Status.State != account.SignedIn {
		t.Fatalf("not signed in: %+v", a.shown())
	}
	return a, s, k
}

// due is the app started again a day later, having read the store.
func due(t *testing.T) (*withAccounts, *accountService, *keychain) {
	_, s, k := signedInAccount(t)
	aDayOn(t, k)
	return accountApp(t, s, k), s, k
}

func settings(a *app) *ui.Tester {
	tt := ui.NewTester(a.mainView, 980, 1800)
	a.openSettings()
	tt.Advance(time.Second)
	return tt
}

func TestWithNoIssuerThereIsNoAccount(t *testing.T) {
	was, secrets := accountIssuer, accountSecrets
	t.Cleanup(func() { accountIssuer, accountSecrets = was, secrets })
	k := &keychain{held: map[string]string{}}
	accountIssuer, accountSecrets = "", k
	a := newTestApp(t)
	a.data.Plain = true
	a.saved.Set(a.data.Clone())
	a.startAccount()
	a.checkAccount(time.Now().Add(time.Hour))
	a.signIn()
	a.signOut()
	a.retryAccount()
	tt := settings(a)
	if a.account.client != nil || k.gets != 0 || tt.HasText("账号") || tt.HasText("登录") {
		t.Fatal(k.gets, tt.Texts())
	}
	a.quit()
}

func TestSigningInAndOutFromTheSettings(t *testing.T) {
	s, k := newAccountService(t), &keychain{held: map[string]string{}}
	a := accountApp(t, s, k)
	if requests, _, _ := s.counts(); requests != 0 {
		t.Fatal("asked while signed out")
	}
	tt := settings(a.app)
	press(t, tt, "登录")
	if !tt.HasText("正在等浏览器") {
		t.Fatal(tt.Texts())
	}
	a.answer()
	tt.Advance(time.Second)
	if !tt.HasText("已登录") || !tt.HasText(look.Look{}.SyncFootnote(true)) || tt.HasText("sub-secret") {
		t.Fatal(tt.Texts())
	}
	// Signing in is not agreeing to sync: it is asked.
	press(t, tt, "先不同步")
	tt.Advance(time.Second)
	press(t, tt, "退出登录")
	a.answer()
	tt.Advance(time.Second)
	if _, _, revoked := s.counts(); !tt.HasText("未登录") || k.stored() != "" || revoked != 1 {
		t.Fatal(tt.Texts(), revoked)
	}
}

func TestNoEntryUnlessThePlainLookIsChosen(t *testing.T) {
	a := accountApp(t, newAccountService(t), &keychain{held: map[string]string{}})
	if !settings(a.app).HasText("未登录") {
		t.Fatal("no entry in the plain look")
	}
	a.data.Plain = false
	a.saved.Set(a.data.Clone())
	a.applyLook()
	tt := settings(a.app)
	gone := func(when string) {
		t.Helper()
		tt.Advance(time.Second)
		for _, text := range []string{"账号", "未登录", "登录", "Account", "Sign in"} {
			if tt.HasText(text) {
				t.Error(when, "shows", text)
			}
		}
	}
	gone("veiled")
	// Chosen in the dialog and not yet taken by Done.
	a.edit.appearance.Set(1)
	gone("unapplied")
	// A peek with Option held.
	tt.HoldModifiers(ui.Alt)
	gone("peeking")
	if look.Mac && !tt.HasText("设置") {
		t.Fatal("not peeking", tt.Texts())
	}
	a.signIn()
	if a.account.running != 0 {
		t.Error("signed in while veiled")
	}
}

func TestVeilingGivesUpOnTheBrowser(t *testing.T) {
	s, k := newAccountService(t), &keychain{held: map[string]string{}}
	a := accountApp(t, s, k)
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	openBrowser = func(string) error { <-never; return nil }
	a.signIn()
	a.toggleLook()
	a.answer()
	if v := a.shown(); v.Waiting || v.Status.State != account.SignedOut || v.Status.Failure != account.NoFailure || k.stored() != "" {
		t.Fatal(v)
	}
}

func TestTicksAndWakesRenewOnce(t *testing.T) {
	a, s, k := due(t)
	_, before, _ := s.counts()
	holding, release := s.stall()
	for range 5 {
		a.checkAccount(time.Now())
	}
	<-holding
	a.checkAccount(time.Now())
	release()
	a.answer()
	a.checkAccount(time.Now())
	if _, posts, _ := s.counts(); posts != before+1 || a.account.running != 0 || !strings.Contains(k.stored(), "refresh-secret-2") {
		t.Fatal(posts-before, a.shown())
	}
}

func TestNothingIsRenewedInTheFirstMinute(t *testing.T) {
	a, _, _ := due(t)
	a.account.started = time.Now()
	a.checkAccount(time.Now())
	if a.account.running != 0 {
		t.Fatal("renewed at once")
	}
}

func TestSigningOutWhileRenewingEndsSignedOut(t *testing.T) {
	a, s, k := due(t)
	holding, release := s.stall()
	a.checkAccount(time.Now())
	<-holding
	a.signOut()
	if !a.shown().Leaving {
		t.Fatal(a.shown())
	}
	release()
	a.answer()
	a.answer()
	if v := a.shown(); v.Status.State != account.SignedOut || v.Leaving || k.stored() != "" {
		t.Fatal(v, k.stored())
	}
}

func TestALateRenewalDoesNotSignBackIn(t *testing.T) {
	a, _, _ := signedInAccount(t)
	a.account.running++
	a.account.last++
	late := a.account.last
	a.signOut()
	a.answer()
	a.accountDone(late, account.Status{State: account.SignedIn})
	if a.shown().Status.State != account.SignedOut {
		t.Fatal(a.shown())
	}
}

// Quitting, which an update's restart goes through too, waits on the main
// thread for a renewal on its way to be stored.
func TestQuittingWaitsForARenewalToBeStored(t *testing.T) {
	a, s, k := due(t)
	holding, release := s.stall()
	a.checkAccount(time.Now())
	<-holding
	time.AfterFunc(200*time.Millisecond, release)
	started := time.Now()
	a.quit()
	if !strings.Contains(k.stored(), "refresh-secret-2") || time.Since(started) > accountQuit {
		t.Fatal(time.Since(started), "not stored")
	}
	next := accountApp(t, s, k)
	if v := next.shown(); v.Status.State != account.SignedIn || v.Status.Due(time.Now()) {
		t.Fatal(v)
	}
}

func TestQuittingGivesUpOnTheBrowser(t *testing.T) {
	s, k := newAccountService(t), &keychain{held: map[string]string{}}
	a := accountApp(t, s, k)
	// Opening a browser goes to the main thread, which quitting has.
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	openBrowser = func(string) error { <-never; return nil }
	a.signIn()
	started := time.Now()
	a.quit()
	if time.Since(started) >= accountQuit || k.stored() != "" {
		t.Fatal(time.Since(started))
	}
	a.signIn()
	a.retryAccount()
	if a.account.running != 1 {
		t.Fatal("started after quitting")
	}
}

func TestTheLogHoldsNothingOfTheAccount(t *testing.T) {
	var said strings.Builder
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	a, s, _ := due(t)
	s.Close()
	a.checkAccount(time.Now())
	a.answer()
	a.signOut()
	a.answer()
	for _, secret := range []string{"secret", "http", "127.0.0.1"} {
		if strings.Contains(said.String(), secret) {
			t.Fatal(said.String())
		}
	}
	if a.shown().Status.State != account.SignedOut || said.Len() == 0 {
		t.Fatal(a.shown(), said.String())
	}
}

func TestAStoreNotClearedIsNotSaidToBeSignedOut(t *testing.T) {
	var said strings.Builder
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	a, s, k := signedInAccount(t)
	s.Close()
	k.stuck = true
	tt := settings(a.app)
	press(t, tt, "退出登录")
	a.answer()
	tt.Advance(time.Second)
	for _, claim := range []string{"本机已退出", "服务器没有确认，不影响本机使用", "未登录", "已登录"} {
		if tt.HasText(claim) {
			t.Error("shows", claim)
		}
	}
	if !tt.HasText("本机的登录信息没清掉") || strings.Contains(said.String(), "退出") {
		t.Fatal(tt.Texts(), said.String())
	}
	k.stuck = false
	press(t, tt, "重试")
	a.answer()
	tt.Advance(time.Second)
	if !tt.HasText("本机已退出") || !tt.HasText("服务器没有确认，不影响本机使用") || k.stored() != "" {
		t.Fatal(tt.Texts())
	}
}

// The browser is opened on the main thread, where what has happened since it
// was asked for is looked at first.
func TestNoBrowserIsOpenedForASignInGivenUp(t *testing.T) {
	for name, meanwhile := range map[string]func(*withAccounts){
		"canceled": func(a *withAccounts) { a.cancelSignIn() },
		"veiled":   func(a *withAccounts) { a.toggleLook() },
		"quit":     func(a *withAccounts) { a.quit() },
	} {
		s, k := newAccountService(t), &keychain{held: map[string]string{}}
		a := accountApp(t, s, k)
		opened := 0
		openBrowser = func(string) error { opened++; return nil }
		a.signIn()
		var open func()
		select {
		case open = <-a.posted:
		case <-time.After(5 * time.Second):
			t.Fatal(name, "not opened on the main thread")
		}
		meanwhile(a)
		open()
		if opened != 0 || k.stored() != "" {
			t.Error(name, "opened")
		}
	}
}

// returned is the app with a sign-in whose browser has been opened and whose
// answer is yet to be taken in.
func returned(t *testing.T) (*withAccounts, *keychain) {
	s, k := newAccountService(t), &keychain{held: map[string]string{}}
	a := accountApp(t, s, k)
	a.signIn()
	(<-a.posted)() // the opening of the browser
	return a, k
}

func TestSigningInComesBackToTheSettings(t *testing.T) {
	a, _ := returned(t)
	a.answer()
	if a.fronts != 1 || !a.edit.settings.Peek() {
		t.Fatal(a.fronts, a.edit.settings.Peek())
	}
}

func TestComingBackLeavesWhatIsBeingFilledIn(t *testing.T) {
	// Settings open, and changed without Done.
	a, _ := returned(t)
	a.openSettings()
	a.edit.appearance.Set(0)
	a.answer()
	if a.fronts != 1 || !a.edit.settings.Peek() || a.edit.appearance.Peek() != 0 || !a.unapplied() {
		t.Fatal(a.fronts, a.edit.appearance.Peek())
	}
	for name, open := range map[string]func(*app){
		"asking":    func(a *app) { a.edit.asking.Set(true) },
		"naming":    func(a *app) { a.edit.naming.Set(true) },
		"holding":   func(a *app) { a.edit.holding.Set(true) },
		"ruling":    func(a *app) { a.edit.ruling.Set(true) },
		"importing": func(a *app) { a.edit.importing.Set(true) },
		"restoring": func(a *app) { a.edit.restoring.Set(true) },
		"review":    func(a *app) { a.reviews.open.Set(true) },
	} {
		a, _ := returned(t)
		open(a.app)
		a.answer()
		if a.fronts != 1 || a.edit.settings.Peek() {
			t.Error(name, a.fronts, a.edit.settings.Peek())
		}
	}
}

func TestComingBackShowsNothingMeantToBeOutOfSight(t *testing.T) {
	for name, set := range map[string]func(*app){
		"veiled":        func(a *app) { a.data.Plain = false },
		"all hidden":    func(a *app) { a.hidden = true },
		"a file dialog": func(a *app) { a.picking = true },
	} {
		a, _ := returned(t)
		set(a.app)
		a.answer()
		if a.fronts != 0 || a.edit.settings.Peek() || a.shown().Status.State != account.SignedIn {
			t.Error(name, a.fronts, a.shown())
		}
	}
}

func TestOnlyASignInWaitedForComesBack(t *testing.T) {
	// Starting, and a renewal.
	a, _, _ := due(t)
	a.checkAccount(time.Now())
	a.answer()
	a.retryAccount()
	a.answer()
	if a.fronts != 0 || a.shown().Status.State != account.SignedIn {
		t.Fatal(a.fronts, a.shown())
	}
	// Given up on after it had been stored, and before the answer was taken in.
	b, k := returned(t)
	done := <-b.posted
	if k.stored() == "" {
		t.Fatal("not stored")
	}
	b.cancelSignIn()
	done()
	if b.fronts != 0 || b.edit.settings.Peek() || b.shown().Status.State != account.SignedIn {
		t.Fatal(b.fronts, b.shown())
	}
}

func TestTheAccountCardAtEachTurn(t *testing.T) {
	status := func(s account.State, f account.Failure) accountView {
		return accountView{Read: true, Status: account.Status{State: s, Failure: f}}
	}
	with := func(v accountView, set func(*accountView)) accountView {
		set(&v)
		return v
	}
	waiting := accountView{Read: true, Waiting: true}
	in, unreadable, uncleared := status(account.SignedIn, 0), status(account.Unreadable, 0), status(account.Uncleared, 0)
	keeper := "请确认凭据管理器可以使用"
	if look.Mac {
		keeper = "请确认系统钥匙串可以使用"
	}
	again := "本机数据不受影响"
	a := accountApp(t, newAccountService(t), &keychain{held: map[string]string{}})
	tt := settings(a.app)
	for _, x := range []struct {
		view                accountView
		title, note, button string
		off                 bool
	}{
		{accountView{}, "正在读取…", "", "", false},
		{waiting, "正在等浏览器", "请在浏览器里选择账号并确认", "取消", false},
		{with(waiting, func(v *accountView) { v.Canceling = true }), "正在等浏览器", "请在浏览器里选择账号并确认", "取消", true},
		{status(account.SignedOut, 0), "未登录", "登录后，换电脑也能取回自选", "登录", false},
		{status(account.SignedOut, account.NotCompleted), "没有完成登录", "可能已取消或超时，可以再试一次", "登录", false},
		{status(account.SignedOut, account.Unreachable), "没连上账号服务器", "请检查网络，稍后再试", "登录", false},
		{status(account.SignedOut, account.NotSaved), "登录信息存不进本机", "没有登录，可以再试一次", "登录", false},
		{status(account.SignedOut, account.Expired), "登录已过期", again, "重新登录", false},
		{status(account.SignedOut, account.SignInAgain), "需要重新登录", again, "重新登录", false},
		{status(account.SignedOut, account.Unconfirmed), "本机已退出", "服务器没有确认，不影响本机使用", "登录", false},
		{in, "已登录", "这台电脑还没开启同步", "退出登录", false},
		{status(account.SignedIn, account.Unreachable), "已登录", "这台电脑还没开启同步", "退出登录", false},
		{with(in, func(v *accountView) { v.Leaving = true }), "已登录", "这台电脑还没开启同步", "退出登录", true},
		{unreadable, "读不到本机的登录信息", keeper, "重试", false},
		{with(unreadable, func(v *accountView) { v.Retrying = true }), "读不到本机的登录信息", keeper, "重试", true},
		{uncleared, "本机的登录信息没清掉", "请再试一次", "重试", false},
		{with(uncleared, func(v *accountView) { v.Retrying = true }), "本机的登录信息没清掉", "请再试一次", "重试", true},
	} {
		a.account.view.Set(x.view)
		tt.Advance(time.Second)
		if !tt.HasText(x.title) || x.note != "" && !tt.HasText(x.note) || !tt.HasText(look.Look{}.SyncFootnote(x.view.Status.State == account.SignedIn)) {
			t.Error(x.title, x.note, tt.Texts())
		}
		for _, label := range []string{"登录", "重新登录", "取消登录", "退出登录", "重试"} {
			if _, ok := tt.AccessByRole(ui.RoleButton, label); ok && label != x.button {
				t.Error(x.title, "offers", label)
			}
		}
		if x.button == "" {
			continue
		}
		if n, ok := tt.AccessByRole(ui.RoleButton, x.button); !ok || n.Disabled != x.off {
			t.Error(x.title, x.button, ok, n.Disabled)
		}
	}
}
