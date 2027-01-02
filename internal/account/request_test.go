package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// api records what reaches the service as the account, and answers by answer.
type api struct {
	mu     sync.Mutex
	tokens []string // the access tokens shown, in order
	answer func(n int, w http.ResponseWriter, r *http.Request)
}

func (a *api) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.tokens)
}

func withAPI(t *testing.T, answer func(n int, w http.ResponseWriter, r *http.Request)) (*service, *Client, *store, *api) {
	t.Helper()
	s := newService(t)
	a := &api{answer: answer}
	s.api = func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.tokens = append(a.tokens, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		n := len(a.tokens)
		a.mu.Unlock()
		if a.answer != nil {
			a.answer(n, w, r)
		}
	}
	c, m := signedIn(t, s)
	return s, c, m, a
}

var get = Request{Method: "GET", Path: "/api/list"}

// ask makes req as the sign-in there is now.
func ask(c *Client, req Request) (Response, Status, error) {
	now := c.Load()
	return c.Do(context.Background(), now.Account, now.Turn, req)
}

func posts(s *service) int {
	n, _ := s.count()
	return n
}

func TestARequestCarriesTheTokenOfTheSignInWithoutRenewing(t *testing.T) {
	type seen struct {
		method, path, match, kind, cookie, other string
		body                                     string
	}
	got := make(chan seen, 2)
	s, c, _, a := withAPI(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{r.Method, r.URL.Path, r.Header.Get("If-Match"), r.Header.Get("Content-Type"), r.Header.Get("Cookie"), r.URL.RawQuery, string(b)}
		http.SetCookie(w, &http.Cookie{Name: "k", Value: "v"})
		w.Header().Set("ETag", `"2"`)
		io.WriteString(w, "list")
	})
	put := Request{Method: "PUT", Path: "/api/list", Body: []byte("{}"),
		Header: http.Header{"if-match": {`"1"`}, "Content-Type": {"application/json"}}}
	for range 2 {
		res, status, err := ask(c, put)
		if err != nil || res.Status != 200 || res.ETag != `"2"` || string(res.Body) != "list" || status.State != SignedIn {
			t.Fatal(res, status, err)
		}
		if x := <-got; x != (seen{"PUT", "/api/list", `"1"`, "application/json", "", "", "{}"}) {
			t.Fatal(x)
		}
	}
	if posts(s) != 1 || !slices.Equal(a.tokens, []string{"access-1", "access-1"}) {
		t.Fatal(posts(s), len(a.tokens))
	}
}

func TestSomeWhoAskAtOnceAfterItRanOutShareOneRenewal(t *testing.T) {
	s, c, _, a := withAPI(t, nil)
	later(c, s, 9*time.Minute)
	now := c.Load()
	held, release := holdTokens(s)
	defer release()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res, _, err := c.Do(context.Background(), now.Account, now.Turn, get); err != nil || res.Status != 200 {
				t.Error(res.Status, err)
			}
		}()
	}
	<-held
	release()
	wg.Wait()
	if posts(s) != 2 || a.count() != 8 || slices.ContainsFunc(a.tokens, func(token string) bool { return token != "access-2" }) {
		t.Fatal(posts(s), a.count())
	}
	if got := c.Load(); got.Turn != now.Turn || got.Account != now.Account {
		t.Fatal("a renewal turned the sign-in")
	}
}

func TestATokenIsKeptNoLongerThanItIsGoodFor(t *testing.T) {
	for name, x := range map[string]struct {
		expires any
		good    time.Duration
	}{
		"as the service says": {600, 9 * time.Minute},
		"shorter":             {300, 4 * time.Minute},
		"longer":              {3600, 9 * time.Minute},
		"past all numbers":    {1e300, 9 * time.Minute},
	} {
		s, c, _, _ := withAPI(t, nil)
		s.set(func() { s.grant = map[string]any{"expires_in": x.expires} })
		later(c, s, 10*time.Minute)
		if _, _, err := ask(c, get); err != nil {
			t.Fatal(name, err)
		}
		later(c, s, x.good-time.Second)
		if _, _, err := ask(c, get); err != nil || posts(s) != 2 {
			t.Error(name, "renewed early", posts(s), err)
		}
		later(c, s, 2*time.Second)
		if _, _, err := ask(c, get); err != nil || posts(s) != 3 {
			t.Error(name, "kept too long", posts(s), err)
		}
	}
}

