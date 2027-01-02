package account

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type store struct {
	mu                        sync.Mutex
	held                      map[string][]byte
	gets                      int
	getErr, setErr, deleteErr error
	sets                      int
	// When given, Set says it is there and waits to be let go.
	setting, letGo chan struct{}
}

func (s *store) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	if s.getErr != nil {
		return nil, s.getErr
	}
	if b, ok := s.held[key]; ok {
		return b, nil
	}
	return nil, ErrNotFound
}

func (s *store) Set(key string, value []byte) error {
	if s.setting != nil {
		s.setting <- struct{}{}
		<-s.letGo
	}
	s.mu.Lock()
	s.sets++
	defer s.mu.Unlock()
	if s.setErr != nil {
		return s.setErr
	}
	s.held[key] = slices.Clone(value)
	return nil
}

func (s *store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.held, key)
	return nil
}

// service stands in for the account service.
type service struct {
	*httptest.Server
	mu    sync.Mutex
	key   *ecdsa.PrivateKey
	kid   string
	nonce string
	n     int // tokens issued
	// What reached it.
	posts, discoveries, jwks int
	revoked                  []string
	// What a test changes.
	claims   func(map[string]any)
	status   map[string]int // by path
	body     map[string]string
	header   map[string]string
	endpoint string // in place of the token endpoint's
	hold     chan struct{}
	held     chan struct{}
	drop     bool // of the token answer
	sign     *ecdsa.PrivateKey
	ahead    time.Duration
	cut      map[string]bool // answers that break off
	ticket   any             // sent as website_ticket; json.RawMessage("null") for null
	// Put over what a token answer says of access; nil for a name leaves it out.
	grant map[string]any
	api   http.HandlerFunc // answers what is under /api
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newService(t *testing.T) *service {
	s := &service{key: newKey(t), kid: "one", status: map[string]int{}, body: map[string]string{}, header: map[string]string{}, cut: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *service) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api") {
		s.mu.Lock()
		api := s.api
		s.mu.Unlock()
		api(w, r)
		return
	}
	s.mu.Lock()
	path := r.URL.Path
	status, body := s.status[path], s.body[path]
	for k, v := range s.header {
		w.Header().Set(k, v)
	}
	switch path {
	case "/.well-known/openid-configuration":
		s.discoveries++
	case "/jwks":
		s.jwks++
	case "/token":
		s.posts++
	}
	hold, held := s.hold, s.held
	s.mu.Unlock()
	if path == "/token" && hold != nil {
		held <- struct{}{}
		<-hold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cut[path] {
		w.Header().Set("Content-Length", "100000")
	}
	if status != 0 {
		w.WriteHeader(status)
		io.WriteString(w, body)
		return
	}
	if body != "" {
		io.WriteString(w, body)
		return
	}
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	switch path {
	case "/.well-known/openid-configuration":
		token := s.URL + "/token"
		if s.endpoint != "" {
			token = s.endpoint
		}
		reply(map[string]string{"issuer": s.URL, "authorization_endpoint": s.URL + "/auth",
			"token_endpoint": token, "jwks_uri": s.URL + "/jwks", "revocation_endpoint": s.URL + "/revoke"})
	case "/jwks":
		pub, _ := s.key.PublicKey.Bytes()
		reply(map[string]any{"keys": []any{map[string]string{"kty": "EC", "crv": "P-256", "kid": s.kid,
			"use": "sig", "alg": "ES256", "x": b64(pub[1:33]), "y": b64(pub[33:])}}})
	case "/token":
		if s.drop {
			panic(http.ErrAbortHandler)
		}
		r.ParseForm()
		if slices.Contains(s.revoked, r.PostForm.Get("refresh_token")) {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		s.n++
		claims := map[string]any{"iss": s.URL, "aud": clientID, "sub": "sub-secret", "nonce": s.nonce,
			"iat": time.Now().Add(s.ahead).Unix(), "exp": time.Now().Add(s.ahead + 10*time.Minute).Unix()}
		if s.claims != nil {
			s.claims(claims)
		}
		head, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": s.kid})
		payload, _ := json.Marshal(claims)
		signed := b64(head) + "." + b64(payload)
		sum := sha256.Sum256([]byte(signed))
		key := s.key
		if s.sign != nil {
			key = s.sign
		}
		x, y, _ := ecdsa.Sign(rand.Reader, key, sum[:])
		sig := make([]byte, 64)
		x.FillBytes(sig[:32])
		y.FillBytes(sig[32:])
		tokens := map[string]any{"refresh_token": "refresh-" + strconv.Itoa(s.n), "id_token": signed + "." + b64(sig),
			"access_token": "access-" + strconv.Itoa(s.n), "token_type": "Bearer", "expires_in": 600}
		for name, v := range s.grant {
			if v == nil {
				delete(tokens, name)
			} else {
				tokens[name] = v
			}
		}
		if s.ticket != nil {
			tokens["website_ticket"] = s.ticket
		}
		reply(tokens)
	case "/revoke":
		r.ParseForm()
		s.revoked = append(s.revoked, r.PostForm.Get("token"))
	}
}

func (s *service) set(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *service) count() (posts int, revoked []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posts, slices.Clone(s.revoked)
}

func client(t *testing.T, s *service) (*Client, *store) {
	t.Helper()
	m := &store{held: map[string][]byte{}}
	c, err := New(s.URL, m, http.DefaultTransport, testPages)
	if err != nil {
		t.Fatal(err)
	}
	return c, m
}

var testPages = Pages{SignedIn: "in", Canceled: "canceled", Failed: "failed", Pending: "pending",
	Synced: "synced", SyncCanceled: "sync canceled", SyncFailed: "sync failed"}

// staying is a browser that goes nowhere it is sent.
var staying = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// comeBack is the browser's return to the app with what change leaves.
func comeBack(t *testing.T, s *service, address string, change func(q url.Values, req *http.Request)) (int, string) {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		// An error may hold the address: only its kind is told.
		t.Errorf("%T", err)
		return 0, ""
	}
	a := u.Query()
	s.set(func() { s.nonce = a.Get("nonce") })
	q := url.Values{"code": {"code"}, "state": {a.Get("state")}, "iss": {s.URL}}
	req, err := http.NewRequest("GET", a.Get("redirect_uri"), nil)
	if err != nil {
		t.Errorf("%T", err)
		return 0, ""
	}
	if change != nil {
		change(q, req)
	}
	req.URL.RawQuery = q.Encode()
	res, err := staying.Do(req)
	if err != nil {
		t.Errorf("%T", err)
		return 0, ""
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	for name, want := range map[string]string{
		"Content-Type": "text/html; charset=utf-8",
		"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; img-src data:; " +
			"base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := res.Header.Get(name); got != want {
			t.Error(name, got)
		}
	}
	if !res.Close {
		t.Error("the connection is kept")
	}
	// A browser sent on shows as where to, ahead of what it was given.
	if to, sent := res.Header["Location"]; sent {
		return res.StatusCode, "to " + strings.Join(to, " ") + "|" + string(body)
	}
	return res.StatusCode, string(body)
}

// shown is what a browser was answered.
type shown struct {
	status int
	page   string
}

// returning is a browser that comes back once, with what change leaves, and
// hands what it is shown to the test: SignIn may return before it has read it.
func returning(t *testing.T, s *service, change func(url.Values, *http.Request)) (func(string) error, <-chan shown) {
	got := make(chan shown, 1)
	return func(address string) error {
		status, page := comeBack(t, s, address, change)
		got <- shown{status, page}
		return nil
	}, got
}

func browser(t *testing.T, s *service) func(string) error {
	var wg sync.WaitGroup
	t.Cleanup(wg.Wait)
	return func(address string) error {
		wg.Add(1)
		defer wg.Done()
		comeBack(t, s, address, nil)
		return nil
	}
}

func signedIn(t *testing.T, s *service) (*Client, *store) {
	t.Helper()
	c, m := client(t, s)
	if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn || got.Failure != NoFailure {
		t.Fatalf("signing in: %+v", got)
	}
	return c, m
}

// later moves the client's clock on.
func later(c *Client, s *service, d time.Duration) {
	s.set(func() { s.ahead += d })
	was := c.now
	c.now = func() time.Time { return was().Add(d) }
}

func held(t *testing.T, c *Client, m *store) record {
	t.Helper()
	var r record
	if b := m.held[c.key]; b != nil {
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestOnlyAnHTTPSOriginOrAPortOfThisComputerIsAnIssuer(t *testing.T) {
	for _, ok := range []string{"https://comments.forsakesoul.cc", "https://a.example:8443", "http://127.0.0.1:1", "http://127.0.0.1:65535"} {
		if _, err := New(ok, &store{}, nil, testPages); err != nil {
			t.Error("refused", ok)
		}
	}
	for _, no := range []string{"", "http://comments.forsakesoul.cc", "https://a.example/", "https://a.example/x", "https://u@a.example",
		"https://a.example?x", "https://a.example#x", "http://localhost:1", "http://127.0.0.1", "http://127.0.0.1:0",
		"http://127.0.0.1:65536", "http://127.0.0.1:1/", "ftp://a.example", "https://"} {
		if _, err := New(no, &store{}, nil, testPages); err == nil {
			t.Error("took", no)
		}
	}
}

func TestSigningInKeepsOnlyWhatRenewingNeeds(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	var fields map[string]any
	if err := json.Unmarshal(m.held[c.key], &fields); err != nil {
		t.Fatal(err)
	}
	var names []string
	for k := range fields {
		names = append(names, k)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"grant", "nonce", "refresh_token", "renewed", "sub"}) {
		t.Fatal(names)
	}
	if !strings.Contains(c.key, s.URL) || strings.Contains(string(m.held[c.key]), "access") {
		t.Fatal(c.key)
	}
	if got := c.Load(); got.State != SignedIn {
		t.Fatal(got)
	}
}

func TestStrayCallbacksAreTurnedAwayAndTheWaitGoesOn(t *testing.T) {
	s := newService(t)
	c, _ := client(t, s)
	done := make(chan struct{})
	got := c.SignIn(context.Background(), func(address string) error {
		defer close(done)
		for name, change := range map[string]func(url.Values, *http.Request){
			"state":   func(q url.Values, _ *http.Request) { q.Set("state", "other") },
			"iss":     func(q url.Values, _ *http.Request) { q.Set("iss", "https://other.example") },
			"no iss":  func(q url.Values, _ *http.Request) { q.Del("iss") },
			"twice":   func(q url.Values, _ *http.Request) { q.Add("state", q.Get("state")) },
			"two iss": func(q url.Values, _ *http.Request) { q.Add("iss", q.Get("iss")) },
			"host":    func(_ url.Values, r *http.Request) { r.Host = "localhost" },
			"path":    func(_ url.Values, r *http.Request) { r.URL.Path = "/other" },
			"method":  func(_ url.Values, r *http.Request) { r.Method = "POST" },
		} {
			if status, _ := comeBack(t, s, address, change); status != 400 {
				t.Error(name, status)
			}
		}
		if status, page := comeBack(t, s, address, nil); status != 200 || page != "in" {
			t.Error(status, page)
		}
		return nil
	})
	<-done
	if got.State != SignedIn {
		t.Fatal(got)
	}
}

// Only a refusal is a sign-in given up on; anything else that brings no one
// code has failed. Neither asks for tokens.
func TestAReturnWithoutOneCodeAsksForNoTokens(t *testing.T) {
	s := newService(t)
	refuse := func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") }
	for name, x := range map[string]struct {
		change func(url.Values)
		page   string
	}{
		"refused":          {refuse, "canceled"},
		"refused, twice":   {func(q url.Values) { refuse(q); q.Add("error", "access_denied") }, "failed"},
		"refused and code": {func(q url.Values) { q.Set("error", "access_denied") }, "failed"},
		"empty code too":   {func(q url.Values) { refuse(q); q.Set("code", "") }, "failed"},
		"another error":    {func(q url.Values) { q.Del("code"); q.Set("error", "server_error") }, "failed"},
		"no code":          {func(q url.Values) { q.Del("code") }, "failed"},
		"empty code":       {func(q url.Values) { q.Set("code", "") }, "failed"},
		"two codes":        {func(q url.Values) { q.Add("code", "other") }, "failed"},
		"code and error":   {func(q url.Values) { q.Add("error", "server_error") }, "failed"},
	} {
		c, m := client(t, s)
		open, pages := returning(t, s, func(q url.Values, _ *http.Request) { x.change(q) })
		got := c.SignIn(context.Background(), open)
		if got.State != SignedOut || got.Failure != NotCompleted || len(m.held) != 0 {
			t.Error(name, got)
		}
		if page := <-pages; page != (shown{200, x.page}) {
			t.Error(name, page)
		}
	}
	if posts, _ := s.count(); posts != 0 {
		t.Fatal("asked for tokens")
	}
}

// holdTokens has the token endpoint wait until release is called.
func holdTokens(s *service) (held <-chan struct{}, release func()) {
	hold, h := make(chan struct{}), make(chan struct{}, 4)
	s.set(func() { s.hold, s.held = hold, h })
	return h, sync.OnceFunc(func() { close(hold) })
}

// signingIn is SignIn with open, on its own.
func signingIn(c *Client, ctx context.Context, open func(string) error) <-chan Status {
	done := make(chan Status, 1)
	go func() { done <- c.SignIn(ctx, open) }()
	return done
}

func TestOnlyTheFirstReturnIsTaken(t *testing.T) {
	s := newService(t)
	c, m := client(t, s)
	held, release := holdTokens(s)
	defer release()
	address := make(chan string, 1)
	done := signingIn(c, context.Background(), func(a string) error { address <- a; return nil })
	at := <-address
	open, pages := returning(t, s, nil)
	go open(at)
	<-held // the first has been taken off its channel
	if status, _ := comeBack(t, s, at, nil); status != 400 {
		t.Error("a second return:", status)
	}
	release()
	if got, page := <-done, <-pages; got.State != SignedIn || page != (shown{200, "in"}) {
		t.Fatal(got, page)
	}
	if posts, _ := s.count(); posts != 1 || m.sets != 1 {
		t.Fatal(posts, m.sets)
	}
}

func TestThePageSaysHowItWent(t *testing.T) {
	for name, x := range map[string]struct {
		spoil func(*service, *store)
		state State
		why   Failure
		page  string
	}{
		"in":        {func(*service, *store) {}, SignedIn, NoFailure, "in"},
		"signature": {func(s *service, _ *store) { s.sign = newKey(t) }, SignedOut, NotCompleted, "failed"},
		"no tokens": {func(s *service, _ *store) { s.status["/token"] = 500 }, SignedOut, NotCompleted, "failed"},
		"not saved": {func(_ *service, m *store) { m.setErr = errors.New("locked") }, SignedOut, NotSaved, "failed"},
	} {
		s := newService(t)
		c, m := client(t, s)
		x.spoil(s, m)
		open, pages := returning(t, s, nil)
		got := c.SignIn(context.Background(), open)
		if page := <-pages; got.State != x.state || got.Failure != x.why || page != (shown{200, x.page}) {
			t.Error(name, got, page)
		}
	}
}

func TestGivingUpBeforeAndWhileStoring(t *testing.T) {
	// Before: nothing is kept, what was issued is revoked.
	s := newService(t)
	c, m := client(t, s)
	held, release := holdTokens(s)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	open, pages := returning(t, s, nil)
	done := signingIn(c, ctx, open)
	<-held
	cancel()
	release()
	if got, page := <-done, <-pages; got.State != SignedOut || got.Failure != NoFailure || page != (shown{200, "canceled"}) {
		t.Fatal(got, page)
	}
	if _, revoked := s.count(); len(revoked) != 1 || m.sets != 0 {
		t.Fatal(revoked, m.sets)
	}

	// While the store is taking it: once taken it is a sign-in, on both sides.
	s = newService(t)
	c, m = client(t, s)
	m.setting, m.letGo = make(chan struct{}), make(chan struct{})
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	open, pages = returning(t, s, nil)
	done = signingIn(c, ctx, open)
	<-m.setting
	cancel()
	close(m.letGo)
	if got, page := <-done, <-pages; got.State != SignedIn || got.Failure != NoFailure || page != (shown{200, "in"}) {
		t.Fatal(got, page)
	}
	if _, revoked := s.count(); len(revoked) != 0 || len(m.held) != 1 {
		t.Fatal(revoked)
	}
}

func TestABrowserThatLeavesStillSignsIn(t *testing.T) {
	s := newService(t)
	c, m := client(t, s)
	held, release := holdTokens(s)
	defer release()
	left := make(chan struct{})
	ctx, leave := context.WithCancel(context.Background())
	done := signingIn(c, context.Background(), func(address string) error {
		defer close(left)
		u, err := url.Parse(address)
		if err != nil {
			return err
		}
		q := u.Query()
		s.set(func() { s.nonce = q.Get("nonce") })
		back := url.Values{"code": {"code"}, "state": {q.Get("state")}, "iss": {s.URL}}
		req, err := http.NewRequestWithContext(ctx, "GET", q.Get("redirect_uri")+"?"+back.Encode(), nil)
		if err != nil {
			return err
		}
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
			t.Error("answered before it was known")
		}
		return nil
	})
	<-held
	leave()
	<-left
	release()
	if got := <-done; got.State != SignedIn || len(m.held) != 1 {
		t.Fatal(got)
	}
}

func TestABrowserIsNotKeptWaiting(t *testing.T) {
	s := newService(t)
	c, m := client(t, s)
	c.pageWait = 10 * time.Millisecond
	held, release := holdTokens(s)
	defer release()
	open, pages := returning(t, s, nil)
	done := signingIn(c, context.Background(), open)
	<-held
	if page := <-pages; page != (shown{200, "pending"}) {
		t.Fatal(page)
	}
	release()
	if got := <-done; got.State != SignedIn || len(m.held) != 1 {
		t.Fatal(got)
	}
}

func TestNoReturnEndsInTime(t *testing.T) {
	s := newService(t)
	c, _ := client(t, s)
	c.signInWait = 10 * time.Millisecond
	got := c.SignIn(context.Background(), func(string) error { return nil })
	if got.State != SignedOut || got.Failure != NotCompleted {
		t.Fatal(got)
	}
}

func TestGivingUp(t *testing.T) {
	s := newService(t)
	c, m := client(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	stuck := make(chan struct{})
	defer close(stuck)
	// A browser that never returns does not keep the wait from being given up.
	got := c.SignIn(ctx, func(string) error { cancel(); <-stuck; return nil })
	if got.State != SignedOut || got.Failure != NoFailure || len(m.held) != 0 {
		t.Fatal(got)
	}

	// Given up while the tokens are on their way: they are revoked.
	ctx, cancel = context.WithCancel(context.Background())
	s.set(func() { s.hold, s.held = make(chan struct{}), make(chan struct{}) })
	go func() { <-s.held; cancel(); close(s.hold) }()
	got = c.SignIn(ctx, browser(t, s))
	if got.State != SignedOut || got.Failure != NoFailure || len(m.held) != 0 {
		t.Fatal(got)
	}
	if _, revoked := s.count(); !slices.Equal(revoked, []string{"refresh-1"}) {
		t.Fatal(revoked)
	}
}

func TestWhatDoesNotCheckOutIsNotASignIn(t *testing.T) {
	claim := func(name string, v any) func(*service) {
		return func(s *service) {
			s.claims = func(m map[string]any) {
				if v == nil {
					delete(m, name)
				} else {
					m[name] = v
				}
			}
		}
	}
	for name, spoil := range map[string]func(*service){
		"nonce":     claim("nonce", "other"),
		"aud":       claim("aud", "other"),
		"two auds":  claim("aud", []string{clientID, "other"}),
		"iss":       claim("iss", "https://other.example"),
		"no sub":    claim("sub", nil),
		"expired":   claim("exp", time.Now().Add(-6*time.Minute).Unix()),
		"no exp":    claim("exp", nil),
		"no iat":    claim("iat", nil),
		"signature": func(s *service) { s.sign = newKey(t) },
	} {
		s := newService(t)
		spoil(s)
		c, m := client(t, s)
		got := c.SignIn(context.Background(), browser(t, s))
		if got.State != SignedOut || got.Failure != NotCompleted || len(m.held) != 0 {
			t.Error(name, got)
		}
		if _, revoked := s.count(); len(revoked) != 1 {
			t.Error(name, "not revoked")
		}
	}
	// A clock a little behind is no matter.
	s := newService(t)
	claim("exp", time.Now().Add(-4*time.Minute).Unix())(s)
	signedIn(t, s)
}

func TestNothingIsSentWhereItShouldNotGo(t *testing.T) {
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	for name, spoil := range map[string]func(*service){
		"foreign endpoint": func(s *service) { s.endpoint = other.URL + "/token" },
		"redirect": func(s *service) {
			s.status["/.well-known/openid-configuration"] = 302
			s.header["Location"] = other.URL
		},
		"another issuer": func(s *service) { s.body["/.well-known/openid-configuration"] = `{"issuer":"x"}` },
		"no keys":        func(s *service) { s.status["/jwks"] = 500 },
		"too long":       func(s *service) { s.body["/jwks"] = strings.Repeat(" ", maxBody+1) },
	} {
		s := newService(t)
		spoil(s)
		c, _ := client(t, s)
		got := c.SignIn(context.Background(), browser(t, s))
		if got.Failure != Unreachable {
			t.Error(name, got)
		}
		if posts, _ := s.count(); posts != 0 {
			t.Error(name, "asked for tokens")
		}
	}
	if elsewhere != 0 {
		t.Fatal("went elsewhere")
	}
	// A redirect of the token request is not followed either.
	s := newService(t)
	c, _ := client(t, s)
	s.status["/token"], s.header["Location"] = 307, other.URL
	if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedOut || elsewhere != 0 {
		t.Fatal(got, elsewhere)
	}
}

func TestASignInTheStoreWillNotTakeIsRevoked(t *testing.T) {
	s := newService(t)
	c, m := client(t, s)
	m.setErr = errors.New("locked")
	got := c.SignIn(context.Background(), browser(t, s))
	if _, revoked := s.count(); got.State != SignedOut || got.Failure != NotSaved || len(revoked) != 1 {
		t.Fatal(got, revoked)
	}
}

func TestRenewingIsOnceADay(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	c.Renew(context.Background())
	if posts, _ := s.count(); posts != 1 {
		t.Fatal("renewed at once")
	}
	first := held(t, c, m)
	later(c, s, 25*time.Hour)
	// A key changed since, and a renewal that names no nonce.
	s.set(func() {
		s.key, s.kid = newKey(t), "two"
		s.claims = func(m map[string]any) { delete(m, "nonce") }
	})
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() { c.Renew(context.Background()) })
	}
	wg.Wait()
	now := held(t, c, m)
	if posts, _ := s.count(); posts != 2 || now.RefreshToken != "refresh-2" || now.Nonce != first.Nonce ||
		now.Sub != first.Sub || !now.Renewed.After(first.Renewed) {
		t.Fatal(posts, now)
	}
	// A time of renewal that is yet to come is not to be waited for.
	later(c, s, -48*time.Hour)
	c.Renew(context.Background())
	if posts, _ := s.count(); posts != 3 {
		t.Fatal(posts)
	}
}

