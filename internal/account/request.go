// Requests made as the signed-in account. The access token they carry is held
// here, in memory, and is not handed out.
package account

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// What the service gives an access token, and how long before its end one
	// is no longer sent.
	accessLife  = 10 * time.Minute
	accessSpare = time.Minute
)

// Why Do has no answer. None holds anything of a request or of an answer.
var (
	// ErrSession is that the sign-in asked for is not the one there is.
	ErrSession = errors.New("account: not that sign-in")
	// ErrNotNow is that no access token can be had yet: try later.
	ErrNotNow = errors.New("account: not now")
	// ErrNoAccess is that a renewal brought no access token that can be used.
	ErrNoAccess = errors.New("account: no access")
	// ErrNoAnswer is that the request brought back no whole answer. What it
	// asked for may have been done.
	ErrNoAnswer = errors.New("account: no answer")
	// ErrRequest is a request that Do does not make.
	ErrRequest = errors.New("account: not a request to make")
)

// Request is one to the issuer. Path starts with / and has neither query nor
// fragment; Header holds no more than If-Match, If-None-Match and Content-Type.
type Request struct {
	Method, Path string
	Header       http.Header
	Body         []byte
}

// Response is what came back, whatever its status. With an error it holds Sent,
// and of an answer that broke off its Status and RetryAfter.
type Response struct {
	// Sent is whether the service may have acted on the request, whatever else
	// is returned with it.
	Sent   bool
	Status int
	ETag   string
	// What a 429 or 503 asked to be left alone for.
	RetryAfter time.Duration
	Body       []byte
	// Generation is Watchlist-Generation as the service sent it, "" for none.
	Generation string
}

type access struct {
	token, account string
	from, until    time.Time
}

