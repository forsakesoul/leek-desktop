package account

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

// asks is a browser that comes back, having said what was asked for, once
// meanwhile has run. change alters how it comes back.
func asks(t *testing.T, s *service, scopes chan<- string, meanwhile func(), change func(url.Values, *http.Request)) func(string) error {
	return func(address string) error {
		u, err := url.Parse(address)
		if err != nil {
			return err
		}
		if scopes != nil {
			scopes <- u.Query().Get("scope")
		}
		if meanwhile != nil {
			meanwhile()
		}
		comeBack(t, s, address, change)
		return nil
	}
}

func as(s *service, sub string) {
	s.set(func() { s.claims = func(m map[string]any) { m["sub"] = sub } })
}

func TestSignInToSyncFromSignedOutIsASignInWithTheWatchlist(t *testing.T) {
	s := newService(t)
	s.ticket = "0123456789012345678901234567890123456789012"
	c, m := client(t, s)
	scopes := make(chan string, 2)
	got := c.SignInToSync(context.Background(), asks(t, s, scopes, nil, nil))
	if got.State != SignedIn || got.Failure != NoFailure || !got.Sync || got.Grant == "" || !held(t, c, m).Sync {
		t.Fatal(got.State, got.Failure, got.Sync)
	}
	if asked := <-scopes; asked != "openid watchlist" {
		t.Fatal(asked)
	}
	later(c, s, renewEvery)
	if renewed := c.Renew(context.Background()); !renewed.Sync || renewed.Grant != got.Grant || !held(t, c, m).Sync {
		t.Fatal("a renewal lost the leave")
	}
	// A plain sign-in asks for what it did, and has no leave.
	plain := c.SignIn(context.Background(), asks(t, s, scopes, nil, nil))
	if asked := <-scopes; asked != "openid" || plain.Sync || held(t, c, m).Sync {
		t.Fatal(asked, plain.Sync)
	}
}

func TestTheBrowserIsToldWhichLeaveItGave(t *testing.T) {
	s := newService(t)
	s.ticket = "0123456789012345678901234567890123456789012"
	c, _ := signedIn(t, s)
	for _, x := range []struct {
		sub, page string
	}{{"sub-secret", "synced"}, {"other", "sync failed"}} {
		as(s, x.sub)
		page := make(chan string, 1)
		c.SignInToSync(context.Background(), func(address string) error {
			_, body := comeBack(t, s, address, nil)
			page <- body
			return nil
		})
		// Nor is the browser sent to the website, ticket or not.
		if got := <-page; got != x.page {
			t.Error(x.sub, got)
		}
	}
}

func TestLeaveForTheAccountSignedInTakesThePlaceOfTheSignIn(t *testing.T) {
	for name, fails := range map[string]bool{"the old one revoked": false, "the old one not revoked": true} {
		s := newService(t)
		c, m := signedIn(t, s)
		before := c.Load()
		if before.Sync {
			t.Fatal("a plain sign-in may sync")
		}
		if fails {
			s.set(func() { s.status["/revoke"] = 500 })
		}
		got := c.SignInToSync(context.Background(), asks(t, s, nil, nil, nil))
		if got.State != SignedIn || got.Failure != NoFailure || !got.Sync || got.Grant == before.Grant || got.Turn <= before.Turn || got.Account != before.Account {
			t.Fatal(name, got.State, got.Failure, got.Sync)
		}
		_, revoked := s.count()
		if held(t, c, m).RefreshToken != "refresh-2" || !fails && !slices.Equal(revoked, []string{"refresh-1"}) {
			t.Fatal(name, revoked)
		}
	}
}