func TestARenewalWithoutAUsableTokenIsStoredAndNotRepeated(t *testing.T) {
	for name, grant := range map[string]map[string]any{
		"no token":        {"access_token": nil},
		"token a number":  {"access_token": 7},
		"token empty":     {"access_token": ""},
		"token spaced":    {"access_token": "a b"},
		"token two lines": {"access_token": "a\r\nb"},
		"no type":         {"token_type": nil},
		"another type":    {"token_type": "mac"},
		"type a list":     {"token_type": []string{"Bearer"}},
		"no life":         {"expires_in": nil},
		"life a string":   {"expires_in": "600"},
		"life zero":       {"expires_in": 0},
		"life negative":   {"expires_in": -5},
		"life too short":  {"expires_in": 60},
		"life beyond":     {"expires_in": json.RawMessage("1e999")},
	} {
		s, c, m, a := withAPI(t, nil)
		s.set(func() { s.grant = grant })
		later(c, s, 10*time.Minute)
		for range 3 {
			if _, status, err := ask(c, get); !errors.Is(err, ErrNoAccess) || status.State != SignedIn {
				t.Error(name, status.State, err)
			}
		}
		_, revoked := s.count()
		if held(t, c, m).RefreshToken != "refresh-2" || posts(s) != 2 || a.count() != 0 || len(revoked) != 0 {
			t.Error(name, posts(s), a.count(), len(revoked))
		}
		s.set(func() { s.grant = nil })
		later(c, s, time.Hour)
		if _, _, err := ask(c, get); err != nil || posts(s) != 3 {
			t.Error(name, "an hour on", posts(s), err)
		}
	}
}

func TestASignInWithoutAUsableTokenStillSignsIn(t *testing.T) {
	s := newService(t)
	s.grant = map[string]any{"access_token": map[string]any{}, "expires_in": "soon"}
	a := &api{}
	s.api = func(http.ResponseWriter, *http.Request) {}
	c, m := signedIn(t, s)
	if held(t, c, m).RefreshToken != "refresh-1" {
		t.Fatal("not stored")
	}
	for range 2 {
		if _, _, err := ask(c, get); !errors.Is(err, ErrNoAccess) {
			t.Fatal(err)
		}
	}
	if posts(s) != 1 || a.count() != 0 {
		t.Fatal(posts(s))
	}
}

func TestNothingIsAskedForWhereNoTokenMayBeHad(t *testing.T) {
	// The service is not answering: no second try until it is time.
	s, c, _, a := withAPI(t, nil)
	later(c, s, 10*time.Minute)
	s.set(func() { s.status["/token"] = 500 })
	for range 3 {
		if _, status, err := ask(c, get); !errors.Is(err, ErrNotNow) || status.State != SignedIn || status.Retry.IsZero() {
			t.Fatal(status.State, err)
		}
	}
	if posts(s) != 2 || a.count() != 0 {
		t.Fatal(posts(s), a.count())
	}

	// A store that does not say.
	s, c, m, a := withAPI(t, nil)
	now := c.Load()
	m.getErr = errors.New("locked")
	if _, status, err := c.Do(context.Background(), now.Account, now.Turn, get); !errors.Is(err, ErrNotNow) || status.State != Unreadable {
		t.Fatal(status.State, err)
	}
	// One that still holds what was to be cleared.
	m.getErr, m.setErr, m.deleteErr = nil, errors.New("locked"), errors.New("locked")
	c.SignOut(context.Background())
	if _, status, err := c.Do(context.Background(), now.Account, now.Turn, get); !errors.Is(err, ErrSession) || status.State != Uncleared {
		t.Fatal(status.State, err)
	}
	if a.count() != 0 || posts(s) != 1 {
		t.Fatal(a.count(), posts(s))
	}

	// Signed out, and an ask for another sign-in.
	s, c, _, a = withAPI(t, nil)
	now = c.Load()
	for _, ask := range []struct {
		account string
		turn    uint64
	}{{"other", now.Turn}, {now.Account, now.Turn + 1}, {"", 0}} {
		if _, _, err := c.Do(context.Background(), ask.account, ask.turn, get); !errors.Is(err, ErrSession) {
			t.Error(err)
		}
	}
	c.SignOut(context.Background())
	if _, status, err := c.Do(context.Background(), now.Account, now.Turn, get); !errors.Is(err, ErrSession) || status.State != SignedOut || status.Account != "" {
		t.Fatal(status.State, err)
	}
	if a.count() != 0 || posts(s) != 1 {
		t.Fatal(a.count(), posts(s))
	}
}

