package watch

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func encoded(t *testing.T, l List) string {
	t.Helper()
	b, err := Encode(l)
	if err != nil {
		t.Fatalf("%+v: %v", l, err)
	}
	return string(b)
}

const empty = `{"version":1,"stocks":[],"top":[],"groups":[],"sort":""}`

func TestRoundTrip(t *testing.T) {
	if got := encoded(t, List{}); got != empty {
		t.Errorf("empty is %s", got)
	}
	l := List{
		Stocks: []string{"sh600519", "cc_btc"}, Top: []string{"110022"}, Sort: "hand",
		// One fund in two groups.
		Groups: []Group{{"<甲>&", []string{"110022"}}, {"乙", []string{"110022"}}, {"空", nil}},
	}
	b := encoded(t, l)
	if want := `{"version":1,"stocks":["sh600519","cc_btc"],"top":["110022"],"groups":[{"name":"<甲>&","codes":["110022"]},{"name":"乙","codes":["110022"]},{"name":"空","codes":[]}],"sort":"hand"}`; b != want {
		t.Errorf("got %s", b)
	}
	got, err := Decode([]byte(b))
	if err != nil || encoded(t, got) != b {
		t.Errorf("%v %+v", err, got)
	}
	// Order of keys and space between them are no matter.
	if _, err := Decode([]byte(" {\"sort\":\"\",\"groups\":[], \"top\":[],\"stocks\":[],\"version\":1}\n")); err != nil {
		t.Error(err)
	}
}