func TestAKeyNotFoundIsAskedForOnceMore(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	later(c, s, 25*time.Hour)
	// Changed between the keys being read and the answer.
	s.set(func() { s.hold, s.held = make(chan struct{}), make(chan struct{}) })
	go func() {
		<-s.held
		s.set(func() { s.key, s.kid = newKey(t), "two" })
		close(s.hold)
	}()
	if got := c.Renew(context.Background()); got.State != SignedIn || held(t, c, m).RefreshToken != "refresh-2" {
		t.Fatal(got)
	}
	if s.jwks != 3 {
		t.Fatal("keys read", s.jwks)
	}
}

func TestARenewalThatCannotBeKeptSignsOut(t *testing.T) {
	for name, spoil := range map[string]func(*service, *store){
		"signature": func(s *service, _ *store) { s.sign = newKey(t) },
		"sub":       func(s *service, _ *store) { s.claims = func(m map[string]any) { m["sub"] = "other" } },
		"nonce":     func(s *service, _ *store) { s.claims = func(m map[string]any) { m["nonce"] = "other" } },
		"store":     func(_ *service, m *store) { m.setErr = errors.New("locked") },
		"no id":     func(s *service, _ *store) { s.body["/token"] = `{"refresh_token":"refresh-2"}` },
	} {
		s := newService(t)
		c, m := signedIn(t, s)
		later(c, s, 25*time.Hour)
		s.set(func() { spoil(s, m) })
		got := c.Renew(context.Background())
		if got.State != SignedOut || got.Failure != SignInAgain || len(m.held) != 0 {
			t.Error(name, got)
		}
		if _, revoked := s.count(); !slices.Equal(revoked, []string{"refresh-2"}) {
			t.Error(name, revoked)
		}
	}
}