func TestAnAnswerToASignInThatIsOverIsDropped(t *testing.T) {
	again := func(t *testing.T, s *service, c *Client, sub string) {
		s.set(func() { s.claims = func(m map[string]any) { m["sub"] = sub } })
		if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn {
			t.Fatal(got.State)
		}
	}
	for name, end := range map[string]func(*testing.T, *service, *Client){
		"signed out":           func(_ *testing.T, _ *service, c *Client) { c.SignOut(context.Background()) },
		"another account":      func(t *testing.T, s *service, c *Client) { again(t, s, c, "other") },
		"the same, once again": func(t *testing.T, s *service, c *Client) { again(t, s, c, "sub-secret") },
	} {
		for _, status := range []int{200, 401} {
			reached, release := make(chan struct{}, 1), make(chan struct{})
			s, c, _, a := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
				reached <- struct{}{}
				<-release
				w.WriteHeader(status)
				io.WriteString(w, "list")
			})
			now := c.Load()
			type answer struct {
				res Response
				err error
			}
			done := make(chan answer, 1)
			go func() {
				res, _, err := c.Do(context.Background(), now.Account, now.Turn, get)
				done <- answer{res, err}
			}()
			<-reached
			end(t, s, c)
			close(release)
			got := <-done
			if !errors.Is(got.err, ErrSession) || !got.res.Sent || got.res.Status != 0 || got.res.Body != nil {
				t.Error(name, status, got.res.Status, got.err)
			}
			if a.count() != 1 {
				t.Error(name, status, "sent again", a.count())
			}
		}
	}
}

func TestA401HasTheTokenReplacedOnce(t *testing.T) {
	for name, x := range map[string]struct {
		refused, want, sent int
	}{
		"once":  {1, 200, 2},
		"twice": {2, 401, 2},
	} {
		s, c, _, a := withAPI(t, func(n int, w http.ResponseWriter, _ *http.Request) {
			if n <= x.refused {
				w.WriteHeader(401)
			}
		})
		res, _, err := ask(c, get)
		if err != nil || res.Status != x.want || a.count() != x.sent || posts(s) != 2 {
			t.Error(name, res.Status, err, a.count(), posts(s))
		}
		if !slices.Equal(a.tokens, []string{"access-1", "access-2"}) {
			t.Error(name, "the same token again")
		}
	}
}

func TestNoOtherStatusIsAskedAgain(t *testing.T) {
	for _, status := range []int{204, 304, 403, 404, 410, 412, 429, 500, 503} {
		s, c, _, a := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		})
		res, _, err := ask(c, get)
		want := time.Duration(0)
		if status == 429 || status == 503 {
			want = 30 * time.Second
		}
		if err != nil || res.Status != status || res.RetryAfter != want || a.count() != 1 || posts(s) != 1 {
			t.Error(status, res.Status, res.RetryAfter, err, a.count())
		}
	}
}

func TestWhatIsNotAWholeAnswerIsNone(t *testing.T) {
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	stuck := make(chan struct{})
	defer close(stuck)
	for name, x := range map[string]struct {
		answer func(http.ResponseWriter)
		status int
		err    error
	}{
		"a redirect": {func(w http.ResponseWriter) {
			w.Header().Set("Location", other.URL)
			w.WriteHeader(307)
		}, 307, nil},
		"as long as may be": {func(w http.ResponseWriter) { w.Write(make([]byte, maxBody)) }, 200, nil},
		"too long":          {func(w http.ResponseWriter) { w.Write(make([]byte, maxBody+1)) }, 200, ErrNoAnswer},
		"broken off": {func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "half")
		}, 200, ErrNoAnswer},
		"dropped": {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, 0, ErrNoAnswer},
		"silent":  {func(http.ResponseWriter) { <-stuck }, 0, ErrNoAnswer},
	} {
		_, c, _, a := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) { x.answer(w) })
		if name == "silent" {
			c.http.Timeout = 50 * time.Millisecond
		}
		res, _, err := ask(c, Request{Method: "PUT", Path: "/api/list", Body: []byte("{}")})
		if err != x.err || res.Status != x.status || err != nil && (res.Body != nil || res.ETag != "") || !res.Sent || a.count() != 1 {
			t.Error(name, res.Status, len(res.Body), err, a.count())
		}
	}
	if elsewhere != 0 {
		t.Fatal("followed")
	}
}

