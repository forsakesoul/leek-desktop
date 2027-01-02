package account

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestAGrantIsOneSignInFromItsMakingToItsEnd(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	first := c.Load().Grant
	if len(first) < 22 || held(t, c, m).Grant != first {
		t.Fatal("none made, or not stored with the token")
	}
	later(c, s, renewEvery)
	if got := c.Renew(context.Background()); got.Grant != first || held(t, c, m).RefreshToken != "refresh-2" || held(t, c, m).Grant != first {
		t.Fatal("changed by a renewal")
	}
	// Another run of the app, with the same store.
	again, err := New(s.URL, m, http.DefaultTransport, testPages)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Load(); got.Grant != first {
		t.Fatal("not the same after a restart")
	}
	if got := again.SignOut(context.Background()); got.Grant != "" || again.Load().Grant != "" || len(m.held) != 0 {
		t.Fatal("outlived the sign-in")
	}
	// The same account, signed in once more, and once over what is there.
	second := again.SignIn(context.Background(), browser(t, s))
	third := again.SignIn(context.Background(), browser(t, s))
	if second.Account == "" || second.Grant == "" || second.Grant == first || third.Grant == second.Grant || third.Grant == first {
		t.Fatal("a grant given twice")
	}
}

func TestASignInStoredWithoutAGrantGoesOnWithoutOne(t *testing.T) {
	s := newService(t)
	c, m := signedIn(t, s)
	r := held(t, c, m)
	r.Grant = ""
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	m.held[c.key] = b
	if got := c.Load(); got.State != SignedIn || got.Grant != "" {
		t.Fatal(got.State)
	}
	later(c, s, renewEvery)
	if got := c.Renew(context.Background()); got.State != SignedIn || got.Grant != "" || held(t, c, m).RefreshToken != "refresh-2" {
		t.Fatal(got.State)
	}
}
