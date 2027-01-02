// Package account signs in to a Forsakesoul account, with OpenID Connect in
// the system's browser, and keeps the sign-in alive. Only a refresh token and
// what is needed to check its answers are stored. Nothing of the app's data is
// sent, and nothing here logs: what it hands back is a state and a kind of
// failure, never a token, an address or an error's text.
package account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const (
	clientID = "probelet-desktop"
	scope    = "openid"
	// The scope that lets the watchlist be read and written.
	syncScope = "watchlist"

	renewEvery = 24 * time.Hour
	retryAfter = time.Hour
	// No token outlives this, so no wait need be longer.
	longestWait = 90 * 24 * time.Hour
	signInWait  = 15 * time.Minute
	// How long a browser that has come back waits to be told how it went.
	pageWait = 25 * time.Second
	// For revoking what is not to be kept, which nothing may cancel.
	revokeWait = 5 * time.Second
)

// Secrets is where the system keeps secrets. Get fails with ErrNotFound when
// there is none under key; any other error means it cannot be told.
type Secrets interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// ErrNotFound is what Secrets.Get fails with when nothing is stored.
var ErrNotFound = errors.New("account: no such secret")

// errNotRead is for put, where what was there is not asked after.
var errNotRead = errors.New("account: not read")

// State is how the sign-in stands.
type State int

const (
	SignedOut State = iota
	SignedIn
	Unreadable // the system's store does not say
	Uncleared  // signed out, but the store still holds the sign-in
)

// Failure is why the last thing done did not go as meant.
type Failure int

const (
	NoFailure    Failure = iota
	Unreachable          // the account service did not answer
	NotCompleted         // the sign-in was refused, given up on or not accepted
	NotSaved             // the store did not take the sign-in
	Expired              // the service no longer takes the refresh token
	SignInAgain          // a renewal was answered, and cannot be kept
	Unconfirmed          // signed out here, which the service did not confirm
	OtherAccount         // the browser came back with another account
)

// Status is all that is told of the sign-in.
type Status struct {
	State   State
	Failure Failure
	// When it was last renewed, and no renewal is before Retry.
	Renewed, Retry time.Time
	// Account stands for who is signed in where, "" for no one, and does not
	// give the identifier away. Turn counts, in this process, the sign-ins made
	// and ended: what was read in one turn does not belong to another.
	Account string
	Turn    uint64
	// Grant is one sign-in, from its making to its end, across runs: a renewal
	// keeps it and signing in again does not. "" if it has none.
	Grant string
	// Sync is that this sign-in may read and write the watchlist.
	Sync bool
}

// Due reports whether it is time to renew: a day after the last renewal, or
// at once when that is said to be in the future.
func (s Status) Due(now time.Time) bool {
	return s.State == SignedIn && !now.Before(s.Retry) &&
		(now.Sub(s.Renewed) >= renewEvery || s.Renewed.After(now))
}