func TestWhatIsNotToBeAskedIsNotSent(t *testing.T) {
	s, c, _, a := withAPI(t, nil)
	for name, req := range map[string]Request{
		"no slash":   {Method: "GET", Path: "api"},
		"empty":      {Method: "GET"},
		"a host":     {Method: "GET", Path: "@other.example/api"},
		"a query":    {Method: "GET", Path: "/api?x=1"},
		"a fragment": {Method: "GET", Path: "/api#x"},
		"a method":   {Method: "G T", Path: "/api"},
		"a cookie":   {Method: "GET", Path: "/api", Header: http.Header{"Cookie": {"k=v"}}},
		"its own":    {Method: "GET", Path: "/api", Header: http.Header{"authorization": {"Bearer x"}}},
	} {
		if _, _, err := ask(c, req); !errors.Is(err, ErrRequest) {
			t.Error(name, err)
		}
	}
	if a.count() != 0 || posts(s) != 1 {
		t.Fatal(a.count())
	}
}

func TestARefreshRefusedWhileAskingEndsTheSignIn(t *testing.T) {
	s, c, m, a := withAPI(t, nil)
	now := c.Load()
	later(c, s, 10*time.Minute)
	s.set(func() { s.revoked = append(s.revoked, "refresh-1") })
	_, status, err := c.Do(context.Background(), now.Account, now.Turn, get)
	if !errors.Is(err, ErrSession) || status.State != SignedOut || status.Failure != Expired || len(m.held) != 0 || a.count() != 0 {
		t.Fatal(status.State, status.Failure, err)
	}
}

func TestGivingUpOnARequestStartsNoWait(t *testing.T) {
	s, c, _, a := withAPI(t, nil)
	now := c.Load()
	later(c, s, 10*time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, status, err := c.Do(ctx, now.Account, now.Turn, get); !errors.Is(err, context.Canceled) || !status.Retry.IsZero() {
		t.Fatal(status.Retry, err)
	}
	if _, _, err := ask(c, get); err != nil || a.count() != 1 || posts(s) != 2 {
		t.Fatal(err, posts(s))
	}
}

func TestTheMarkTellsAccountsAndIssuersApart(t *testing.T) {
	as := func(s *service, sub string) Status {
		s.claims = func(m map[string]any) { m["sub"] = sub }
		c, _ := client(t, s)
		return c.SignIn(context.Background(), browser(t, s))
	}
	s, other := newService(t), newService(t)
	one, same, two, elsewhere := as(s, "one"), as(s, "one"), as(s, "two"), as(other, "one")
	if len(one.Account) != 64 || one.Account != same.Account || one.Account == two.Account || one.Account == elsewhere.Account ||
		strings.Contains(one.Account, "one") {
		t.Fatal(one.Account, same.Account, two.Account, elsewhere.Account)
	}

	s = newService(t)
	c, _ := signedIn(t, s)
	first := c.Load()
	c.SignOut(context.Background())
	if got := c.Load(); got.Account != "" {
		t.Fatal("marked while signed out")
	}
	second := c.SignIn(context.Background(), browser(t, s))
	if second.Account != first.Account || second.Turn <= first.Turn+1 {
		t.Fatal(first.Turn, second.Turn)
	}
}

func TestNoAccessTokenIsToldOrStored(t *testing.T) {
	var said strings.Builder
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	const secret = "quite-a-secret-token"
	s := newService(t)
	s.grant = map[string]any{"access_token": secret}
	s.set(func() { s.api = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) } })
	c, m := signedIn(t, s)
	var told []string
	note := func(res Response, status Status, err error) {
		told = append(told, fmt.Sprintf("%+v %+v %v", res, status, err))
	}
	note(ask(c, get))
	s.set(func() { s.api = func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) } })
	note(ask(c, get))
	note(ask(c, Request{Method: "G T", Path: "/api"}))
	c.SignOut(context.Background())
	note(ask(c, get))
	told = append(told, said.String(), fmt.Sprint(m.held))
	for i, text := range told {
		if strings.Contains(text, secret) {
			t.Error("told", i)
		}
	}
}

