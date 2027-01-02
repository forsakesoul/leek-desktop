package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

func random() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// Pages are what the browser is left on when it comes back, by how the sign-in
// went.
type Pages struct {
	SignedIn, Canceled, Failed string
	Pending                    string // not known in time
	// In place of SignedIn, Canceled and Failed for SignInToSync.
	Synced, SyncCanceled, SyncFailed string
}

// result is what to leave the browser that came back with.
type result struct {
	page string
	next string // where to send it instead, "" to stay
}

// back is what the browser came back with.
type back struct {
	code    string // "" unless the sign-in was allowed
	refused bool   // it was not, and that is all that was said
}

// SignIn has open take the user to the service in a browser, and waits for the
// browser to come back to this computer. Canceling ctx gives up: before the
// store has been written to, nothing is kept and what the service has issued
// is revoked. A refusal already taken stands all the same. Once the store is
// being written to, what is read back from it decides; where that cannot be
// told either, Load is to be asked again. open runs on a goroutine of its own,
// which ctx does not wait for.
func (c *Client) SignIn(ctx context.Context, open func(address string) error) Status {
	return c.signIn(ctx, open, false)
}

// SignInToSync is SignIn that also asks leave to keep the watchlist for the
// account. Signed in already, it is for the same account or changes nothing:
// whatever goes wrong before the store is written to, the sign-in there is
// stays, and after that what is read back decides, as for SignIn.
func (c *Client) SignInToSync(ctx context.Context, open func(address string) error) Status {
	return c.signIn(ctx, open, true)
}

func (c *Client) signIn(ctx context.Context, open func(address string) error, sync bool) (status Status) {
	// How things stood when this was asked for, which SignInToSync goes by.
	c.mu.Lock()
	uncleared, turn := c.uncleared, c.turn
	var prior record
	var unread error
	if sync && !uncleared {
		prior, unread = c.read()
	}
	c.mu.Unlock()
	switch {
	case uncleared:
		return c.stuck()
	case unread != nil:
		return Status{State: Unreadable}
	}
	// Set by a return for a sign-in given up on rather than failed, and for one
	// that was stored.
	gaveUp, done := false, false
	// ended is what to return for one that came to nothing: SignIn says no more
	// than that, SignInToSync leaves what is there and says so.
	ended := func(f Failure) Status {
		s := Status{State: SignedOut}
		if sync {
			c.mu.Lock()
			s = c.stands()
			c.mu.Unlock()
		}
		if s.State == SignedOut || s.State == SignedIn {
			s.Failure = f
		}
		return s
	}
	failed := func(f Failure) Status {
		if ctx.Err() != nil {
			f, gaveUp = NoFailure, true // which is no failure
		}
		return ended(f)
	}
	p, err := c.discover(ctx)
	if err != nil {
		return failed(Unreachable)
	}
	keys, err := c.keys(ctx, p)
	if err != nil {
		return failed(Unreachable)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return failed(NotCompleted)
	}
	host := listener.Addr().String()
	state, nonce, verifier := random(), random(), random()
	answer := make(chan back, 1)
	outcome := make(chan result, 1)
	website := "" // set once a sign-in with a ticket is stored
	server := &http.Server{
		Handler:           c.callback(ctx, host, state, answer, outcome),
		ReadHeaderTimeout: 10 * time.Second,
		// What it would say holds the address, and so the code.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go server.Serve(listener)
	// Runs with the lock let go, whichever way this returns.
	defer func() {
		switch {
		case done && sync:
			outcome <- result{page: c.pages.Synced}
		case done:
			outcome <- result{c.pages.SignedIn, website}
		case gaveUp && sync:
			outcome <- result{page: c.pages.SyncCanceled}
		case sync:
			outcome <- result{page: c.pages.SyncFailed}
		case gaveUp:
			outcome <- result{page: c.pages.Canceled}
		default:
			outcome <- result{page: c.pages.Failed}
		}
		// The page still on its way to the browser goes first.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			server.Close()
		}
	}()

	redirect := "http://" + host + "/callback"
	challenge := sha256.Sum256([]byte(verifier))
	scopes := scope
	if sync {
		scopes += " " + syncScope
	}
	address := p.Authorization + "?" + url.Values{
		"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {scopes},
		"state": {state}, "nonce": {nonce},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}.Encode()
	opened := make(chan error, 1)
	go func() { opened <- open(address) }()

	timeout := time.NewTimer(c.signInWait)
	defer timeout.Stop()
	came, why, ok := awaitReturn(ctx, opened, answer, timeout.C)
	if !ok {
		return failed(why)
	}
	// Said at the service, so a failure here however ctx stands by now.
	if came.refused {
		gaveUp = true
		return ended(NotCompleted)
	}
	if came.code == "" || ctx.Err() != nil {
		return failed(NotCompleted)
	}

	// From here the service may issue tokens: its answer is waited for even
	// when canceled, so that they can be revoked.
	sent := context.WithoutCancel(ctx)
	asked := c.now()
	t, err := c.token(sent, p, url.Values{
		"grant_type": {"authorization_code"}, "code": {came.code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
	})
	if err != nil {
		return failed(NotCompleted)
	}
	claims, err := c.verify(sent, p, keys, t.IDToken)
	if err != nil || !claims.nonceIs(nonce) || sync && !t.syncs() {
		c.revoke(p, t.RefreshToken)
		return failed(NotCompleted)
	}

	r := record{Sub: claims.Sub, RefreshToken: t.RefreshToken, Nonce: nonce, Grant: random(), Sync: sync}
	stored, replaced, why, became := c.keep(ctx, t, r, asked, prior, turn)
	switch became {
	case unknown:
		// Neither is revoked, as either may be what the store holds. The service
		// may be left with one more leave than is used.
		return stored
	case notThere:
		c.revoke(p, t.RefreshToken)
		if why == NotSaved {
			// Told as things are: a sign-in there was is still there.
			c.mu.Lock()
			s := c.stands()
			c.mu.Unlock()
			if s.State == SignedIn || s.State == SignedOut {
				s.Failure = why
			}
			return s
		}
		return failed(why)
	}
	done = true
	// Only now that the new one is stored is the old one given up.
	if replaced != "" {
		c.revoke(p, replaced)
	}
	// Signed out, or in again, while the old one was being revoked.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turn != stored.Turn {
		return c.stands()
	}
	if !sync {
		website = c.website(t.WebsiteTicket)
	}
	return stored
}

