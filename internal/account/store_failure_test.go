package account

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"
)

// cancelling gives up during the nth read from when it was put in.
type cancelling struct {
	Secrets
	n      int
	cancel context.CancelFunc
}

func (s *cancelling) Get(key string) ([]byte, error) {
	if s.n--; s.n == 0 {
		s.cancel()
	}
	return s.Secrets.Get(key)
}

func TestGivenUpOnWhileTheStoreIsReadLeavesAllAsItWas(t *testing.T) {
	for name, x := range map[string]struct {
		signedIn, sync bool
		reads          int // up to the one under the lock
	}{
		"signing in":                {false, false, 1},
		"signing in over a sign-in": {true, false, 1},
		"asking leave, signed out":  {false, true, 2},
		"asking leave, signed in":   {true, true, 2},
	} {
		s := newService(t)
		s.api = func(http.ResponseWriter, *http.Request) {}
		c, m := client(t, s)
		if x.signedIn {
			c, m = signedIn(t, s)
		}
		before := c.Load()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c.secrets = &cancelling{m, x.reads, cancel}
		var got Status
		if x.sync {
			got = c.SignInToSync(ctx, browser(t, s))
		} else {
			got = c.SignIn(ctx, browser(t, s))
		}
		_, revoked := s.count()
		issued := "refresh-1"
		if x.signedIn {
			issued = "refresh-2"
		}
		if got.Failure != NoFailure || got.Sync || c.Load() != before || !slices.Equal(revoked, []string{issued}) {
			t.Error(name, got.State, got.Failure, revoked)
		}
		if x.signedIn {
			if _, _, err := ask(c, get); err != nil || posts(s) != 2 {
				t.Error(name, "the token held", err, posts(s))
			}
		}
	}
}

// failingStore reports every write as failed, having done with it as told.
type failingStore struct {
	*store
	did    string // "new", "old", "unreadable" or "other"
	mu     sync.Mutex
	unread bool
}

func (s *failingStore) Set(key string, value []byte) error {
	switch s.did {
	case "new", "unreadable":
		s.store.Set(key, value)
	case "other":
		s.store.Set(key, []byte(`{"sub":"x"`))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unread = s.did == "unreadable"
	return errors.New("failed, it says")
}

func (s *failingStore) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unread {
		return nil, errors.New("locked")
	}
	return s.store.Get(key)
}

func (s *failingStore) readable() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unread, s.did = false, "new"
}

func TestAWriteThatIsSaidToHaveFailedGoesByWhatReadsBack(t *testing.T) {
	const (
		works    = "works" // Do makes its request
		waits    = "waits" // not until the store says, and then it does
		ended    = "ended" // there is no sign-in to make it in
		noStored = ""
	)
	type want struct {
		state   State
		failure Failure
		stored  string // the refresh token
		revoked []string
		do      string
	}
	revoked := func(n ...string) []string { return n }
	unknown := want{Unreadable, NoFailure, "refresh-1", nil, waits}
	garbled := want{Unreadable, NoFailure, noStored, nil, ended}
	over := want{Unreadable, NoFailure, "refresh-2", nil, waits}
	again := want{SignedOut, SignInAgain, noStored, revoked("refresh-2"), ended}
	first := map[string]want{
		"new":        {SignedIn, NoFailure, "refresh-1", nil, works},
		"old":        {SignedOut, NotSaved, noStored, revoked("refresh-1"), ended},
		"unreadable": unknown,
		"other":      garbled,
	}
	for entry, cases := range map[string]map[string]want{
		"signing in":               first,
		"asking leave, signed out": first,
		"asking leave, signed in": {
			"new":        {SignedIn, NoFailure, "refresh-2", revoked("refresh-1"), works},
			"old":        {SignedIn, NotSaved, "refresh-1", revoked("refresh-2"), works},
			"unreadable": over,
			"other":      garbled,
		},
		"renewing": {
			"new": {SignedIn, NoFailure, "refresh-2", nil, works},
			"old": again,
			// The old token is spent, so there is nothing to keep.
			"unreadable": again,
			"other":      again,
		},
	} {
		for did, w := range cases {
			name := entry + ", reading back " + did
			s := newService(t)
			s.api = func(http.ResponseWriter, *http.Request) {}
			c, m := client(t, s)
			f := &failingStore{store: m, did: did}
			if entry == "asking leave, signed in" || entry == "renewing" {
				c, m = signedIn(t, s)
				f.store = m
			}
			before := c.Load()
			c.secrets = f
			var got Status
			switch entry {
			case "signing in":
				got = c.SignIn(context.Background(), browser(t, s))
			case "renewing":
				later(c, s, renewEvery)
				got = c.Renew(context.Background())
			default:
				got = c.SignInToSync(context.Background(), browser(t, s))
			}
			_, gone := s.count()
			if got.State != w.state || got.Failure != w.failure || did != "other" && held(t, c, m).RefreshToken != w.stored || !slices.Equal(gone, w.revoked) {
				t.Error(name, got.State, got.Failure, gone)
				continue
			}
			if w.do == waits {
				if got.Account != "" || got.Grant != "" {
					t.Error(name, "claims a sign-in")
				}
				if _, _, err := c.Do(context.Background(), before.Account, before.Turn, get); !errors.Is(err, ErrNotNow) && !errors.Is(err, ErrSession) {
					t.Error(name, "while unread", err)
				}
				f.readable()
				// What was held is let go of, and what is there works.
				if now := c.Load(); now.State != SignedIn || now.Turn == before.Turn {
					t.Error(name, "not let go of", now.State)
				}
			}
			if did == "unreadable" && w.do == ended {
				f.readable()
			}
			was := posts(s)
			_, _, err := ask(c, get)
			switch w.do {
			case ended:
				if !errors.Is(err, ErrSession) {
					t.Error(name, err)
				}
			case waits:
				if err != nil || posts(s) != was+1 {
					t.Error(name, "does not work", err)
				}
			default:
				if err != nil {
					t.Error(name, err)
				}
			}
			if did == "old" && w.state == SignedIn && (c.Load().Grant != before.Grant || c.Load().Turn != before.Turn) {
				t.Error(name, "the sign-in changed")
			}
		}
	}
}

// slowRevoke holds the first revocation until it is let go.
type slowRevoke struct {
	http.RoundTripper
	once         sync.Once
	hit, release chan struct{}
}

func (r *slowRevoke) RoundTrip(q *http.Request) (*http.Response, error) {
	if q.URL.Path == "/revoke" {
		first := false
		r.once.Do(func() { first = true })
		if first {
			close(r.hit)
			<-r.release
		}
	}
	return r.RoundTripper.RoundTrip(q)
}

func TestSignedOutWhileTheOldLeaveIsRevokedIsSignedOut(t *testing.T) {
	s := newService(t)
	c, _ := signedIn(t, s)
	r := &slowRevoke{RoundTripper: http.DefaultTransport, hit: make(chan struct{}), release: make(chan struct{})}
	c.http.Transport = r
	done := make(chan Status, 1)
	open := browser(t, s)
	go func() { done <- c.SignInToSync(context.Background(), open) }()
	<-r.hit
	if out := c.SignOut(context.Background()); out.State != SignedOut {
		t.Fatal(out.State)
	}
	close(r.release)
	if got := <-done; got.State != SignedOut || got.Account != "" || got.Sync {
		t.Fatal(got.State)
	}
}