// refusedFirst answers 401 to the requests named, holding the one numbered wait
// until it is let go.
func refusedFirst(wait int, reached chan<- struct{}, release <-chan struct{}, refused ...int) func(int, http.ResponseWriter, *http.Request) {
	return func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == wait {
			reached <- struct{}{}
			<-release
		}
		if slices.Contains(refused, n) {
			w.WriteHeader(401)
		}
	}
}

func TestALate401DoesNotTouchTheNextSignIn(t *testing.T) {
	for name, x := range map[string]struct {
		wait    int
		refused []int
		posts   int
	}{
		"to the first try":  {1, []int{1}, 2},
		"to the second try": {2, []int{1, 2}, 3},
	} {
		reached, release := make(chan struct{}, 1), make(chan struct{})
		s, c, _, _ := withAPI(t, refusedFirst(x.wait, reached, release, x.refused...))
		// The service gives the same token value again.
		s.set(func() { s.grant = map[string]any{"access_token": "access-1"} })
		now := c.Load()
		done := make(chan error, 1)
		go func() {
			_, _, err := c.Do(context.Background(), now.Account, now.Turn, get)
			done <- err
		}()
		<-reached
		if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn {
			t.Fatal(got.State)
		}
		close(release)
		if err := <-done; !errors.Is(err, ErrSession) {
			t.Error(name, err)
		}
		if res, _, err := ask(c, get); err != nil || res.Status != 200 || posts(s) != x.posts {
			t.Error(name, res.Status, err, posts(s))
		}
	}
}

// movable gives c a clock that a test may move while c is at work.
func movable(c *Client) (move func(time.Duration)) {
	var moved atomic.Int64
	was := c.now
	c.now = func() time.Time { return was().Add(time.Duration(moved.Load())) }
	return func(d time.Duration) { moved.Add(int64(d)) }
}

func TestATokenThatRanOutOnTheWayHoldsOffRenewing(t *testing.T) {
	// A second of use, and an answer two seconds in coming.
	short := func(s *service, move func(time.Duration)) {
		s.set(func() {
			s.grant = map[string]any{"expires_in": 61}
			s.claims = func(map[string]any) { move(2 * time.Second) }
		})
	}
	for _, x := range []struct {
		name   string
		signIn bool
		posts  int
	}{{"renewed", false, 2}, {"signed in", true, 1}} {
		s := newService(t)
		s.api = func(http.ResponseWriter, *http.Request) {}
		c, m := client(t, s)
		move := movable(c)
		if x.signIn {
			short(s, move)
		}
		if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn {
			t.Fatal(got.State)
		}
		if !x.signIn {
			short(s, move)
			move(10 * time.Minute)
		}
		for range 3 {
			if _, _, err := ask(c, get); !errors.Is(err, ErrNoAccess) {
				t.Error(x.name, err)
			}
		}
		if posts(s) != x.posts || held(t, c, m).RefreshToken != fmt.Sprintf("refresh-%d", x.posts) {
			t.Error(x.name, posts(s))
		}
	}
}

func TestASecond401HoldsOffRenewing(t *testing.T) {
	var refusing atomic.Bool
	refusing.Store(true)
	for name, lift := range map[string]func(*testing.T, *service, *Client){
		"an hour on": func(_ *testing.T, s *service, c *Client) { later(c, s, time.Hour) },
		"signed in again": func(t *testing.T, s *service, c *Client) {
			if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn {
				t.Fatal(got.State)
			}
		},
		"signed out and in": func(t *testing.T, s *service, c *Client) {
			c.SignOut(context.Background())
			c.SignIn(context.Background(), browser(t, s))
		},
	} {
		refusing.Store(true)
		s, c, _, a := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			if refusing.Load() {
				w.WriteHeader(401)
			}
		})
		if res, _, err := ask(c, get); err != nil || res.Status != 401 || posts(s) != 2 {
			t.Fatal(name, res.Status, err, posts(s))
		}
		for range 3 {
			if _, status, err := ask(c, get); !errors.Is(err, ErrNoAccess) || status.State != SignedIn {
				t.Error(name, status.State, err)
			}
		}
		if posts(s) != 2 || a.count() != 2 {
			t.Error(name, "asked on", posts(s), a.count())
		}
		refusing.Store(false)
		lift(t, s, c)
		if res, _, err := ask(c, get); err != nil || res.Status != 200 || posts(s) != 3 {
			t.Error(name, "not lifted", res.Status, err, posts(s))
		}
	}
}