// Whatever goes wrong, what was signed in stays as it was.
func TestLeaveNotGivenLeavesTheSignInAsItWas(t *testing.T) {
	refuse := func(q url.Values, _ *http.Request) { q.Del("code"); q.Set("error", "access_denied") }
	type run struct {
		open   func(t *testing.T, s *service, c *Client, m *store, cancel func()) func(string) error
		want   Failure
		issued bool // tokens were, and are to be revoked
	}
	back := func(before func(*service, *store), change func(url.Values, *http.Request)) func(*testing.T, *service, *Client, *store, func()) func(string) error {
		return func(t *testing.T, s *service, _ *Client, m *store, _ func()) func(string) error {
			return asks(t, s, nil, func() {
				if before != nil {
					before(s, m)
				}
			}, change)
		}
	}
	for name, x := range map[string]run{
		"refused": {back(nil, refuse), NotCompleted, false},
		"given up on": {func(_ *testing.T, _ *service, _ *Client, _ *store, cancel func()) func(string) error {
			return func(string) error { cancel(); return nil }
		}, NoFailure, false},
		"no browser": {func(*testing.T, *service, *Client, *store, func()) func(string) error {
			return func(string) error { return errors.New("none") }
		}, NotCompleted, false},
		"no answer for the code":  {back(func(s *service, _ *store) { s.set(func() { s.status["/token"] = 500 }) }, nil), NotCompleted, false},
		"another account":         {back(func(s *service, _ *store) { as(s, "other") }, nil), OtherAccount, true},
		"the watchlist left out":  {back(func(s *service, _ *store) { s.set(func() { s.grant = map[string]any{"scope": "openid"} }) }, nil), NotCompleted, true},
		"a scope that is no text": {back(func(s *service, _ *store) { s.set(func() { s.grant = map[string]any{"scope": 7} }) }, nil), NotCompleted, true},
		"not stored": {back(func(_ *service, m *store) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.setErr = errors.New("full")
		}, nil), NotSaved, true},
	} {
		s := newService(t)
		a := &api{}
		s.api = func(w http.ResponseWriter, r *http.Request) {
			a.tokens = append(a.tokens, r.Header.Get("Authorization"))
		}
		c, m := signedIn(t, s)
		before := c.Load()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		got := c.SignInToSync(ctx, x.open(t, s, c, m, cancel))
		want := before
		want.Failure = x.want
		if got != want || held(t, c, m).RefreshToken != "refresh-1" {
			t.Error(name, got.State, got.Failure)
		}
		_, revoked := s.count()
		if x.issued && !slices.Equal(revoked, []string{"refresh-2"}) || !x.issued && len(revoked) != 0 {
			t.Error(name, "revoked", revoked)
		}
		// The token held is still that of the sign-in.
		if _, _, err := ask(c, get); err != nil || !slices.Equal(a.tokens, []string{"Bearer access-1"}) {
			t.Error(name, err, len(a.tokens))
		}
	}
}

func TestWhileTheBrowserIsAwayTheSignInGoesOn(t *testing.T) {
	// A renewal: what it brought is what gets revoked.
	s := newService(t)
	c, m := signedIn(t, s)
	got := c.SignInToSync(context.Background(), asks(t, s, nil, func() {
		later(c, s, renewEvery)
		s.set(func() { s.nonce = held(t, c, m).Nonce })
		if r := c.Renew(context.Background()); held(t, c, m).RefreshToken != "refresh-2" {
			t.Error("not renewed", r.Failure)
		}
	}, nil))
	_, revoked := s.count()
	if got.State != SignedIn || got.Failure != NoFailure || !got.Sync || held(t, c, m).RefreshToken != "refresh-3" || !slices.Equal(revoked, []string{"refresh-2"}) {
		t.Fatal(got.State, got.Failure, revoked)
	}

	for name, x := range map[string]struct {
		meanwhile func(t *testing.T, s *service, c *Client)
		state     State
		failure   Failure
		revoked   []string
	}{
		"signed out": {func(_ *testing.T, _ *service, c *Client) { c.SignOut(context.Background()) },
			SignedOut, NoFailure, []string{"refresh-1", "refresh-2"}},
		"signed in as another": {func(t *testing.T, s *service, c *Client) {
			as(s, "other")
			c.SignIn(context.Background(), browser(t, s))
		}, SignedIn, NotCompleted, []string{"refresh-3"}},
		"signed in again": {func(t *testing.T, s *service, c *Client) {
			c.SignOut(context.Background())
			c.SignIn(context.Background(), browser(t, s))
		}, SignedIn, NotCompleted, []string{"refresh-1", "refresh-3"}},
	} {
		s := newService(t)
		c, m := signedIn(t, s)
		var between Status
		got := c.SignInToSync(context.Background(), asks(t, s, nil, func() {
			x.meanwhile(t, s, c)
			between = c.Load()
		}, nil))
		between.Failure = x.failure
		_, revoked := s.count()
		if got.State != x.state || got != between || !slices.Equal(revoked, x.revoked) || x.state == SignedIn && held(t, c, m).Sync {
			t.Error(name, got.State, got.Failure, revoked)
		}
	}
}

func TestLeaveIsNotAskedWhereTheStoreDoesNotSay(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	m.getErr = errors.New("locked")
	if got := c.SignInToSync(context.Background(), func(string) error { t.Error("opened"); return nil }); got.State != Unreadable {
		t.Fatal(got.State)
	}
}