// b64token of RFC 6750, which is what a header can carry.
var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func (c *Client) mark(sub string) string {
	h := sha256.New()
	for _, part := range []string{c.issuer, clientID, sub} {
		fmt.Fprintf(h, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// turned ends the turn, and with it what was held for it. c.mu is held.
func (c *Client) turned() {
	c.turn++
	c.access, c.dry = nil, time.Time{}
	c.refused, c.replaced = time.Time{}, time.Time{}
}

// publish holds the access token of an answer asked for at from. Where that
// brought none that can be used now, none is asked for again for a while.
// c.mu is held.
func (c *Client) publish(t tokens, sub string, from time.Time) {
	c.access, c.dry = nil, time.Time{}
	var token, kind string
	var seconds float64
	if json.Unmarshal(t.AccessToken, &token) == nil && bearer.MatchString(token) &&
		json.Unmarshal(t.TokenType, &kind) == nil && strings.EqualFold(kind, "Bearer") &&
		json.Unmarshal(t.ExpiresIn, &seconds) == nil {
		life := time.Duration(min(max(seconds, 0), accessLife.Seconds())*float64(time.Second)) - accessSpare
		// By the wall clock: the other stands still while the computer sleeps.
		from = from.Round(0)
		c.access = &access{token: token, account: c.mark(sub), from: from, until: from.Add(life)}
	}
	// The answer may have been long enough in coming to use it all up.
	if !c.usable(c.access) {
		c.access, c.dry = nil, c.now().Add(retryAfter)
	}
}

// usable is whether a may be sent now. c.mu is held.
func (c *Client) usable(a *access) bool {
	now := c.now()
	return a != nil && !now.Before(a.from) && now.Before(a.until)
}

// Do makes req as the sign-in that account and turn name, renewing it first if
// no access token is at hand. An answer that arrives once that sign-in is over,
// or while the store does not say, is dropped. A 401 has the token replaced and
// req made once more, but only one token is replaced so in an hour: a 401 to
// the next, or to req made again, is returned, and nothing more is asked for an
// hour. Status is how the sign-in stands on return. Whichever the error, Sent
// of the Response says whether the service may have acted on req.
func (c *Client) Do(ctx context.Context, account string, turn uint64, req Request) (Response, Status, error) {
	header := http.Header{}
	for name, values := range req.Header {
		switch name = http.CanonicalHeaderKey(name); name {
		case "If-Match", "If-None-Match", "Content-Type":
			header[name] = values
		default:
			return Response{}, c.standing(), ErrRequest
		}
	}
	u, err := url.Parse(c.issuer + req.Path)
	if !strings.HasPrefix(req.Path, "/") || strings.ContainsAny(req.Path, "?#") || err != nil || u.Scheme+"://"+u.Host != c.issuer {
		return Response{}, c.standing(), ErrRequest
	}
	for again := false; ; again = true {
		used, status, err := c.authorize(ctx, account, turn)
		if err != nil {
			return Response{}, status, err
		}
		res, err := c.send(ctx, req.Method, u.String(), header, req.Body, used.token)
		c.mu.Lock()
		_, status, gone := c.session(account, turn)
		// A late answer changes nothing of a later sign-in or token.
		held := false
		if gone == nil && res.Status == http.StatusUnauthorized && c.access == used {
			c.access = nil
			if now := c.now(); again || now.Before(c.replaced) {
				c.refused, held = now.Add(retryAfter), true
			} else {
				c.replaced = now.Add(retryAfter)
			}
		}
		c.mu.Unlock()
		switch {
		case gone != nil:
			return Response{Sent: res.Sent}, status, gone
		case err != nil:
			return res, status, err
		case res.Status != http.StatusUnauthorized || again || held:
			return res, status, nil
		}
	}
}

// standing is how the sign-in stands, for a return that has asked for nothing.
func (c *Client) standing() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, status, _ := c.session("", 0)
	return status
}

// session reads the sign-in and says whether it is the one of account and turn.
// c.mu is held.
func (c *Client) session(account string, turn uint64) (record, Status, error) {
	if c.uncleared {
		return record{}, c.stuck(), ErrSession
	}
	r, err := c.read()
	switch {
	case err != nil:
		return r, Status{State: Unreadable}, ErrNotNow
	case r.RefreshToken == "":
		return r, Status{State: SignedOut}, ErrSession
	case c.mark(r.Sub) != account || c.turn != turn:
		return r, c.signedIn(r), ErrSession
	}
	return r, c.signedIn(r), nil
}

// authorize is an access token for the sign-in of account and turn. Only one
// renewal is made for those who ask at once: each looks again once it has the
// lock.
func (c *Client) authorize(ctx context.Context, account string, turn uint64) (*access, Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, status, err := c.session(account, turn)
	if err != nil {
		return nil, status, err
	}
	before := c.access
	switch {
	case ctx.Err() != nil:
		return nil, status, ctx.Err()
	case c.now().Before(c.refused):
		return nil, status, ErrNoAccess
	// The account too: the store may be written by other than this client.
	case c.usable(before) && before.account == account:
		return before, status, nil
	case c.now().Before(c.retry):
		return nil, status, ErrNotNow
	case c.now().Before(c.dry):
		return nil, status, ErrNoAccess
	}
	status = c.renew(ctx, r)
	switch {
	case status.State != SignedIn:
		return nil, status, ErrSession
	case ctx.Err() != nil:
		return nil, status, ctx.Err()
	// Published just now, and found usable then.
	case c.access != nil && c.access != before:
		return c.access, status, nil
	case c.now().Before(c.retry):
		return nil, status, ErrNotNow
	}
	return nil, status, ErrNoAccess
}

// send makes one request, with the same client as all others: no cookie, no
// redirect followed. An answer that breaks off or runs over is none.
//
// Sent is set once there is a connection to write to: how much of the request
// got through one is not guessed at.
func (c *Client) send(ctx context.Context, method, address string, header http.Header, body []byte, token string) (Response, error) {
	sent := false
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { sent = true }})
	req, err := http.NewRequestWithContext(traced, method, address, bytes.NewReader(body))
	if err != nil {
		return Response{}, ErrRequest
	}
	req.Header = header.Clone()
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Response{Sent: sent}, ctx.Err()
		}
		return Response{Sent: sent}, ErrNoAnswer
	}
	defer res.Body.Close()
	out := Response{Sent: true, Status: res.StatusCode, ETag: res.Header.Get("ETag"), Generation: res.Header.Get("Watchlist-Generation")}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
		out.RetryAfter = max(asked(res.Header.Get("Retry-After"), c.now()), 0)
	}
	out.Body, err = io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(out.Body) > maxBody {
		// Called off by the caller, and not an answer that broke off.
		failure := ErrNoAnswer
		if err != nil && ctx.Err() != nil {
			failure = ctx.Err()
		}
		// The status of a 401 still tells that the token is no good, and a wait
		// asked for stands.
		return Response{Sent: true, Status: out.Status, RetryAfter: out.RetryAfter}, failure
	}
	return out, nil
}