func TestAStoreThatDoesNotSayWhenTheAnswerComesIsNoEndOfTheSignIn(t *testing.T) {
	for _, status := range []int{200, 401} {
		reached, release := make(chan struct{}, 1), make(chan struct{})
		s, c, m, a := withAPI(t, func(n int, w http.ResponseWriter, _ *http.Request) {
			if n == 1 {
				reached <- struct{}{}
				<-release
				w.WriteHeader(status)
			}
		})
		now := c.Load()
		type answer struct {
			res    Response
			status Status
			err    error
		}
		done := make(chan answer, 1)
		go func() {
			res, st, err := c.Do(context.Background(), now.Account, now.Turn, get)
			done <- answer{res, st, err}
		}()
		<-reached
		locked := func(err error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.getErr = err
		}
		locked(errors.New("locked"))
		close(release)
		got := <-done
		if !errors.Is(got.err, ErrNotNow) || got.status.State != Unreadable || !got.res.Sent || got.res.Status != 0 || got.res.Body != nil {
			t.Error(status, got.status.State, got.res.Status, got.err)
		}
		locked(nil)
		if _, _, err := ask(c, get); err != nil || a.count() != 2 || posts(s) != 1 {
			t.Error(status, err, a.count(), posts(s))
		}
	}
}

// Two at a time, each retry held until the next one's is on its way: no one of
// them is refused twice over the same token while it is still the one held.
func TestRefusalsThatInterleaveRenewOnce(t *testing.T) {
	held := make(chan chan struct{}, 1)
	s, c, _, _ := withAPI(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n%2 == 0 {
			release := make(chan struct{})
			held <- release
			<-release
		}
		w.WriteHeader(401)
	})
	type answer struct {
		res Response
		err error
	}
	var release chan struct{}
	var waiting chan answer
	finish := func() {
		if release == nil {
			return
		}
		close(release)
		if got := <-waiting; got.err != nil || got.res.Status != 401 {
			t.Error("the held one:", got.res.Status, got.err)
		}
		release = nil
	}
	var answers []answer
	for range 5 {
		done := make(chan answer, 1)
		go func() {
			res, _, err := ask(c, get)
			done <- answer{res, err}
		}()
		select {
		case next := <-held:
			finish()
			release, waiting = next, done
		case got := <-done:
			answers = append(answers, got)
		}
	}
	finish()
	if posts(s) != 2 {
		t.Fatal("token posts", posts(s))
	}
	// The one that brought on the wait is told of the 401, those after it not.
	for i, got := range answers {
		if i == 0 && (got.err != nil || got.res.Status != 401) || i > 0 && !errors.Is(got.err, ErrNoAccess) {
			t.Error(i, got.res.Status, got.err)
		}
	}
}

func TestATokenRefusedAfterOneUseIsReplacedOnceAnHour(t *testing.T) {
	var mu sync.Mutex
	used := map[string]bool{}
	s, c, _, _ := withAPI(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		token := r.Header.Get("Authorization")
		if used[token] {
			w.WriteHeader(401)
		}
		used[token] = true
	})
	want := func(status, count int) {
		t.Helper()
		res, _, err := ask(c, get)
		if status == 0 && !errors.Is(err, ErrNoAccess) || status != 0 && (err != nil || res.Status != status) || posts(s) != count {
			t.Fatal(res.Status, err, "token posts", posts(s))
		}
	}
	want(200, 1)
	want(200, 2)
	want(401, 2)
	for range 3 {
		want(0, 2)
	}
	// The wait over, one more try and one more replacement.
	later(c, s, time.Hour)
	want(200, 3)
	want(200, 4)
	want(401, 4)
	// A new sign-in starts over.
	if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn {
		t.Fatal(got.State)
	}
	want(200, 5)
	want(200, 6)
}

func TestARenewalForAnOldTokenLeavesTheRefusalCounted(t *testing.T) {
	var refuse atomic.Bool
	s, c, _, _ := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		if refuse.Swap(false) {
			w.WriteHeader(401)
		}
	})
	refuse.Store(true)
	if res, _, err := ask(c, get); err != nil || res.Status != 200 || posts(s) != 2 {
		t.Fatal(res.Status, err, posts(s))
	}
	later(c, s, 10*time.Minute)
	if _, _, err := ask(c, get); err != nil || posts(s) != 3 {
		t.Fatal(err, posts(s))
	}
	refuse.Store(true)
	if res, _, err := ask(c, get); err != nil || res.Status != 401 || posts(s) != 3 {
		t.Fatal(res.Status, err, posts(s))
	}
}

