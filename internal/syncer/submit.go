package syncer

import (
	"errors"
	"slices"
	"time"

	"leek-desktop/internal/store"
	"leek-desktop/internal/watch"
)

// binding is all that a confirmation of a deletion was given for.
type binding struct {
	account, grant string
	gen            int
	etag, lists    string
	cloud, here    []string
}

func (b *binding) equal(o *binding) bool {
	return b.account == o.account && b.grant == o.grant && b.gen == o.gen && b.etag == o.etag &&
		b.lists == o.lists && slices.Equal(b.cloud, o.cloud) && slices.Equal(b.here, o.here)
}

func (e *Engine) binding(etag string, d store.Data, cloud, here []string) *binding {
	return &binding{e.account, e.grant, e.gen, etag, hash([]any{d.Lists(), d.Sort}), cloud, here}
}

// cleared is whether a deletion may be made: one approved only as it was
// approved, and otherwise only a small one. It asks where not.
func (e *Engine) cleared(b *binding, large bool) bool {
	switch {
	case len(b.cloud)+len(b.here) == 0:
		e.ok = nil
	case e.ok != nil && e.ok.equal(b):
	case e.ok != nil || large:
		e.ask, e.ok = b, nil
		return false
	}
	return true
}

func codes(l watch.List) []string {
	out := slices.Clone(l.Stocks)
	for _, g := range l.Groups {
		out = union(out, g.Codes)
	}
	return out
}

// much is whether losing lost, of had, with left remaining, is to be asked
// about.
func much(had, lost, left int) bool {
	return had > 0 && left == 0 || had >= 5 && lost*2 > had
}

func lacks(from, in []string) []string {
	out := slices.DeleteFunc(slices.Clone(from), func(c string) bool { return slices.Contains(in, c) })
	slices.Sort(out)
	return out
}

// submit takes the account's list in: body is remote as it is kept. It changes
// nothing of either side until all has been worked out and may be, and sends
// nothing: what here differs from the account afterwards is for Next to send.
func (e *Engine) submit(now time.Time, remote watch.List, body, etag, gen string) {
	if !e.check() {
		return
	}
	e.local, e.over = "", ""
	s := e.latest()
	d := e.host.Data().Clone()
	var base *watch.List
	if l, err := watch.Decode([]byte(s.Base)); err == nil {
		base = &l
	}
	// A new install's list gives way to the account's.
	var here watch.List
	if base != nil || !d.Untouched() {
		here = d.Watchlist(s.Kept)
	}
	if err := watch.Check(here); err != nil {
		e.unfit(err, nil, here)
		return
	}
	var merged watch.List
	switch {
	case s.Send == nil:
		merged = watch.Merge(base, here, remote)
	case etag == s.Send.Match:
		// Not yet, and it may still be. The same again, unless this run has not
		// cleared it and it would now delete much.
		sent, err := watch.Decode([]byte(s.Send.Body))
		if err != nil {
			return
		}
		had, left := codes(remote), codes(sent)
		if s.Send.Body != e.sent && much(len(had), len(lacks(had, left)), len(left)) {
			s.leave(Confirm, Uncertain)
			e.stop()
			e.must(s)
			return
		}
		e.resend = true
		return
	default:
		// Others have written since. Only where it does not matter whether
		// ours was taken first is that gone on with.
		sent, err := watch.Decode([]byte(s.Send.Body))
		if err != nil {
			return
		}
		merged = watch.Merge(base, here, remote)
		other := watch.Merge(&sent, here, remote)
		a, errA := watch.Encode(merged)
		o, errB := watch.Encode(other)
		if err := errors.Join(errA, errB); err != nil {
			e.unfit(err, &remote, here)
			return
		}
		if string(a) != string(o) {
			s.leave(Confirm, Uncertain)
			e.stop()
			e.must(s)
			return
		}
	}
	// How much a list holds is asked of the result alone.
	together, err := watch.Encode(merged)
	if err != nil {
		e.unfit(err, &remote, here)
		return
	}
	after := d.Clone()
	kept, removed, err := after.Apply(merged, s.Kept)
	if err != nil {
		e.unfit(err, &remote, here)
		return
	}
	had, left := codes(remote), codes(merged)
	lost := lacks(had, left)
	slices.Sort(removed)
	large := much(len(had), len(lost), len(left)) ||
		(base != nil || !d.Untouched()) && much(len(d.Codes()), len(removed), len(after.Codes()))
	if !e.cleared(e.binding(etag, d, lost, removed), large) {
		return
	}
	if !e.host.Ready() {
		e.readAt = now.Add(shortest)
		return
	}

	next := s.clone()
	next.Send = nil
	next.commit(body, etag, gen, kept)
	aligned := string(together) == body
	if aligned {
		next.Aligned = now
	}
	if before, want := fingerprint(d), fingerprint(after); before != want {
		meant := s.clone()
		meant.Apply = &applying{Remote: body, ETag: etag, Generation: gen, Kept: kept, Before: before, After: want}
		if !e.write(meant) {
			e.trouble = NotSaved
			return
		}
		d = after // what is listed once replaced
		e.applying = true
		got := e.host.Replace(func(p *store.Data) { p.Apply(merged, s.Kept) })
		e.applying = false
		if got != Replaced {
			e.must(s)
			e.readAt = now.Add(shortest)
			return
		}
	}
	// What was approved is now done here: what is left of it is the account's.
	if e.ok != nil && len(lost) > 0 {
		e.ok = e.binding(etag, d, lost, nil)
	} else {
		e.ok = nil
	}
	e.trouble, e.dirtyAt, e.stalls = "", time.Time{}, 0
	if aligned {
		e.fails[e.account], e.reread = 0, 0
	}
	e.must(next)
	e.recheck()
}
