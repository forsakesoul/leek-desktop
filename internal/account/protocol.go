package account

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxBody = 64 << 10
	// How far this computer's clock may be behind the service's.
	skew = 5 * time.Minute
)

var errAnswer = errors.New("account: unusable answer")

// refused is an answer other than 200.
type refused struct {
	status int
	code   string        // OAuth's
	wait   time.Duration // what the service asked for
}

func (*refused) Error() string { return "account: refused" }

// waitAsked is how long the answer err stands for asked to be left alone.
func waitAsked(err error) time.Duration {
	if e := (*refused)(nil); errors.As(err, &e) {
		return e.wait
	}
	return 0
}

// do sends a request and returns what a 200 holds. A body that breaks off or
// runs over is not read at all, neither for its tokens nor for its error.
func (c *Client) do(ctx context.Context, address string, form url.Values) ([]byte, error) {
	method, body := http.MethodGet, io.Reader(nil)
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err == nil && len(b) > maxBody {
		err = errAnswer
	}
	if res.StatusCode != http.StatusOK {
		e := &refused{status: res.StatusCode}
		var said struct {
			Error string `json:"error"`
		}
		if err == nil && json.Unmarshal(b, &said) == nil {
			e.code = said.Error
		}
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
			e.wait = asked(res.Header.Get("Retry-After"), c.now())
		}
		return nil, e
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

// asked is the wait a Retry-After header names, in seconds or as a date.
func asked(header string, now time.Time) time.Duration {
	if n, err := strconv.ParseInt(header, 10, 64); err == nil {
		return time.Duration(min(max(n, 0), int64(longestWait/time.Second))) * time.Second
	}
	if at, err := http.ParseTime(header); err == nil {
		return at.Sub(now)
	}
	return 0
}

type provider struct {
	Issuer        string `json:"issuer"`
	Authorization string `json:"authorization_endpoint"`
	Token         string `json:"token_endpoint"`
	JWKS          string `json:"jwks_uri"`
	Revocation    string `json:"revocation_endpoint"`
}

// discover reads where the service's endpoints are, all of them its own.
func (c *Client) discover(ctx context.Context) (provider, error) {
	var p provider
	b, err := c.do(ctx, c.issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil || p.Issuer != c.issuer {
		return p, errAnswer
	}
	for _, e := range []string{p.Authorization, p.Token, p.JWKS, p.Revocation} {
		u, err := url.Parse(e)
		if err != nil || u.User != nil || u.Scheme+"://"+u.Host != c.issuer || u.RawQuery != "" || u.Fragment != "" {
			return p, errAnswer
		}
	}
	return p, nil
}

type jwk struct {
	Kty, Crv, Kid, Use, Alg, X, Y string
}

func (c *Client) keys(ctx context.Context, p provider) ([]jwk, error) {
	b, err := c.do(ctx, p.JWKS, nil)
	if err != nil {
		return nil, err
	}
	var set struct{ Keys []jwk }
	if err := json.Unmarshal(b, &set); err != nil {
		return nil, errAnswer
	}
	// A token is good once: none is sent with nothing to check the answer by.
	usable := func(k jwk) bool {
		_, err := find(set.Keys, k.Kid)
		return err == nil
	}
	if !slices.ContainsFunc(set.Keys, usable) {
		return nil, errAnswer
	}
	return set.Keys, nil
}

// The ID token is read later: whatever it is, the refresh token beside it has
// been issued, and is to be revoked if not kept.
type tokens struct {
	RefreshToken string          `json:"refresh_token"`
	IDToken      json.RawMessage `json:"id_token"`
	// For requests made as the account. Nor does the sign-in depend on these.
	AccessToken json.RawMessage `json:"access_token"`
	TokenType   json.RawMessage `json:"token_type"`
	ExpiresIn   json.RawMessage `json:"expires_in"`
	// Left out where what was asked for is what was given.
	Scope json.RawMessage `json:"scope"`
	// Given where the user asked to be signed in to the website too. Whatever
	// it is, the sign-in does not depend on it.
	WebsiteTicket json.RawMessage `json:"website_ticket"`
}

var ticket = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// syncs reports whether an answer to a request for the watchlist gave it.
func (t tokens) syncs() bool {
	if t.Scope == nil {
		return true
	}
	var s string
	return json.Unmarshal(t.Scope, &s) == nil && slices.Contains(strings.Fields(s), syncScope)
}

// website is where the browser that signed in is sent to sign in to the
// website, "" for nowhere. The address is made here and the ticket is its
// fragment, which no server is sent.
func (c *Client) website(raw json.RawMessage) string {
	var t string
	if json.Unmarshal(raw, &t) != nil || !ticket.MatchString(t) {
		return ""
	}
	return c.issuer + "/oidc/website#t=" + t
}

// token asks the token endpoint. An answer without a refresh token is no
// answer; one without a good ID token is for the caller to revoke.
func (c *Client) token(ctx context.Context, p provider, form url.Values) (tokens, error) {
	var t tokens
	form.Set("client_id", clientID)
	b, err := c.do(ctx, p.Token, form)
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(b, &t); err != nil || t.RefreshToken == "" {
		return t, errAnswer
	}
	return t, nil
}

func (c *Client) revoke(p provider, token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), revokeWait)
	defer cancel()
	_, err := c.do(ctx, p.Revocation, url.Values{"client_id": {clientID}, "token": {token}})
	return err
}

