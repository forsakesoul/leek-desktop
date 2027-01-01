package look

import (
	"testing"

	"leek-desktop/internal/account"
)

func TestTheAccountSaysNothingVeiled(t *testing.T) {
	l, plain := Look{Veiled: true}, Look{}
	words := func(l Look) []string {
		said := []string{
			l.AccountHeading(), l.AccountNote(), l.SignIn(), l.SignOut(), l.CancelSignIn(), l.RetryAccount(),
			l.AccountReturned(), l.AccountReading(), l.AccountWaiting(),
		}
		for s := account.SignedOut; s <= account.Uncleared; s++ {
			said = append(said, l.AccountState(s))
		}
		for f := account.Unreachable; f <= account.Unconfirmed; f++ {
			said = append(said, l.AccountFailure(f))
		}
		return said
	}
	for i, text := range words(l) {
		if text != "" {
			t.Errorf("veiled says %q", text)
		}
		if words(plain)[i] == "" {
			t.Error("nothing to say", i)
		}
	}
}