func TestALate401OfAReplacedTokenStartsNoWait(t *testing.T) {
	reached, release := make(chan struct{}, 1), make(chan struct{})
	s, c, _, _ := withAPI(t, refusedFirst(1, reached, release, 1, 2))
	done := make(chan error, 1)
	go func() {
		res, _, err := ask(c, get)
		if err == nil && res.Status != 200 {
			err = fmt.Errorf("status %d", res.Status)
		}
		done <- err
	}()
	<-reached
	// Refused while the first is on its way, and replaced.
	if res, _, err := ask(c, get); err != nil || res.Status != 200 {
		t.Fatal(res.Status, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if res, _, err := ask(c, get); err != nil || res.Status != 200 || posts(s) != 2 {
		t.Fatal(res.Status, err, posts(s))
	}
}

func TestWhereNoConnectionIsHadNothingWasSent(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	untrusted := httptest.NewUnstartedServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = log.New(io.Discard, "", 0)
	untrusted.StartTLS()
	defer untrusted.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) }))
	defer proxy.Close()
	through, _ := url.Parse(proxy.URL)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, x := range map[string]struct {
		ctx       context.Context
		address   string
		transport *http.Transport
	}{
		"refused": {context.Background(), gone.URL, &http.Transport{}},
		"no name": {context.Background(), "http://name.invalid", &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
		}}},
		"proxy":    {context.Background(), "https://name.invalid", &http.Transport{Proxy: http.ProxyURL(through)}},
		"tls":      {context.Background(), untrusted.URL, &http.Transport{}},
		"canceled": {canceled, proxy.URL, &http.Transport{}},
	} {
		c, _ := client(t, newService(t))
		c.http.Transport = x.transport
		res, err := c.send(x.ctx, "PUT", x.address+"/api/list", http.Header{}, []byte("{}"), "token")
		if err == nil || res.Sent {
			t.Error(name, res.Sent, err)
		}
	}
}