func TestOnlyInvalidGrantEndsASignIn(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	later(c, s, 25*time.Hour)
	s.set(func() { s.status["/token"], s.body["/token"] = 400, `{"error":"invalid_grant"}` })
	got := c.Renew(context.Background())
	if got.State != SignedOut || got.Failure != Expired || len(m.held) != 0 {
		t.Fatal(got)
	}
}

func TestWhatFailsIsKeptAndNotTriedForAnHour(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(*service)
		wait  time.Duration
		posts int
	}{
		"lost":         {func(s *service) { s.drop = true }, time.Hour, 1},
		"500":          {func(s *service) { s.status["/token"] = 500 }, time.Hour, 1},
		"other 400":    {func(s *service) { s.status["/token"], s.body["/token"] = 400, `{"error":"invalid_request"}` }, time.Hour, 1},
		"unreadable":   {func(s *service) { s.body["/token"] = "<html>" }, time.Hour, 1},
		"429":          {func(s *service) { s.status["/token"], s.header["Retry-After"] = 429, "7200" }, 2 * time.Hour, 1},
		"503 briefly":  {func(s *service) { s.status["/token"], s.header["Retry-After"] = 503, "5" }, time.Hour, 1},
		"no discovery": {func(s *service) { s.status["/.well-known/openid-configuration"] = 500 }, time.Hour, 0},
		"no keys":      {func(s *service) { s.status["/jwks"] = 500 }, time.Hour, 0},
	} {
		s := newService(t)
		cl, m := signedIn(t, s)
		was := held(t, cl, m)
		later(cl, s, 25*time.Hour)
		s.set(func() { c.spoil(s) })
		got := cl.Renew(context.Background())
		if got.State != SignedIn || got.Failure != NoFailure || held(t, cl, m) != was {
			t.Error(name, got)
		}
		if posts, revoked := s.count(); posts-1 != c.posts || len(revoked) != 0 {
			t.Error(name, posts, revoked)
		}
		before := s.discoveries
		later(cl, s, c.wait-time.Minute)
		if got := cl.Renew(context.Background()); s.discoveries != before || got.Due(cl.now()) {
			t.Error(name, "tried again too soon")
		}
		later(cl, s, 2*time.Minute)
		cl.Renew(context.Background())
		if s.discoveries == before {
			t.Error(name, "never tried again")
		}
	}
}