func TestDecodeRefuses(t *testing.T) {
	with := func(old, new string) string { return strings.Replace(empty, old, new, 1) }
	for name, c := range map[string]struct {
		in   string
		want error
	}{
		"nothing":           {"", ErrInvalid},
		"not an object":     {"[]", ErrInvalid},
		"null":              {"null", ErrInvalid},
		"a key short":       {with(`,"sort":""`, ""), ErrInvalid},
		"a key more":        {with(`"sort":""`, `"sort":"","holdings":{}`), ErrInvalid},
		"another for one":   {with(`"sort"`, `"order"`), ErrInvalid},
		"a key twice":       {with(`"sort":""`, `"sort":"","sort":""`), ErrInvalid},
		"version twice":     {with(`"version":1`, `"version":2,"version":1`), ErrInvalid},
		"another case":      {with(`"stocks"`, `"Stocks"`), ErrInvalid},
		"null list":         {with(`"stocks":[]`, `"stocks":null`), ErrInvalid},
		"null code":         {with(`"stocks":[]`, `"stocks":[null]`), ErrInvalid},
		"null sort":         {with(`"sort":""`, `"sort":null`), ErrInvalid},
		"a number for code": {with(`"stocks":[]`, `"stocks":[1]`), ErrInvalid},
		"two documents":     {empty + empty, ErrInvalid},
		"more after":        {empty + "x", ErrInvalid},
		"bad UTF-8":         {with(`"groups":[]`, "\"groups\":[{\"name\":\"\xff\",\"codes\":[]}]"), ErrInvalid},
		"version as text":   {with(`"version":1`, `"version":"1"`), ErrInvalid},
		"version zero":      {with(`"version":1`, `"version":0`), ErrInvalid},
		"version fraction":  {with(`"version":1`, `"version":1.5`), ErrInvalid},
		"newer":             {with(`"version":1`, `"version":2`), ErrNewer},
		"newer, other keys": {`{"version":3,"lists":{}}`, ErrNewer},
		"group key case":    {with(`"groups":[]`, `"groups":[{"Name":"甲","codes":[]}]`), ErrInvalid},
		"group key more":    {with(`"groups":[]`, `"groups":[{"name":"甲","codes":[],"x":1}]`), ErrInvalid},
		"group key twice":   {with(`"groups":[]`, `"groups":[{"name":"甲","name":"乙","codes":[]}]`), ErrInvalid},
		"group null codes":  {with(`"groups":[]`, `"groups":[{"name":"甲","codes":null}]`), ErrInvalid},
		"fund among stocks": {with(`"stocks":[]`, `"stocks":["110022"]`), ErrInvalid},
		"stock in a group":  {with(`"groups":[]`, `"groups":[{"name":"甲","codes":["sh600519"]}]`), ErrInvalid},
		"unknown code":      {with(`"stocks":[]`, `"stocks":["xx1"]`), ErrInvalid},
		"stock twice":       {with(`"stocks":[]`, `"stocks":["hk00700","hk00700"]`), ErrInvalid},
		"fund twice":        {with(`"groups":[]`, `"groups":[{"name":"甲","codes":["110022","110022"]}]`), ErrInvalid},
		"blank group":       {with(`"groups":[]`, `"groups":[{"name":"  ","codes":[]}]`), ErrInvalid},
		"group twice":       {with(`"groups":[]`, `"groups":[{"name":"甲","codes":[]},{"name":" 甲","codes":[]}]`), ErrInvalid},
		"top not listed":    {with(`"top":[]`, `"top":["sh600519"]`), ErrInvalid},
		"top twice":         {`{"version":1,"stocks":["hk00700"],"top":["hk00700","hk00700"],"groups":[],"sort":""}`, ErrInvalid},
		"sort":              {with(`"sort":""`, `"sort":"high"`), ErrInvalid},
		"over the limit":    {empty + strings.Repeat(" ", Limit), ErrTooBig},
	} {
		if _, err := Decode([]byte(c.in)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestEncodeRefusesRatherThanLeaveOut(t *testing.T) {
	for name, l := range map[string]List{
		"code":  {Stocks: []string{"sh600519", "nope"}},
		"group": {Groups: []Group{{Name: "\xff"}}},
		"top":   {Top: []string{"sh600519"}},
	} {
		if b, err := Encode(l); !errors.Is(err, ErrInvalid) || b != nil {
			t.Errorf("%s: %s %v", name, b, err)
		}
	}
	// One code long enough to fill the limit: the last byte is let through.
	l := List{Stocks: []string{"usr_a"}}
	short := len(encoded(t, l))
	l.Stocks[0] += strings.Repeat("a", Limit-short)
	if n := len(encoded(t, l)); n != Limit {
		t.Fatal(n)
	}
	l.Stocks[0] += "a"
	if _, err := Encode(l); !errors.Is(err, ErrTooBig) {
		t.Error(err)
	}
}

func TestCapacity(t *testing.T) {
	stocks := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("sh%06d", i)
		}
		return out
	}
	groups := func(n int) []Group {
		out := make([]Group, n)
		for i := range out {
			out[i] = Group{Name: fmt.Sprint(i)}
		}
		return out
	}
	fund := []string{"000001"}
	named := func(name string) List { return List{Groups: []Group{{Name: name}}} }
	for name, c := range map[string]struct {
		list List
		want error
	}{
		"codes at the line": {List{Stocks: stocks(MaxCodes)}, nil},
		"one code over":     {List{Stocks: stocks(MaxCodes + 1)}, ErrTooMany},
		// A fund in two groups counts twice, and a pinned code not at all.
		"a fund twice at the line": {List{Stocks: stocks(MaxCodes - 2), Top: stocks(2),
			Groups: []Group{{"a", fund}, {"b", fund}}}, nil},
		"a fund twice over": {List{Stocks: stocks(MaxCodes - 1),
			Groups: []Group{{"a", fund}, {"b", fund}}}, ErrTooMany},
		"groups at the line":  {List{Groups: groups(MaxGroups)}, nil},
		"one group over":      {List{Groups: groups(MaxGroups + 1)}, ErrTooManyGroups},
		"Chinese at":          {named(strings.Repeat("长", MaxName)), nil},
		"Chinese over":        {named(strings.Repeat("长", MaxName+1)), ErrNameTooLong},
		"emoji at":            {named(strings.Repeat("📈", MaxName)), nil},
		"emoji over":          {named(strings.Repeat("📈", MaxName+1)), ErrNameTooLong},
		"space around, at":    {named(" \u3000" + strings.Repeat("a", MaxName) + "\u00a0 "), nil},
		"space around, over":  {named(" " + strings.Repeat("a", MaxName+1) + " "), ErrNameTooLong},
		"a control":           {named("a\tb"), ErrInvalid},
		"a control at an end": {named("a\n"), ErrInvalid},
		// What is not a list is said to be that, whatever its size.
		"not valid and over": {List{Stocks: append(stocks(MaxCodes+1), "nope")}, ErrInvalid},
	} {
		b, err := Encode(c.list)
		if !errors.Is(err, c.want) || (b == nil) != (c.want != nil) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if c.want == ErrInvalid {
			continue
		}
		// What is over is still read, and written as it was read.
		if b, err = Canonical(c.list); err != nil {
			t.Fatal(name, err)
		}
		if _, err := Decode(b); err != nil {
			t.Error(name, err)
		}
	}
}

// of makes a list from "a b c | 甲:1 2; 乙:3 | top | sort", a to z being
// stocks and digits funds.
func of(text string) List {
	stock := func(s string) string { return fmt.Sprintf("sh%06d", s[0]) }
	code := func(s string) string {
		if s[0] >= '0' && s[0] <= '9' {
			return "00000" + s
		}
		return stock(s)
	}
	codes := func(s string) []string {
		out := []string{}
		for _, f := range strings.Fields(s) {
			out = append(out, code(f))
		}
		return out
	}
	part := strings.Split(text+"|||", "|")
	l := List{Stocks: codes(part[0]), Top: codes(part[2]), Groups: []Group{}, Sort: strings.TrimSpace(part[3])}
	for _, g := range strings.Split(part[1], ";") {
		if name, members, ok := strings.Cut(g, ":"); ok {
			l.Groups = append(l.Groups, Group{strings.TrimSpace(name), codes(members)})
		}
	}
	return l
}

func TestMerge(t *testing.T) {
	const none = "-"
	for _, c := range []struct{ name, base, local, remote, want string }{
		{"each adds", "a", "a b", "a c", "a c b"},
		{"each removes", "a b c", "b c", "a b", "b"},
		{"both remove", "a b", "b", "b", "b"},
		{"group removed, a fund added there", "|甲:1", "|", "|甲:1 2", "|甲:2"},
		{"group removed", "|甲:1; 乙:2", "|乙:2", "|甲:1; 乙:2", "|乙:2"},
		{"empty group removed", "|甲:", "|", "|甲:", "|"},
		{"empty group added", "|", "|甲:", "|", "|甲:"},
		{"last fund removed, group kept", "|甲:1", "|甲:", "|甲:1", "|甲:"},
		{"moved between groups", "|甲:1; 乙:", "|甲:; 乙:1", "|甲:1; 乙:", "|甲:; 乙:1"},
		{"renamed", "|甲:1", "|丙:1", "|甲:1 2", "|甲:2; 丙:1"},
		{"renamed two ways", "|甲:1", "|乙:1", "|丙:1", "|丙:1; 乙:1"},
		{"pinned while removed", "a b", "a b||b", "a", "a b||b"},
		{"pinned by remote while removed", "a b", "a", "a b||b", "a b||b"},
		{"pinned before and removed", "a b||b", "a b||b", "a", "a"},
		{"pinned but still listed elsewhere", "|甲:1; 乙:1", "|甲:1; 乙:1|1", "|甲:; 乙:1", "|甲:; 乙:1|1"},
		{"moved along while removed", "a b c", "c a b", "a b", "a b"},
		{"unpinned", "a||a", "a", "a||a", "a"},
		{"pins of both", "a b", "a b||a", "a b||b", "a b||b a"},
		{"this one reorders", "a b c", "c b a", "a b c d", "c b a d"},
		{"the other reorders", "a b c", "a b c d", "c b a", "c b a d"},
		{"both reorder", "a b c", "b a c", "c b a", "c b a"},
		{"insertion is no move", "a b", "b a", "x a b", "b a x"},
		{"group order", "|甲:; 乙:", "|乙:; 甲:", "|甲:; 乙:", "|乙:; 甲:"},
		{"fund order", "|甲:1 2", "|甲:2 1", "|甲:1 2 3", "|甲:2 1 3"},
		{"pin order", "a b||a b", "a b||b a", "a b||a b", "a b||b a"},
		{"sort here", "", "|||low", "", "|||low"},
		{"sort there", "", "", "|||hand", "|||hand"},
		{"sort both", "", "|||low", "|||hand", "|||hand"},
		{"sort back", "|||low", "|||low", "", ""},
		{"empty base deletes nothing", "", "a|甲:1||low", "b|甲:2", "b a|甲:2 1||low"},
		{"no base", none, "a b|甲:1|a|low", "c b|乙:2; 甲:3|c", "c b a|乙:2; 甲:3 1|c a"},
		{"no base, sort of the account", none, "|||low", "", ""},
	} {
		var base *List
		if c.base != none {
			l := of(c.base)
			base = &l
		}
		local, remote := of(c.local), of(c.remote)
		before := encoded(t, local) + encoded(t, remote)
		got := encoded(t, Merge(base, local, remote))
		if want := encoded(t, of(c.want)); got != want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, want)
		}
		if encoded(t, local)+encoded(t, remote) != before || base != nil && encoded(t, *base) != encoded(t, of(c.base)) {
			t.Errorf("%s: an argument changed", c.name)
		}
	}
}