func TestDoSaysWhetherTheRequestMayHaveArrived(t *testing.T) {
	put := Request{Method: "PUT", Path: "/api/list", Body: []byte("{}")}

	// No connection, through Do.
	_, c, _, a := withAPI(t, nil)
	c.http.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("refused")
	}}
	if res, _, err := ask(c, put); !errors.Is(err, ErrNoAnswer) || res.Sent || a.count() != 0 {
		t.Error("refused", res.Sent, err)
	}

	// Given up on while the answer is awaited.
	reached, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	_, c, _, _ = withAPI(t, func(int, http.ResponseWriter, *http.Request) {
		reached <- struct{}{}
		<-release
	})
	now := c.Load()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-reached
		cancel()
	}()
	if res, _, err := c.Do(ctx, now.Account, now.Turn, put); !errors.Is(err, context.Canceled) || !res.Sent {
		t.Error("canceled awaiting", res.Sent, err)
	}
	if res, _, err := c.Do(ctx, now.Account, now.Turn, put); !errors.Is(err, context.Canceled) || res.Sent {
		t.Error("canceled before", res.Sent, err)
	}

	// Refused, and no token to try again with: the try made was not acted on.
	s, c, _, a := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) })
	s.set(func() { s.status["/token"] = 500 })
	if res, _, err := ask(c, put); !errors.Is(err, ErrNotNow) || res.Sent || res.Status != 0 || a.count() != 1 {
		t.Error("no renewal", res.Sent, res.Status, err)
	}

	// A wait asked for by an answer that breaks off.
	_, c, _, _ = withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7200")
		w.Header().Set("ETag", `"1"`)
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(429)
		io.WriteString(w, "half")
	})
	res, _, err := ask(c, put)
	if !errors.Is(err, ErrNoAnswer) || !res.Sent || res.Status != 429 || res.RetryAfter != 2*time.Hour || res.ETag != "" || res.Body != nil {
		t.Error("broken off", res.Sent, res.Status, res.RetryAfter, err)
	}

	// Answered.
	_, c, _, _ = withAPI(t, nil)
	if res, _, err := ask(c, put); err != nil || !res.Sent {
		t.Error("answered", res.Sent, err)
	}
	if res, _, err := ask(c, Request{Method: "G T", Path: "/api"}); !errors.Is(err, ErrRequest) || res.Sent {
		t.Error("not a method", res.Sent, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// closing runs after as a body is closed, once it has been read.
type closing struct {
	io.ReadCloser
	after func()
}

func (c closing) Close() error {
	defer c.after()
	return c.ReadCloser.Close()
}

// Whatever a request is doing as the caller calls it off, that is what is told,
// with what had been learnt of it, and nothing is left to be waited out.
func TestARequestCalledOffAtAnyStage(t *testing.T) {
	put := Request{Method: "PUT", Path: "/api/list", Body: []byte("{}")}
	// An answer of status, of which only a part has come.
	part := func(w http.ResponseWriter, status int) {
		w.Header().Set("Retry-After", "7200")
		w.Header().Set("ETag", `"1"`)
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(status)
		io.WriteString(w, "half")
		w.(http.Flusher).Flush()
	}
	for name, x := range map[string]struct {
		status int
		sent   bool
		err    error
	}{
		"while renewing":               {0, false, context.Canceled},
		"while connecting":             {0, false, context.Canceled},
		"awaiting the answer":          {0, true, context.Canceled},
		"reading a 200":                {200, true, context.Canceled},
		"reading a 429":                {429, true, context.Canceled},
		"read to the end":              {200, true, nil},
		"its own time up, not called":  {200, true, ErrNoAnswer},
		"broken off by the other side": {200, true, ErrNoAnswer},
	} {
		reached, release := make(chan struct{}, 4), make(chan struct{})
		let := sync.OnceFunc(func() { close(release) })
		var first atomic.Bool
		first.Store(true)
		s, c, _, _ := withAPI(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			if !first.CompareAndSwap(true, false) {
				return
			}
			switch name {
			case "awaiting the answer":
				reached <- struct{}{}
				<-release
			case "reading a 200", "its own time up, not called":
				part(w, 200)
				<-release
			case "reading a 429":
				part(w, 429)
				<-release
			case "broken off by the other side":
				part(w, 200)
				panic(http.ErrAbortHandler)
			}
		})
		t.Cleanup(let)
		now := c.Load()
		ctx, cancel := context.WithCancel(context.Background())
		var blocked atomic.Bool
		next := http.DefaultTransport.(*http.Transport).Clone()
		next.DisableKeepAlives = true
		next.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			if blocked.CompareAndSwap(true, false) {
				reached <- struct{}{}
				<-release
				return nil, errors.New("too late")
			}
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			res, err := next.RoundTrip(r)
			if err == nil && r.URL.Path == put.Path {
				switch name {
				case "reading a 200", "reading a 429":
					// The headers are in: from here it is the body.
					reached <- struct{}{}
				case "read to the end":
					res.Body = closing{res.Body, cancel}
				}
			}
			return res, err
		})
		switch name {
		case "while renewing":
			later(c, s, time.Hour)
			held, unhold := holdTokens(s)
			go func() {
				<-held
				cancel()
				unhold()
			}()
		case "while connecting":
			blocked.Store(true)
		case "its own time up, not called":
			c.http.Timeout = 300 * time.Millisecond
		}
		go func() {
			select {
			case <-reached:
				cancel()
			case <-release:
			}
		}()
		res, _, err := c.Do(ctx, now.Account, now.Turn, put)
		cancel()
		wait := time.Duration(0)
		if x.status == 429 {
			wait = 2 * time.Hour
		}
		if !errors.Is(err, x.err) || x.err == nil && err != nil || res.Sent != x.sent || res.Status != x.status || res.RetryAfter != wait {
			t.Error(name, err, res.Sent, res.Status, res.RetryAfter)
		}
		let()
		c.http.Timeout = 10 * time.Second

		// The sign-in is as good as before, and so is one made anew.
		if res, _, err := ask(c, put); err != nil || res.Status != 200 {
			t.Error(name, "asked again:", err, res.Status)
		}
		c.SignOut(context.Background())
		if got := c.SignIn(context.Background(), browser(t, s)); got.State != SignedIn || got.Failure != NoFailure {
			t.Fatal(name, got.State, got.Failure)
		}
		if res, _, err := ask(c, put); err != nil || res.Status != 200 {
			t.Error(name, "signed in anew:", err, res.Status)
		}
	}
}
