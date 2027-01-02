package store

import (
	"slices"
	"strings"

	"leek-desktop/internal/watch"
)

// Kept is what was deleted elsewhere and stays on this computer for what is
// held or watched of it. The account is not told of any of it.
type Kept struct {
	Codes []string `json:"codes,omitempty"`
	// Groups are the names of the groups that are here only for those codes.
	Groups []string `json:"groups,omitempty"`
}

// Watchlist is what d shares with an account.
func (d Data) Watchlist(kept Kept) watch.List {
	shared := func(codes []string) []string {
		return slices.DeleteFunc(slices.Clone(codes), func(c string) bool { return slices.Contains(kept.Codes, c) })
	}
	l := watch.List{Stocks: shared(d.Stocks), Sort: d.Sort}
	listed := slices.Clone(l.Stocks)
	// None is left out of groups that go by one name: Encode has to see them.
	alike := d.sameNames()
	for _, g := range d.FundGroups {
		codes := shared(g.Codes)
		if !alike && len(codes) == 0 && slices.Contains(kept.Groups, strings.TrimSpace(g.Name)) {
			continue
		}
		l.Groups = append(l.Groups, watch.Group{Name: g.Name, Codes: codes})
		listed = append(listed, codes...)
	}
	l.Top = slices.DeleteFunc(shared(d.Top), func(c string) bool { return !slices.Contains(listed, c) })
	return l
}

// Apply lists what l does in place of what d lists, all at once. l is one that
// watch.Decode or watch.Merge gave, merged with what d shares now.
//
// Apply goes by name and code, so it refuses, changing nothing, an l that Encode
// would not take, and lists of d in which a name or a code comes twice: one of
// the two would be lost.
//
// A code l no longer has anywhere stays where it was if it is held, has a rule
// or was kept before; any other is removed and returned. Holdings, rules,
// aliases and settings are as they were.
func (d *Data) Apply(l watch.List, kept Kept) (next Kept, removed []string, err error) {
	if _, err := watch.Encode(l); err != nil {
		return kept, nil, err
	}
	if err := d.distinct(); err != nil {
		return kept, nil, err
	}
	listed := slices.Clone(l.Stocks)
	for _, g := range l.Groups {
		listed = append(listed, g.Codes...)
	}
	old := d.Codes()
	stay := map[string]bool{}
	for _, c := range old {
		if slices.Contains(listed, c) {
			continue
		}
		if _, held := d.Holdings[c]; held || len(d.Alerts.Rules[c]) > 0 || slices.Contains(kept.Codes, c) {
			stay[c] = true
			next.Codes = append(next.Codes, c)
		} else {
			removed = append(removed, c)
		}
	}

	was := map[string]Group{}
	var names []string
	for _, g := range d.FundGroups {
		name := strings.TrimSpace(g.Name)
		was[name] = g
		names = append(names, name)
	}
	now := map[string]watch.Group{}
	var shared []string
	for _, g := range l.Groups {
		name := strings.TrimSpace(g.Name)
		now[name] = g
		shared = append(shared, name)
	}
	needed := func(name string) bool {
		return slices.ContainsFunc(was[name].Codes, func(c string) bool { return stay[c] })
	}
	groups := []Group{}
	for _, name := range putBack(names, shared, needed) {
		g, ok := now[name]
		if !ok {
			g.Name = was[name].Name
			next.Groups = append(next.Groups, name)
		}
		codes := putBack(was[name].Codes, g.Codes, func(c string) bool { return stay[c] })
		groups = append(groups, Group{Name: g.Name, Codes: codes})
	}

	has := func(c string) bool { return stay[c] }
	d.Stocks, d.Top = putBack(d.Stocks, l.Stocks, has), putBack(d.Top, l.Top, has)
	d.FundGroups, d.Sort = groups, l.Sort
	d.Panel = slices.DeleteFunc(slices.Clone(d.Panel), func(c string) bool { return slices.Contains(removed, c) })
	d.fixMenuBar()
	return next, removed, nil
}

// sameNames reports whether two groups differ by no more than spaces, if that.
func (d Data) sameNames() bool {
	var names []string
	for _, g := range d.FundGroups {
		names = append(names, strings.TrimSpace(g.Name))
	}
	return repeats(names)
}

// distinct reports what comes twice where it may only once.
func (d Data) distinct() error {
	if d.sameNames() {
		return ErrSameName
	}
	if repeats(d.Stocks) || repeats(d.Top) ||
		slices.ContainsFunc(d.FundGroups, func(g Group) bool { return repeats(g.Codes) }) {
		return ErrDuplicate
	}
	return nil
}

func repeats(s []string) bool {
	for i, v := range s {
		if slices.Contains(s[:i], v) {
			return true
		}
	}
	return false
}

// putBack is a copy of list with those of old that stay and that it lacks, each
// after the one it used to follow.
func putBack(old, list []string, stays func(string) bool) []string {
	out := append([]string{}, list...)
	at := 0
	for _, v := range old {
		if i := slices.Index(out, v); i >= 0 {
			at = i + 1
		} else if stays(v) {
			out = slices.Insert(out, at, v)
			at++
		}
	}
	return out
}

// Listed is k without what d no longer lists, as after the user deleted it.
func (k Kept) Listed(d Data) Kept {
	codes := d.Codes()
	return Kept{
		Codes: slices.DeleteFunc(slices.Clone(k.Codes), func(c string) bool { return !slices.Contains(codes, c) }),
		Groups: slices.DeleteFunc(slices.Clone(k.Groups), func(name string) bool {
			return !slices.ContainsFunc(d.FundGroups, func(g Group) bool { return strings.TrimSpace(g.Name) == name })
		}),
	}
}

// Untouched reports whether d is still what a new install starts with, so that
// an account's list may take its place. Data from before this was recorded is
// not, even where it lists the same.
func (d Data) Untouched() bool {
	if !d.Fresh || !d.listsDefaults() || len(d.Holdings) > 0 {
		return false
	}
	for _, rules := range d.Alerts.Rules {
		if len(rules) > 0 {
			return false
		}
	}
	return true
}

// listsDefaults reports whether what d shares is as a new install has it.
func (d Data) listsDefaults() bool {
	def := defaults()
	return slices.Equal(d.Stocks, def.Stocks) && len(d.Top) == 0 && d.Sort == def.Sort &&
		slices.EqualFunc(d.FundGroups, def.FundGroups, func(a, b Group) bool {
			return a.Name == b.Name && slices.Equal(a.Codes, b.Codes)
		})
}