type claims struct {
	Iss   string          `json:"iss"`
	Aud   json.RawMessage `json:"aud"`
	Sub   string          `json:"sub"`
	Nonce json.RawMessage `json:"nonce"` // nil only when left out
	Exp   *float64        `json:"exp"`
	Iat   *float64        `json:"iat"`
}

func (cl claims) nonceIs(nonce string) bool {
	var s string
	return json.Unmarshal(cl.Nonce, &s) == nil && s != "" && s == nonce
}

// find is the one key named kid, if it can check a signature.
func find(keys []jwk, kid string) (*ecdsa.PublicKey, error) {
	named := func(k jwk) bool { return k.Kid == kid }
	i := slices.IndexFunc(keys, named)
	if kid == "" || i < 0 || slices.ContainsFunc(keys[i+1:], named) {
		return nil, errAnswer
	}
	return publicKey(keys[i])
}

func decode(part string, into any) error {
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

// verify checks an ID token's signature and whom it is from, for and until
// when. A key not among keys has them asked for once more.
func (c *Client) verify(ctx context.Context, p provider, keys []jwk, raw json.RawMessage) (claims, error) {
	var cl claims
	var token string
	if json.Unmarshal(raw, &token) != nil {
		return cl, errAnswer
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return cl, errAnswer
	}
	var head struct {
		Alg, Kid string
		Crit     []string
	}
	if decode(parts[0], &head) != nil || head.Alg != "ES256" || head.Kid == "" || head.Crit != nil {
		return cl, errAnswer
	}
	if !slices.ContainsFunc(keys, func(k jwk) bool { return k.Kid == head.Kid }) {
		var err error
		if keys, err = c.keys(ctx, p); err != nil {
			return cl, err
		}
	}
	key, err := find(keys, head.Kid)
	if err != nil {
		return cl, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return cl, errAnswer
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return cl, errAnswer
	}
	if decode(parts[1], &cl) != nil {
		return cl, errAnswer
	}
	var one string
	var many []string
	switch {
	case json.Unmarshal(cl.Aud, &one) == nil:
	case json.Unmarshal(cl.Aud, &many) == nil && len(many) == 1:
		one = many[0]
	}
	if cl.Iss != c.issuer || one != clientID || cl.Sub == "" || cl.Exp == nil || cl.Iat == nil ||
		float64(c.now().Add(-skew).Unix()) >= *cl.Exp {
		return cl, errAnswer
	}
	return cl, nil
}

func publicKey(k jwk) (*ecdsa.PublicKey, error) {
	if k.Kty != "EC" || k.Crv != "P-256" || k.Use != "" && k.Use != "sig" || k.Alg != "" && k.Alg != "ES256" {
		return nil, errAnswer
	}
	x, errX := base64.RawURLEncoding.DecodeString(k.X)
	y, errY := base64.RawURLEncoding.DecodeString(k.Y)
	if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
		return nil, errAnswer
	}
	return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
}
