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
}

// back is what the browser came back with.
type back struct {
	code    string // "" unless the sign-in was allowed
	refused bool   // it was not, and that is all that was said
}

// SignIn has open take the user to the service in a browser, and waits for the
// browser to come back to this computer. Canceling ctx gives up: before the
// store has been written to, nothing is kept and what the service has issued
// is revoked. A refusal already taken stands all the same. open runs on a
// goroutine of its own, which ctx does not wait for.
func (c *Client) SignIn(ctx context.Context, open func(address string) error) (status Status) {
	c.mu.Lock()
	uncleared := c.uncleared
	c.mu.Unlock()
	if uncleared {
		return c.stuck()
	}
	// Set by a return for a sign-in given up on rather than failed.
	gaveUp := false
	failed := func(f Failure) Status {
		if ctx.Err() != nil {
			f, gaveUp = NoFailure, true // which is no failure
		}
		return Status{State: SignedOut, Failure: f}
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
	page := make(chan string, 1) // what to leave the browser on
	server := &http.Server{
		Handler:           c.callback(host, state, answer, page),
		ReadHeaderTimeout: 10 * time.Second,
		// What it would say holds the address, and so the code.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go server.Serve(listener)
	// Runs with the lock let go, whichever way this returns.
	defer func() {
		switch {
		case status.State == SignedIn:
			page <- c.pages.SignedIn
		case gaveUp:
			page <- c.pages.Canceled
		default:
			page <- c.pages.Failed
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
	address := p.Authorization + "?" + url.Values{
		"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {scope},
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
		return Status{State: SignedOut, Failure: NotCompleted}
	}
	if came.code == "" || ctx.Err() != nil {
		return failed(NotCompleted)
	}

	// From here the service may issue tokens: its answer is waited for even
	// when canceled, so that they can be revoked.
	sent := context.WithoutCancel(ctx)
	t, err := c.token(sent, p, url.Values{
		"grant_type": {"authorization_code"}, "code": {came.code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
	})
	if err != nil {
		return failed(NotCompleted)
	}
	claims, err := c.verify(sent, p, keys, t.IDToken)
	if err != nil || !claims.nonceIs(nonce) {
		c.revoke(p, t.RefreshToken)
		return failed(NotCompleted)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || c.uncleared {
		c.revoke(p, t.RefreshToken)
		return failed(NotCompleted)
	}
	r := record{Sub: claims.Sub, RefreshToken: t.RefreshToken, Nonce: nonce, Renewed: c.now()}
	if c.write(r) != nil {
		c.revoke(p, t.RefreshToken)
		return failed(NotSaved)
	}
	c.retry = time.Time{}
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
// The first that is one is taken, and answered once page says how it went.
func (c *Client) callback(host, state string, answer chan<- back, page <-chan string) http.Handler {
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
		answer <- came
		late := time.NewTimer(c.pageWait)
		defer late.Stop()
		// Neither leaving nor running late here stops the sign-in.
		said := c.pages.Pending
		select {
		case said = <-page:
		case <-late.C:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, said)
	})
}
