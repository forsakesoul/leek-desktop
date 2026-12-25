package look

import (
	"strings"
	"testing"

	"leek-desktop/internal/quote"
)

// The examples of the design, which also pin the words and their order.
func TestPickedAliases(t *testing.T) {
	for code, want := range map[string]string{
		"bj920047": "core/worker", "usr_aapl": "us/assets", "usr_nvda": "us/media",
		"110022": "batch/expire", "nf_IF0": "queue/flags", "hf_CL": "queue/render",
	} {
		// Unnamed shows the word the code starts at, which is the one picked
		// when nothing else has it.
		if got := Alias(code, ""); got != want {
			t.Errorf("%s unnamed: %q, want %q", code, got, want)
		}
		if got := Alias(code, PickAlias(code, nil)); got != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
	// Both start at import: the later one takes the next.
	aliases := map[string]string{"161725": PickAlias("161725", nil)}
	if a, b := aliases["161725"], PickAlias("005827", aliases); a != "import" || b != "purge" {
		t.Errorf("%q, %q", a, b)
	}
	// Another prefix does not count.
	if got := PickAlias("usr_aapl", map[string]string{"sh600519": "assets"}); got != "assets" {
		t.Errorf("under another prefix: %q", got)
	}
}

func TestAliasesStayApartWhenWordsRunOut(t *testing.T) {
	aliases := map[string]string{}
	seen := map[string]bool{}
	for i := range 2*len(jobs) + 1 {
		code := string(rune('A' + i)) // anything without a market is a fund
		name := PickAlias(code, aliases)
		if seen[name] {
			t.Fatalf("%q twice", name)
		}
		seen[name], aliases[code] = true, name
		if suffixed := strings.Contains(name, "-"); suffixed != (i >= len(jobs)) {
			t.Errorf("name %d is %q", i, name)
		}
	}
	for _, word := range append(append([]string{}, services...), jobs...) {
		if len(word) > 6 {
			t.Errorf("%q is too long for the panel", word)
		}
	}
}

func TestUniqueNumbersAnAbbreviation(t *testing.T) {
	aliases := map[string]string{"sh600000": "pfyh", "sz000001": "pfyh-2", "hk00005": "pfyh"}
	if got := Unique("sh600001", "PFYH", aliases); got != "pfyh-3" {
		t.Error(got)
	}
	if got := Unique("sh600000", "pfyh", aliases); got != "pfyh" {
		t.Errorf("its own: %q", got)
	}
}

// What was just typed has to be told apart, so a result keeps its code.
func TestASearchResultKeepsItsCode(t *testing.T) {
	for code, want := range map[string]string{"usr_aapl": "us/aapl", "nf_IF0": "queue/if0", "110022": "batch/110022", "sh600519": "core/600519"} {
		if got := (Look{true}).Found(quote.Match{Code: code}); got != want {
			t.Errorf("%s: %q", code, got)
		}
	}
}