func TestAnAnswerUnderTheOldLeaveIsDropped(t *testing.T) {
	for _, status := range []int{200, 401} {
		reached, release := make(chan struct{}, 1), make(chan struct{})
		s, c, _, a := withAPI(t, func(n int, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				reached <- struct{}{}
				<-release
				w.WriteHeader(status)
			}
		})
		old := c.Load()
		done := make(chan error, 1)
		go func() {
			res, _, err := c.Do(context.Background(), old.Account, old.Turn, get)
			if res.Body != nil || res.Status != 0 {
				t.Error("handed out")
			}
			done <- err
		}()
		<-reached
		if got := c.SignInToSync(context.Background(), asks(t, s, nil, nil, nil)); !got.Sync {
			t.Fatal(got.Failure)
		}
		close(release)
		if err := <-done; !errors.Is(err, ErrSession) {
			t.Error(status, err)
		}
		if _, _, err := ask(c, get); err != nil || posts(s) != 2 || a.tokens[1] != "access-2" {
			t.Error(status, err, posts(s))
		}
	}
}

func TestTheGenerationAndARefusalForWantOfLeave(t *testing.T) {
	_, c, m, a := withAPI(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		switch n {
		case 1:
			w.Header().Set("Watchlist-Generation", "g-1")
			io.WriteString(w, "list")
		case 2:
			w.WriteHeader(403)
		case 3:
			w.Header().Set("Watchlist-Generation", "g-2")
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "half")
		}
	})
	if res, _, err := ask(c, get); err != nil || res.Generation != "g-1" {
		t.Fatal(res.Generation, err)
	}
	res, status, err := ask(c, get)
	if err != nil || res.Status != 403 || res.Generation != "" || status.State != SignedIn || held(t, c, m).RefreshToken != "refresh-1" || a.count() != 2 {
		t.Fatal(res.Status, status.State, err, a.count())
	}
	if res, _, err := ask(c, get); !errors.Is(err, ErrNoAnswer) || res.Generation != "" {
		t.Fatal(res.Generation, err)
	}
}

// A sign-in for the sync has pages of its own however it ends, from signed in
// or out; a plain one keeps those it had.
func TestEachEndOfASignInHasItsPage(t *testing.T) {
	type spoiled struct {
		change func(url.Values, *http.Request)
		before func(t *testing.T, s *service, c *Client, m *store)
		cancel bool // given up on in the app while the tokens are on their way
	}
	for name, x := range map[string]struct {
		spoiled
		plain, sync string
		signedInNow bool // only a sign-in there is can be another account's
	}{
		"done":     {plain: "in", sync: "synced"},
		"refused":  {spoiled: spoiled{change: func(q url.Values, _ *http.Request) { q.Del("code"); q.Set("error", "access_denied") }}, plain: "canceled", sync: "sync canceled"},
		"given up": {spoiled: spoiled{cancel: true}, plain: "canceled", sync: "sync canceled"},
		"no tokens": {spoiled: spoiled{before: func(_ *testing.T, s *service, _ *Client, _ *store) {
			s.set(func() { s.status["/token"] = 500 })
		}}, plain: "failed", sync: "sync failed"},
		"another account": {spoiled: spoiled{before: func(_ *testing.T, s *service, _ *Client, _ *store) { as(s, "other") }},
			plain: "in", sync: "sync failed", signedInNow: true},
		"not saved": {spoiled: spoiled{before: func(_ *testing.T, _ *service, _ *Client, m *store) { m.setErr = errors.New("locked") }},
			plain: "failed", sync: "sync failed"},
		"not known if saved": {spoiled: spoiled{before: func(_ *testing.T, _ *service, c *Client, m *store) {
			c.secrets = &failingStore{store: m, did: "unreadable"}
		}}, plain: "failed", sync: "sync failed"},
	} {
		for _, signed := range []bool{false, true} {
			if x.signedInNow && !signed {
				continue
			}
			for _, sync := range []bool{false, true} {
				s := newService(t)
				c, m := client(t, s)
				if signed {
					c, m = signedIn(t, s)
				}
				if x.before != nil {
					x.before(t, s, c, m)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				open, pages := returning(t, s, x.change)
				signIn := c.SignIn
				want := x.plain
				if sync {
					signIn, want = c.SignInToSync, x.sync
				}
				if x.cancel {
					hold, release := holdTokens(s)
					done := make(chan struct{})
					go func() { defer close(done); signIn(ctx, open) }()
					<-hold
					cancel()
					release()
					<-done
				} else {
					signIn(ctx, open)
				}
				if page := <-pages; page != (shown{200, want}) {
					t.Errorf("%s, signed in %v, sync %v: %q, want %q", name, signed, sync, page.page, want)
				}
			}
		}
	}
}
