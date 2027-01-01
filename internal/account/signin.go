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
	"time"
)

func random() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// SignIn has open take the user to the service in a browser, and waits for the
// browser to come back to this computer. Canceling ctx gives up: nothing is
// kept, and what the service has issued by then is revoked. open runs on a
// goroutine of its own, which ctx does not wait for.
func (c *Client) SignIn(ctx context.Context, open func(address string) error) Status {
	c.mu.Lock()
	uncleared := c.uncleared
	c.mu.Unlock()
	if uncleared {
		return c.stuck()
	}
	failed := func(f Failure) Status {
		if ctx.Err() != nil {
			f = NoFailure // given up on, which is no failure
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
	answer := make(chan string, 1) // the code, "" for none
	server := &http.Server{
		Handler:           c.callback(host, state, answer),
		ReadHeaderTimeout: 10 * time.Second,
		// What it would say holds the address, and so the code.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go server.Serve(listener)
	defer func() {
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

	timeout := time.NewTimer(signInWait)
	defer timeout.Stop()
	var code string
wait:
	for {
		select {
		case err := <-opened:
			if err != nil {
				return failed(NotCompleted)
			}
			opened = nil
		case code = <-answer:
			break wait
		case <-timeout.C:
			return failed(NotCompleted)
		case <-ctx.Done():
			return failed(NoFailure)
		}
	}
	if code == "" || ctx.Err() != nil {
		return failed(NotCompleted)
	}

	// From here the service may issue tokens: its answer is waited for even
	// when canceled, so that they can be revoked.
	sent := context.WithoutCancel(ctx)
	t, err := c.token(sent, p, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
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

// callback takes the browser's return. Any program of this computer can call
// the port, so what is not that return is turned away and the wait goes on.
func (c *Client) callback(host, state string, answer chan<- string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Connection", "close")
		q, err := url.ParseQuery(r.URL.RawQuery)
		one := func(name, want string) bool { return len(q[name]) == 1 && q[name][0] == want }
		if err != nil || r.Method != http.MethodGet || r.Host != host || r.URL.Path != "/callback" ||
			!one("state", state) || !one("iss", c.issuer) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		code := ""
		if !q.Has("error") && len(q["code"]) == 1 {
			code = q["code"][0]
		}
		select {
		case answer <- code:
			// Whether it worked is not yet known, and is not claimed.
			_, _ = io.WriteString(w, c.page)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
}