func TestQuittingBeforeItIsSentSendsNothing(t *testing.T) {
	s := newService(t)
	c, _ := signedIn(t, s)
	later(c, s, 25*time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Renew(ctx)
	if posts, _ := s.count(); posts != 1 {
		t.Fatal(posts)
	}
}

func TestSigningOut(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	got := c.SignOut(context.Background())
	if _, revoked := s.count(); got.State != SignedOut || got.Failure != NoFailure || len(m.held) != 0 ||
		!slices.Equal(revoked, []string{"refresh-1"}) {
		t.Fatal(got, revoked)
	}
	for name, x := range map[string]struct {
		spoil func(*service, *store)
		state State
	}{
		"offline":       {func(s *service, _ *store) { s.Close() }, SignedOut},
		"refused":       {func(s *service, _ *store) { s.status["/revoke"] = 500 }, SignedOut},
		"unreadable":    {func(_ *service, m *store) { m.getErr = errors.New("locked") }, SignedOut},
		"kept as empty": {func(_ *service, m *store) { m.deleteErr = errors.New("locked") }, SignedOut},
	} {
		s := newService(t)
		c, m := signedIn(t, s)
		x.spoil(s, m)
		got := c.SignOut(context.Background())
		want := Unconfirmed
		if name == "kept as empty" {
			want = NoFailure
		}
		if got.State != x.state || got.Failure != want {
			t.Error(name, got)
		}
		m.getErr = nil
		if got := c.Load(); got.State != SignedOut {
			t.Error(name, "then", got)
		}
	}
}

func TestASignInThatCannotBeClearedIsNeverUsedAgain(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	locked := errors.New("locked")
	m.deleteErr, m.setErr = locked, locked
	got := c.SignOut(context.Background())
	if got.State != Uncleared || got.Failure != NoFailure {
		t.Fatal(got)
	}
	later(c, s, 48*time.Hour)
	if got := c.Load(); got.State != Uncleared {
		t.Fatal("retried:", got)
	}
	if got := c.Renew(context.Background()); got.State != Uncleared {
		t.Fatal("renewed:", got)
	}
	if got := c.SignIn(context.Background(), browser(t, s)); got.State != Uncleared {
		t.Fatal("signed in:", got)
	}
	if posts, _ := s.count(); posts != 1 {
		t.Fatal(posts)
	}
	m.deleteErr, m.setErr = nil, nil
	if got := c.Load(); got.State != SignedOut || len(m.held) != 0 {
		t.Fatal(got)
	}
}

func TestAStoreThatDoesNotSayIsNotSignedOut(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	m.getErr = errors.New("locked")
	later(c, s, 25*time.Hour)
	for _, got := range []Status{c.Load(), c.Renew(context.Background())} {
		if got.State != Unreadable || got.Due(c.now()) {
			t.Fatal(got)
		}
	}
	m.getErr = nil
	if got := c.Load(); got.State != SignedIn {
		t.Fatal(got)
	}
}

func TestNothingIsLogged(t *testing.T) {
	var said strings.Builder
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	s := newService(t)
	c, _ := signedIn(t, s)
	later(c, s, 25*time.Hour)
	s.set(func() { s.drop = true })
	c.Renew(context.Background())
	c.SignOut(context.Background())
	if said.Len() != 0 {
		t.Fatal(said.String())
	}
}

// renewing is a client signed in and due.
func renewing(t *testing.T) (*service, *Client, *store) {
	s := newService(t)
	c, m := signedIn(t, s)
	later(c, s, 25*time.Hour)
	return s, c, m
}

func TestAStoreThatCannotBeClearedSaysOnlyThatUntilItIs(t *testing.T) {
	locked := errors.New("locked")
	for name, x := range map[string]struct {
		act   func(*service, *Client, *store) Status
		after Failure
	}{
		"signing out, confirmed": {func(s *service, c *Client, m *store) Status {
			m.deleteErr, m.setErr = locked, locked
			return c.SignOut(context.Background())
		}, NoFailure},
		"signing out, offline": {func(s *service, c *Client, m *store) Status {
			m.deleteErr, m.setErr = locked, locked
			s.Close()
			return c.SignOut(context.Background())
		}, Unconfirmed},
		"signing out, the store not read": {func(s *service, c *Client, m *store) Status {
			m.getErr, m.deleteErr, m.setErr = locked, locked, locked
			return c.SignOut(context.Background())
		}, Unconfirmed},
		"expired": {func(s *service, c *Client, m *store) Status {
			m.deleteErr, m.setErr = locked, locked
			s.set(func() { s.status["/token"], s.body["/token"] = 400, `{"error":"invalid_grant"}` })
			return c.Renew(context.Background())
		}, Expired},
		"not stored": {func(s *service, c *Client, m *store) Status {
			m.deleteErr, m.setErr = locked, locked
			return c.Renew(context.Background())
		}, SignInAgain},
		"not accepted": {func(s *service, c *Client, m *store) Status {
			m.deleteErr, m.setErr = locked, locked
			s.set(func() { s.sign = newKey(t) })
			return c.Renew(context.Background())
		}, SignInAgain},
	} {
		s, c, m := renewing(t)
		for _, got := range []Status{x.act(s, c, m), c.Load(), c.Renew(context.Background()), c.SignIn(context.Background(), browser(t, s))} {
			if got.State != Uncleared || got.Failure != NoFailure {
				t.Error(name, got)
			}
		}
		m.getErr, m.deleteErr, m.setErr = nil, nil, nil
		if got := c.Load(); got.State != SignedOut || got.Failure != x.after || len(m.held) != 0 {
			t.Error(name, "cleared:", got)
		}
	}
}

// What could not be cleared is read back by the app started again, and is a
// sign-in for as long as the service takes it.
func TestAnOldRecordReadBackAfterARestart(t *testing.T) {
	for _, confirmed := range []bool{true, false} {
		s, c, m := renewing(t)
		locked := errors.New("locked")
		m.deleteErr, m.setErr = locked, locked
		if !confirmed {
			s.set(func() { s.status["/revoke"] = 500 })
		}
		c.SignOut(context.Background())
		m.deleteErr, m.setErr = nil, nil
		next, err := New(s.URL, m, http.DefaultTransport, testPages)
		if err != nil {
			t.Fatal(err)
		}
		next.now = c.now
		if got := next.Load(); got.State != SignedIn {
			t.Fatal(got)
		}
		got := next.Renew(context.Background())
		if confirmed && (got.State != SignedOut || got.Failure != Expired) {
			t.Error("revoked, yet:", got)
		}
		if !confirmed && (got.State != SignedIn || held(t, next, m).RefreshToken != "refresh-2") {
			t.Error("not revoked, yet:", got)
		}
	}
}

func TestNoTokenIsSentWithoutAKeyToCheckTheAnswer(t *testing.T) {
	s := newService(t)
	pub, _ := s.key.PublicKey.Bytes()
	good := `"kty":"EC","crv":"P-256","x":"` + b64(pub[1:33]) + `","y":"` + b64(pub[33:]) + `"`
	for name, keys := range map[string]string{
		"nothing in it": `{}`,
		"another kind":  `{"kty":"RSA","kid":"a"}`,
		"no kid":        `{` + good + `}`,
		"twice":         `{` + good + `,"kid":"a"},{` + good + `,"kid":"a"}`,
		"for something": `{` + good + `,"kid":"a","use":"enc"}`,
		"not a point":   `{"kty":"EC","crv":"P-256","kid":"a","x":"` + b64(make([]byte, 32)) + `","y":"` + b64(make([]byte, 32)) + `"}`,
	} {
		s, c, m := renewing(t)
		was := held(t, c, m)
		s.set(func() { s.body["/jwks"] = `{"keys":[` + keys + `]}` })
		got := c.Renew(context.Background())
		if posts, _ := s.count(); got.State != SignedIn || posts != 1 || held(t, c, m) != was {
			t.Error(name, got, posts)
		}
	}
}

func TestARefreshTokenWithoutAGoodIDTokenIsRevoked(t *testing.T) {
	for name, body := range map[string]string{
		"missing": `{"refresh_token":"new"}`,
		"number":  `{"refresh_token":"new","id_token":5}`,
		"object":  `{"refresh_token":"new","id_token":{}}`,
		"null":    `{"refresh_token":"new","id_token":null}`,
		"garbage": `{"refresh_token":"new","id_token":"a.b.c"}`,
	} {
		s, c, m := renewing(t)
		s.set(func() { s.body["/token"] = body })
		got := c.Renew(context.Background())
		if _, revoked := s.count(); got.State != SignedOut || got.Failure != SignInAgain || len(m.held) != 0 || !slices.Equal(revoked, []string{"new"}) {
			t.Error(name, "renewing:", got, revoked)
		}
		s = newService(t)
		s.body["/token"] = body
		c, m = client(t, s)
		got = c.SignIn(context.Background(), browser(t, s))
		if _, revoked := s.count(); got.Failure != NotCompleted || len(m.held) != 0 || !slices.Equal(revoked, []string{"new"}) {
			t.Error(name, "signing in:", got, revoked)
		}
	}
}

func TestAnAnswerNotReadWholeDecidesNothing(t *testing.T) {
	grant := `{"error":"invalid_grant"}`
	for name, spoil := range map[string]func(*service){
		"400 broken off": func(s *service) { s.status["/token"], s.body["/token"], s.cut["/token"] = 400, grant, true },
		"400 too long": func(s *service) {
			s.status["/token"], s.body["/token"] = 400, grant+strings.Repeat(" ", maxBody)
		},
		"200 broken off": func(s *service) { s.body["/token"], s.cut["/token"] = `{"refresh_token":"new"}`, true },
		"200 too long": func(s *service) {
			s.body["/token"] = `{"refresh_token":"new"}` + strings.Repeat(" ", maxBody)
		},
		"a token of another kind": func(s *service) { s.body["/token"] = `{"refresh_token":5}` },
	} {
		s, c, m := renewing(t)
		was := held(t, c, m)
		s.set(func() { spoil(s) })
		got := c.Renew(context.Background())
		if _, revoked := s.count(); got.State != SignedIn || held(t, c, m) != was || len(revoked) != 0 {
			t.Error(name, got)
		}
	}
}

func TestEveryEndpointsRetryAfterIsKeptTo(t *testing.T) {
	for _, path := range []string{"/.well-known/openid-configuration", "/jwks", "/token"} {
		for _, status := range []int{429, 503} {
			s, c, _ := renewing(t)
			s.set(func() { s.status[path], s.header["Retry-After"] = status, "7200" })
			got := c.Renew(context.Background())
			if wait := got.Retry.Sub(c.now()); got.State != SignedIn || wait < 119*time.Minute || wait > 2*time.Hour {
				t.Error(path, status, wait)
			}
		}
	}
}

func TestOnlyANonceLeftOutOfARenewalIsPassedOver(t *testing.T) {
	for name, v := range map[string]any{"empty": "", "null": nil, "number": 5, "list": []string{}} {
		s, c, m := renewing(t)
		s.set(func() { s.claims = func(m map[string]any) { m["nonce"] = v } })
		got := c.Renew(context.Background())
		if got.State != SignedOut || got.Failure != SignInAgain || len(m.held) != 0 {
			t.Error(name, got)
		}
	}
}

func TestARecordThatIsNotJSONIsSignedOut(t *testing.T) {
	for _, junk := range []string{"{", "junk", `{"refresh_token":5}`, `{"refresh_token":"a","renewed":"then"}`} {
		s := newService(t)
		c, m := client(t, s)
		m.held[c.key] = []byte(junk)
		if got := c.Load(); got.State != SignedOut || got.Failure != NoFailure {
			t.Error(junk, got)
		}
		if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn || held(t, c, m).RefreshToken == "" {
			t.Error(junk, got)
		}
	}
}

// givenUpOnReturn is a context given up on once the browser has come back, and
// noticed only where it is asked about: which of the two came first is fixed.
type givenUpOnReturn struct {
	context.Context
	back atomic.Bool
}

func (c *givenUpOnReturn) Err() error {
	if c.back.Load() {
		return context.Canceled
	}
	return nil
}

func TestARefusalTakenIsHowTheSignInEnded(t *testing.T) {
	refuse := func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") }
	for name, x := range map[string]struct {
		change func(url.Values)
		giveUp bool
		why    Failure
	}{
		"refused":                   {refuse, false, NotCompleted},
		"refused, then given up on": {refuse, true, NotCompleted},
		"allowed, then given up on": {func(url.Values) {}, true, NoFailure},
		"failed, then given up on":  {func(q url.Values) { q.Del("code") }, true, NoFailure},
	} {
		s := newService(t)
		c, m := client(t, s)
		ctx := &givenUpOnReturn{Context: context.Background()}
		open, pages := returning(t, s, func(q url.Values, _ *http.Request) {
			x.change(q)
			ctx.back.Store(x.giveUp)
		})
		got := c.SignIn(ctx, open)
		if got.State != SignedOut || got.Failure != x.why || len(m.held) != 0 {
			t.Error(name, got)
		}
		if page := <-pages; page != (shown{200, "canceled"}) {
			t.Error(name, page)
		}
		if posts, _ := s.count(); posts != 0 {
			t.Error(name, "asked for tokens")
		}
	}
}

func TestABrowserThatCannotBeOpenedEndsAtOnce(t *testing.T) {
	s := newService(t)
	c, _ := client(t, s)
	// The wait for a return is left at its fifteen minutes.
	done := signingIn(c, context.Background(), func(string) error { return errors.New("no browser") })
	select {
	case got := <-done:
		if got.State != SignedOut || got.Failure != NotCompleted {
			t.Fatal(got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("waited for a browser that was not opened")
	}
}

func TestHoweverTheWaitEndsARefusalThereIsKept(t *testing.T) {
	refusal, code := back{refused: true}, back{code: "c"}
	holding := func(came ...back) chan back {
		answer := make(chan back, 1)
		for _, b := range came {
			answer <- b
		}
		return answer
	}
	for name, x := range map[string]struct {
		there []back
		why   Failure
		came  back
		ok    bool
	}{
		"refusal, given up": {[]back{refusal}, NoFailure, refusal, true},
		"refusal, ran late": {[]back{refusal}, NotCompleted, refusal, true},
		"code, given up":    {[]back{code}, NoFailure, back{}, false},
		"other, ran late":   {[]back{{}}, NotCompleted, back{}, false},
		"nothing, given up": {nil, NoFailure, back{}, false},
		"nothing, ran late": {nil, NotCompleted, back{}, false},
	} {
		came, why, ok := missed(holding(x.there...), x.why)
		if came != x.came || ok != x.ok || !ok && why != x.why {
			t.Error(name, came, why, ok)
		}
	}

	// Both ready at once: whichever is picked, the refusal is what ended it.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	late, failed := make(chan time.Time, 1), make(chan error, 1)
	late <- time.Time{}
	failed <- errors.New("no browser")
	if came, _, ok := awaitReturn(ctx, failed, holding(refusal), late); came != refusal || !ok {
		t.Error(came, ok)
	}
	// Given up with no return: over at once.
	if _, why, ok := awaitReturn(ctx, nil, holding(), nil); why != NoFailure || ok {
		t.Error(why, ok)
	}
}

// A stand-in of the shape of a ticket, kept out of what a failing test says.
const testTicket = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJ0123-_9"

func masked(v any) string { return strings.ReplaceAll(fmt.Sprintf("%+v", v), testTicket, "<ticket>") }

func sentOn(s *service) shown {
	return shown{303, "to " + s.URL + "/oidc/website#t=" + testTicket + "|"}
}

func TestATicketSendsTheBrowserOnToTheWebsite(t *testing.T) {
	var said strings.Builder
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	s := newService(t)
	s.ticket = testTicket
	c, m := client(t, s)
	held, release := holdTokens(s)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	open, pages := returning(t, s, nil)
	address := make(chan string, 1)
	done := signingIn(c, ctx, func(a string) error {
		address <- a
		return open(a)
	})
	<-held
	if status, page := comeBack(t, s, <-address, nil); status != 400 || page != "" {
		t.Error("a second return:", status, masked(page))
	}
	m.setting, m.letGo = make(chan struct{}), make(chan struct{})
	release()
	<-m.setting
	select {
	case page := <-pages:
		t.Fatal("answered before it was stored:", page.status)
	case <-time.After(200 * time.Millisecond):
	}
	close(m.letGo)
	got := <-done
	m.setting, m.letGo = nil, nil
	// As the app does once SignIn is back: the answer is out by then.
	cancel()
	if got.State != SignedIn || got.Failure != NoFailure {
		t.Fatal(masked(got))
	}
	if page := <-pages; page != sentOn(s) {
		t.Fatal(masked(page))
	}
	for what, held := range map[string]string{"store": string(m.held[c.key]), "status": fmt.Sprintf("%+v", got), "log": said.String()} {
		if strings.Contains(held, testTicket) {
			t.Error("the ticket is in the", what)
		}
	}

	// A renewal has no use for one.
	later(c, s, 25*time.Hour)
	renewed := c.Renew(context.Background())
	if renewed.State != SignedIn || renewed.Failure != NoFailure || strings.Contains(string(m.held[c.key]), testTicket) {
		t.Fatal("renewal:", masked(renewed))
	}
}

func TestWhatIsNoTicketSignsInAndStays(t *testing.T) {
	for name, ticket := range map[string]any{
		"left out":         nil,
		"null":             json.RawMessage("null"),
		"a number":         7,
		"an object":        map[string]string{"t": testTicket},
		"a list":           []string{testTicket},
		"empty":            "",
		"one short":        testTicket[1:],
		"one long":         testTicket + "a",
		"a space":          " " + testTicket[1:],
		"a line after":     testTicket + "\n",
		"a plus":           "+" + testTicket[1:],
		"an ampersand":     "&" + testTicket[1:],
		"not of the ascii": "é" + testTicket[2:],
	} {
		s := newService(t)
		s.ticket = ticket
		c, m := client(t, s)
		open, pages := returning(t, s, nil)
		got := c.SignIn(context.Background(), open)
		if got.State != SignedIn || got.Failure != NoFailure || len(m.held) != 1 {
			t.Error(name, got.State, got.Failure)
		}
		// What is shown may hold the ticket in a form masked would miss.
		if page := <-pages; page != (shown{200, "in"}) {
			t.Error(name, page.status)
		}
	}
}

func TestATicketGoesNowhereWithoutASignIn(t *testing.T) {
	for name, x := range map[string]struct {
		spoil func(*service, *store)
		why   Failure
	}{
		"signature": {func(s *service, _ *store) { s.sign = newKey(t) }, NotCompleted},
		"not saved": {func(_ *service, m *store) { m.setErr = errors.New("locked") }, NotSaved},
	} {
		s := newService(t)
		s.ticket = testTicket
		c, m := client(t, s)
		x.spoil(s, m)
		open, pages := returning(t, s, nil)
		got := c.SignIn(context.Background(), open)
		if page := <-pages; got.Failure != x.why || page != (shown{200, "failed"}) {
			t.Error(name, masked(got), masked(page))
		}
		if _, revoked := s.count(); len(revoked) != 1 {
			t.Error(name, "not revoked")
		}
	}

	// Given up on before it was stored.
	s := newService(t)
	s.ticket = testTicket
	c, m := client(t, s)
	held, release := holdTokens(s)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	open, pages := returning(t, s, nil)
	done := signingIn(c, ctx, open)
	<-held
	cancel()
	release()
	if got, page := <-done, <-pages; got.State != SignedOut || page != (shown{200, "canceled"}) || m.sets != 0 {
		t.Fatal(masked(got), masked(page))
	}
	if _, revoked := s.count(); len(revoked) != 1 {
		t.Fatal("not revoked")
	}

	// Given up on while it was being stored: signed in, and not sent on.
	s = newService(t)
	s.ticket = testTicket
	c, m = client(t, s)
	m.setting, m.letGo = make(chan struct{}), make(chan struct{})
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	open, pages = returning(t, s, nil)
	done = signingIn(c, ctx, open)
	<-m.setting
	cancel()
	close(m.letGo)
	if got, page := <-done, <-pages; got.State != SignedIn || page != (shown{200, "in"}) {
		t.Fatal(masked(got), masked(page))
	}
}

func TestWhetherABrowserIsSentOnIsSettledAsItIsAnswered(t *testing.T) {
	s := newService(t)
	c, _ := client(t, s)
	const next = "https://a.example/oidc/website#t=" + testTicket
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	live := context.Background()
	for name, x := range map[string]struct {
		signIn, request context.Context
		taken           time.Time
		status          int
		to, page        string
	}{
		"all in order":   {live, live, time.Now(), 303, next, ""},
		"given up on":    {gone, live, time.Now(), 200, "", "in"},
		"ran late":       {live, live, time.Now().Add(-c.pageWait), 200, "", "pending"},
		"late, given up": {gone, live, time.Now().Add(-c.pageWait), 200, "", "pending"},
		"browser left":   {live, gone, time.Now(), 200, "", ""},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/callback", nil).WithContext(x.request)
		c.leave(x.signIn, w, r, result{"in", next}, x.taken)
		if w.Code != x.status || w.Header().Get("Location") != x.to || w.Body.String() != x.page {
			t.Error(name, w.Code, masked(w.Header().Get("Location")), masked(w.Body.String()))
		}
	}
}
