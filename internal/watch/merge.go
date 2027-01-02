package watch

import "slices"

// Merge puts together what this computer has and what the account has, from
// base, the list both had when they last agreed. A nil base is never having
// agreed: nothing is deleted then. An empty one is agreeing on nothing.
//
// The three must be lists Encode takes, how much they hold aside; so is the
// result, which may be over what is kept. None of them is changed.
func Merge(base *List, local, remote List) List {
	var b List
	if base != nil {
		b = *base
	}
	// A stock is its code, a fund its group and code: what either side added
	// stays, what one took away goes.
	member := func(code string, was, here, there bool) bool {
		if here == there {
			return here
		}
		if !was {
			return true
		}
		keeper, other := local, remote
		if there {
			keeper, other = remote, local
		}
		// Pinned meanwhile by one while the other dropped it altogether: the
		// newer wish is to have it.
		return slices.Contains(keeper.Top, code) && !slices.Contains(b.Top, code) && !other.has(code)
	}

	var out List
	stays := map[string]bool{}
	for _, c := range slices.Concat(local.Stocks, remote.Stocks) {
		stays[c] = member(c, slices.Contains(b.Stocks, c),
			slices.Contains(local.Stocks, c), slices.Contains(remote.Stocks, c))
	}
	out.Stocks = order(b.Stocks, local.Stocks, remote.Stocks, stays)
	listed := slices.Clone(out.Stocks)

	names := map[string]bool{}
	merged := map[string]Group{}
	for _, g := range slices.Concat(remote.Groups, local.Groups) {
		name := key(g.Name)
		if _, done := merged[name]; done {
			continue
		}
		was, wasNamed := b.group(name)
		here, hereNamed := local.group(name)
		there, thereNamed := remote.group(name)
		stays := map[string]bool{}
		for _, c := range slices.Concat(here.Codes, there.Codes) {
			stays[c] = member(c, slices.Contains(was.Codes, c),
				slices.Contains(here.Codes, c), slices.Contains(there.Codes, c))
		}
		codes := order(was.Codes, here.Codes, there.Codes, stays)
		merged[name] = Group{g.Name, codes}
		// A group with a member left stays, whoever removed it.
		names[name] = len(codes) > 0 || hereNamed && thereNamed || hereNamed != thereNamed && !wasNamed
		if names[name] {
			listed = append(listed, codes...)
		}
	}
	out.Groups = []Group{}
	for _, name := range order(b.names(), local.names(), remote.names(), names) {
		out.Groups = append(out.Groups, merged[name])
	}

	pinned := map[string]bool{}
	for _, c := range slices.Concat(local.Top, remote.Top) {
		was, here, there := slices.Contains(b.Top, c), slices.Contains(local.Top, c), slices.Contains(remote.Top, c)
		pinned[c] = (here && there || !was) && slices.Contains(listed, c)
	}
	out.Top = order(b.Top, local.Top, remote.Top, pinned)

	// The account's, unless only this computer has changed it.
	out.Sort = remote.Sort
	if base != nil && remote.Sort == b.Sort {
		out.Sort = local.Sort
	}
	return out
}

// order lists those that stay in the account's order, or in this computer's if
// it alone moved any: only what all three have tells, so that an insertion is
// no move. What the leading side lacks follows in the other's order.
func order(base, local, remote []string, stays map[string]bool) []string {
	common := func(side []string) []string {
		var out []string
		for _, v := range side {
			if slices.Contains(base, v) && slices.Contains(local, v) && slices.Contains(remote, v) {
				out = append(out, v)
			}
		}
		return out
	}
	first, second := remote, local
	if was := common(base); !slices.Equal(common(local), was) && slices.Equal(common(remote), was) {
		first, second = local, remote
	}
	out := []string{}
	for _, v := range slices.Concat(first, second) {
		if stays[v] && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (l List) has(code string) bool {
	return slices.Contains(l.Stocks, code) ||
		slices.ContainsFunc(l.Groups, func(g Group) bool { return slices.Contains(g.Codes, code) })
}

func (l List) group(name string) (Group, bool) {
	i := slices.IndexFunc(l.Groups, func(g Group) bool { return key(g.Name) == name })
	if i < 0 {
		return Group{}, false
	}
	return l.Groups[i], true
}

func (l List) names() []string {
	out := make([]string, len(l.Groups))
	for i, g := range l.Groups {
		out[i] = key(g.Name)
	}
	return out
}