// keep stores r, the sign-in that t came with, if it may take the place of what
// is there, and returns the refresh token it took the place of where that is to
// be revoked. prior and turn are how things stood when r was asked for. became
// says what the store now holds: why r is not there where it does not, and
// status how things stand where that is not known.
func (c *Client) keep(ctx context.Context, t tokens, r record, asked time.Time, prior record, turn uint64) (status Status, replaced string, why Failure, became written) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || c.uncleared {
		return Status{}, "", NotCompleted, notThere
	}
	before, unread := c.stored()
	// The store may have taken long to answer.
	if ctx.Err() != nil {
		return Status{}, "", NotCompleted, notThere
	}
	if r.Sync {
		cur := parse(before)
		switch {
		case unread != nil:
			return Status{}, "", NotSaved, notThere
		// Signed out, or in as another, while the browser was away.
		case c.turn != turn || cur.Sub != prior.Sub:
			if cur.RefreshToken == "" {
				return Status{}, "", NoFailure, notThere
			}
			return Status{}, "", NotCompleted, notThere
		case cur.RefreshToken != "" && cur.Sub != r.Sub:
			return Status{}, "", OtherAccount, notThere
		}
		replaced = cur.RefreshToken
	}
	r.Renewed = c.now()
	switch c.put(r, before, unread) {
	case notThere:
		return Status{}, "", NotSaved, notThere
	case unknown:
		// What was held may be of a sign-in no longer stored.
		c.retry = time.Time{}
		c.turned()
		return Status{State: Unreadable}, "", NoFailure, unknown
	}
	c.retry = time.Time{}
	c.turned()
	c.publish(t, r.Sub, asked)
	return c.signedIn(r), replaced, NoFailure, isThere
}

// stands is the sign-in as the store has it. c.mu is held.
func (c *Client) stands() Status {
	if c.uncleared {
		return c.stuck()
	}
	r, err := c.read()
	switch {
	case err != nil:
		return Status{State: Unreadable}
	case r.RefreshToken == "":
		return Status{State: SignedOut}
	}
	return c.signedIn(r)
}

// awaitReturn waits for the browser. ok is whether came is to be acted on,
// and why the wait ended where it is not.
func awaitReturn(ctx context.Context, opened <-chan error, answer <-chan back, late <-chan time.Time) (came back, why Failure, ok bool) {
	for {
		select {
		case err := <-opened:
			if err != nil {
				return missed(answer, NotCompleted)
			}
			opened = nil
		case came = <-answer:
			return came, NoFailure, true
		case <-late:
			return missed(answer, NotCompleted)
		case <-ctx.Done():
			return missed(answer, NoFailure)
		}
	}
}

// missed ends a wait that something other than the browser ended: as why says,
// unless a refusal is there by then. A code that is there is left unused.
func missed(answer <-chan back, why Failure) (back, Failure, bool) {
	select {
	case came := <-answer:
		if came.refused {
			return came, NoFailure, true
		}
	default:
	}
	return back{}, why, false
}

// callback takes the browser's return. Any program of this computer can call
// the port, so what is not that return is turned away and the wait goes on.
// The first that is one is taken, and answered once ended says how it went.
// ctx is that of the sign-in.
func (c *Client) callback(ctx context.Context, host, state string, answer chan<- back, ended <-chan result) http.Handler {
	var taken atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; "+
			"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Connection", "close")
		q, err := url.ParseQuery(r.URL.RawQuery)
		one := func(name, want string) bool { return len(q[name]) == 1 && q[name][0] == want }
		if err != nil || r.Method != http.MethodGet || r.Host != host || r.URL.Path != "/callback" ||
			!one("state", state) || !one("iss", c.issuer) || !taken.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var came back
		switch {
		case len(q["code"]) == 1 && !q.Has("error"):
			came.code = q["code"][0]
		case !q.Has("code") && one("error", "access_denied"):
			came.refused = true
		}
		since := time.Now()
		answer <- came
		late := time.NewTimer(c.pageWait)
		defer late.Stop()
		// Neither leaving nor running late here stops the sign-in.
		to := result{page: c.pages.Pending}
		select {
		case to = <-ended:
		case <-late.C:
		case <-r.Context().Done():
			return
		}
		c.leave(ctx, w, r, to, since)
	})
}

// leave answers the browser taken at since. Whether to send it on is settled
// here, by how things stand now: of what is ready at once, the wait above
// picks any.
func (c *Client) leave(ctx context.Context, w http.ResponseWriter, r *http.Request, to result, since time.Time) {
	if to.next != "" {
		switch {
		case r.Context().Err() != nil:
			return
		case time.Since(since) >= c.pageWait:
			to.page = c.pages.Pending
		case ctx.Err() != nil:
			// Given up on while it was being stored: signed in, and no further.
		default:
			// Not http.Redirect, which writes the address into the body too.
			w.Header().Set("Location", to.next)
			w.WriteHeader(http.StatusSeeOther)
			return
		}
	}
	_, _ = io.WriteString(w, to.page)
}