// random is a valid list from a few codes and names, so that two overlap.
func random(r *rand.Rand) List {
	some := func(from []string) []string {
		out := []string{}
		for _, i := range r.Perm(len(from)) {
			if r.IntN(2) == 0 {
				out = append(out, from[i])
			}
		}
		return out
	}
	l := List{
		Stocks: some([]string{"sh600000", "sh600001", "sh600002", "sh600003", "hk00700"}),
		Groups: []Group{}, Top: []string{}, Sort: []string{"", "low", "hand"}[r.IntN(3)],
	}
	listed := slices.Clone(l.Stocks)
	for _, name := range some([]string{"甲", "乙", "丙"}) {
		codes := some([]string{"000001", "000002", "000003"})
		l.Groups = append(l.Groups, Group{name, codes})
		listed = append(listed, codes...)
	}
	slices.Sort(listed)
	l.Top = some(slices.Compact(listed))
	return l
}

// members are the stocks by code and the funds by group and code.
func members(l List) []string {
	out := slices.Clone(l.Stocks)
	for _, g := range l.Groups {
		for _, c := range g.Codes {
			out = append(out, g.Name+"/"+c)
		}
	}
	return out
}

func TestMergeAtRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 20000 {
		base, local, remote := random(r), random(r), random(r)
		if x := encoded(t, Merge(&base, base, base)); x != encoded(t, base) || encoded(t, Merge(nil, base, base)) != x {
			t.Fatalf("%d: not itself: %s from %s", i, x, encoded(t, base))
		}
		inputs := encoded(t, base) + "\n" + encoded(t, local) + "\n" + encoded(t, remote)
		for _, b := range []*List{nil, &base} {
			got := Merge(b, local, remote)
			out := encoded(t, got) // which also checks it
			if again := encoded(t, Merge(b, local, remote)); again != out {
				t.Fatalf("%d: %s then %s", i, out, again)
			}
			has := members(got)
			for _, m := range slices.Concat(members(local), members(remote)) {
				here, there := slices.Contains(members(local), m), slices.Contains(members(remote), m)
				deleted := b != nil && slices.Contains(members(base), m) && !(here && there)
				if !deleted && !slices.Contains(has, m) {
					t.Fatalf("%d (base %v): lost %s\n%s\n%s", i, b != nil, m, inputs, out)
				}
			}
			for _, m := range has {
				if !slices.Contains(members(local), m) && !slices.Contains(members(remote), m) {
					t.Fatalf("%d: %s from nowhere\n%s\n%s", i, m, inputs, out)
				}
			}
		}
	}
}