type record struct {
	Sub          string    `json:"sub,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Nonce        string    `json:"nonce,omitempty"`
	Renewed      time.Time `json:"renewed,omitzero"`
	// In the one record with the token, so that neither is there without the
	// other. One stored before there was such a thing has none.
	Grant string `json:"grant,omitempty"`
	Sync  bool   `json:"sync,omitempty"`
}

// Client is one sign-in at one issuer. Its methods may be called from any
// goroutine, and what changes the store runs one at a time.
type Client struct {
	issuer  string
	key     string
	secrets Secrets
	http    *http.Client
	now     func() time.Time
	pages   Pages
	// How long SignIn waits for the browser, and the browser for SignIn.
	signInWait, pageWait time.Duration

	mu    sync.Mutex
	retry time.Time
	// Set when the sign-in could not be taken out of the store: it is not to
	// be used again, and why is what to say once it is gone.
	uncleared bool
	why       Failure
	turn      uint64
	// Kept in memory only, one value to a token published: which one a request
	// carried is told by it and not by its text. No renewal is made for one
	// before dry, and no request before refused. A 401 before replaced has
	// passed is the second within an hour, whichever requests the two were of.
	access                 *access
	dry, refused, replaced time.Time
}

var loopback = regexp.MustCompile(`^http://127\.0\.0\.1:([1-9]\d{0,4})$`)

// New is a client of issuer, which must be an https origin, or a port of
// 127.0.0.1 for trying. transport carries the requests; pages are what the
// browser is shown once it has come back.
func New(issuer string, secrets Secrets, transport http.RoundTripper, pages Pages) (*Client, error) {
	if !validIssuer(issuer) {
		return nil, errors.New("account: not an issuer")
	}
	return &Client{
		issuer: issuer, key: "account " + issuer, secrets: secrets, now: time.Now, pages: pages,
		signInWait: signInWait, pageWait: pageWait,
		http: &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
			// A redirect would take a code or a token somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func validIssuer(issuer string) bool {
	if m := loopback.FindStringSubmatch(issuer); m != nil {
		port, err := strconv.Atoi(m[1])
		return err == nil && port <= 65535
	}
	u, err := url.Parse(issuer)
	return err == nil && u.Hostname() != "" && u.User == nil && issuer == "https://"+u.Host
}

// stored is the store's entry as it stands, nil where there is none.
func (c *Client) stored() ([]byte, error) {
	b, err := c.secrets.Get(c.key)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return b, err
}

// parse is the record in an entry, a zero one when signed out. One that cannot
// be made out is no sign-in, and the next writes over it.
func parse(b []byte) record {
	var r record
	if json.Unmarshal(b, &r) != nil || r.RefreshToken == "" {
		return record{}
	}
	return r
}

// read is what is stored, a zero record when signed out.
func (c *Client) read() (record, error) {
	b, err := c.stored()
	if err != nil {
		return record{}, err
	}
	return parse(b), nil
}

// written is what became of a record put in the store.
type written int

const (
	isThere  written = iota // the store holds it
	notThere                // the store holds what it held
	unknown                 // it cannot be told which, if either
)

// put stores r over before, the entry there was, which failed to be read where
// unread is set. A store may fail a write that it has made, so that after a
// failure it is what reads back that counts. Nothing is written a second time:
// that could fail in the same way.
func (c *Client) put(r record, before []byte, unread error) written {
	b, err := json.Marshal(r)
	if err != nil {
		return notThere
	}
	if c.secrets.Set(c.key, b) == nil {
		return isThere
	}
	after, err := c.stored()
	switch {
	case err != nil:
		return unknown
	case bytes.Equal(after, b):
		return isThere
	case unread == nil && bytes.Equal(after, before):
		return notThere
	}
	return unknown
}

func (c *Client) write(r record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return c.secrets.Set(c.key, b)
}

// clear takes the sign-in out of the store, by an empty one where it cannot be
// deleted, and says how things stand. why is the failure to show once it is
// out: until then nothing is to be claimed. A write that fails and was made all
// the same is taken for not made, which claims no more than is so.
func (c *Client) clear(why Failure) Status {
	c.retry = time.Time{}
	c.turned()
	if c.secrets.Delete(c.key) != nil && c.write(record{}) != nil {
		c.uncleared, c.why = true, why
		return c.stuck()
	}
	c.uncleared, c.why = false, NoFailure
	return Status{State: SignedOut, Failure: why}
}

func (c *Client) stuck() Status { return Status{State: Uncleared} }

func (c *Client) signedIn(r record) Status {
	return Status{State: SignedIn, Renewed: r.Renewed, Retry: c.retry, Account: c.mark(r.Sub), Turn: c.turn, Grant: r.Grant, Sync: r.Sync}
}

// Load says how the sign-in stands by the store. Where the store could not be
// cleared it tries that again, and never takes what it finds for a sign-in.
func (c *Client) Load() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uncleared {
		return c.clear(c.why)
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

// Renew trades the refresh token for a new one, if it is due. The token is
// good once: it is sent only when all that checks the answer is at hand, and
// ctx does not stop what has been sent from being taken in.
func (c *Client) Renew(ctx context.Context) Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uncleared {
		return c.stuck()
	}
	old, err := c.read()
	switch {
	case err != nil:
		return Status{State: Unreadable}
	case old.RefreshToken == "":
		return Status{State: SignedOut}
	}
	if !c.signedIn(old).Due(c.now()) {
		return c.signedIn(old)
	}
	return c.renew(ctx, old)
}

// renew trades the refresh token of old, due or not. c.mu is held.
func (c *Client) renew(ctx context.Context, old record) Status {
	later := func(wait time.Duration) Status {
		// Given up on before anything was sent, which is no failure.
		if ctx.Err() == nil {
			c.retry = c.now().Add(min(max(wait, retryAfter), longestWait))
		}
		return c.signedIn(old)
	}
	p, err := c.discover(ctx)
	if err != nil {
		return later(waitAsked(err))
	}
	keys, err := c.keys(ctx, p)
	if err != nil {
		return later(waitAsked(err))
	}
	if ctx.Err() != nil {
		return c.signedIn(old)
	}
	ctx = context.WithoutCancel(ctx)
	sent := c.now()
	t, err := c.token(ctx, p, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old.RefreshToken}})
	if e := (*refused)(nil); errors.As(err, &e) && e.status == http.StatusBadRequest && e.code == "invalid_grant" {
		return c.clear(Expired)
	}
	if err != nil {
		return later(waitAsked(err))
	}
	claims, err := c.verify(ctx, p, keys, t.IDToken)
	// A renewal may leave the nonce out, and that alone is passed over.
	if err != nil || claims.Sub != old.Sub || claims.Nonce != nil && !claims.nonceIs(old.Nonce) {
		c.revoke(p, t.RefreshToken)
		return c.clear(SignInAgain)
	}
	next := record{Sub: old.Sub, RefreshToken: t.RefreshToken, Nonce: old.Nonce, Renewed: c.now(), Grant: old.Grant, Sync: old.Sync}
	// The old token is spent: nothing but the new one in the store goes on.
	if c.put(next, nil, errNotRead) != isThere {
		c.revoke(p, t.RefreshToken)
		return c.clear(SignInAgain)
	}
	c.retry = time.Time{}
	// Only now that what it came with is checked and stored.
	c.publish(t, next.Sub, sent)
	return c.signedIn(next)
}

// SignOut clears this computer first, then has the service revoke the token.
func (c *Client) SignOut(ctx context.Context) Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.read()
	if err == nil && r.RefreshToken == "" && !c.uncleared {
		return Status{State: SignedOut}
	}
	why := Unconfirmed
	cleared := c.clear(NoFailure)
	// Without the token there is nothing to revoke, and so no confirmation.
	if err == nil && r.RefreshToken != "" {
		if p, err := c.discover(ctx); err == nil && c.revoke(p, r.RefreshToken) == nil {
			why = NoFailure
		}
	}
	if cleared.State == Uncleared {
		c.why = why
	} else {
		cleared.Failure = why
	}
	return cleared
}
