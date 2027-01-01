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
	"testing"
	"time"
)

type store struct {
	mu                        sync.Mutex
	held                      map[string][]byte
	gets                      int
	getErr, setErr, deleteErr error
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
	s.mu.Lock()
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
		reply(map[string]string{"refresh_token": "refresh-" + strconv.Itoa(s.n), "id_token": signed + "." + b64(sig), "access_token": "access"})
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
	c, err := New(s.URL, m, http.DefaultTransport, "back to the app")
	if err != nil {
		t.Fatal(err)
	}
	return c, m
}

// comeBack is the browser's return to the app with what change leaves.
func comeBack(t *testing.T, s *service, address string, change func(q url.Values, req *http.Request)) (int, string) {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	a := u.Query()
	s.set(func() { s.nonce = a.Get("nonce") })
	q := url.Values{"code": {"code"}, "state": {a.Get("state")}, "iss": {s.URL}}
	req, err := http.NewRequest("GET", a.Get("redirect_uri"), nil)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	if change != nil {
		change(q, req)
	}
	req.URL.RawQuery = q.Encode()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode == 200 && (res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Referrer-Policy") != "no-referrer") {
		t.Error("the page may be kept")
	}
	return res.StatusCode, string(body)
}

func browser(t *testing.T, s *service) func(string) error {
	return func(address string) error {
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
		if _, err := New(ok, &store{}, nil, ""); err != nil {
			t.Error("refused", ok)
		}
	}
	for _, no := range []string{"", "http://comments.forsakesoul.cc", "https://a.example/", "https://a.example/x", "https://u@a.example",
		"https://a.example?x", "https://a.example#x", "http://localhost:1", "http://127.0.0.1", "http://127.0.0.1:0",
		"http://127.0.0.1:65536", "http://127.0.0.1:1/", "ftp://a.example", "https://"} {
		if _, err := New(no, &store{}, nil, ""); err == nil {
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
	if !slices.Equal(names, []string{"nonce", "refresh_token", "renewed", "sub"}) {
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
	got := c.SignIn(context.Background(), func(address string) error {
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
		if status, page := comeBack(t, s, address, nil); status != 200 || page != "back to the app" {
			t.Error(status, page)
		}
		return nil
	})
	if got.State != SignedIn {
		t.Fatal(got)
	}
}

func TestARefusalEndsTheSignIn(t *testing.T) {
	s := newService(t)
	for name, change := range map[string]func(url.Values, *http.Request){
		"refused":   func(q url.Values, _ *http.Request) { q.Del("code"); q.Set("error", "access_denied") },
		"no code":   func(q url.Values, _ *http.Request) { q.Del("code") },
		"two codes": func(q url.Values, _ *http.Request) { q.Add("code", "other") },
	} {
		c, m := client(t, s)
		got := c.SignIn(context.Background(), func(address string) error { comeBack(t, s, address, change); return nil })
		if got.State != SignedOut || got.Failure != NotCompleted || len(m.held) != 0 {
			t.Error(name, got)
		}
	}
	if posts, _ := s.count(); posts != 0 {
		t.Fatal("asked for tokens")
	}
	c, _ := client(t, s)
	if got := c.SignIn(context.Background(), func(string) error { return errors.New("no browser") }); got.Failure != NotCompleted {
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
		next, err := New(s.URL, m, http.DefaultTransport, "")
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
