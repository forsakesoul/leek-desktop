package syncer

import (
	"net/http"
	"time"

	"leek-desktop/internal/watch"
)

// asked is whether a preview or a check asked for is still under way.
func (e *Engine) asked() bool {
	j := e.flying
	return e.want != jobNone ||
		j != nil && j.gen == e.gen && !j.withdrawn && (j.kind == jobPreview || j.kind == jobVerify)
}

// outdate withdraws a preview: it holds only while it is the last thing asked
// of the account, and what is asked next may find another.
func (e *Engine) outdate() { e.preview, e.take, e.takeFailed = nil, false, nil }

// Withdraw gives up what Preview or Fetch asked for: nothing of it is shown or
// taken. A request already out is left to come back, as it may be renewing the
// sign-in.
func (e *Engine) Withdraw() {
	if e.want == jobPreview {
		e.want = jobNone
	}
	if j := e.flying; j != nil && j.kind == jobPreview {
		j.withdrawn = true
	}
	e.outdate()
}

// look queues a request the user has asked for.
func (e *Engine) look(kind jobKind) error {
	if e.account == "" || e.bad != "" && e.bad != Damaged || e.asked() || e.del != nil {
		return ErrNotNow
	}
	e.want, e.op = kind, ""
	e.outdate()
	return nil
}

// Preview asks what turning the sync on would do. Status has it once read.
func (e *Engine) Preview() error {
	e.check() // an On that no longer holds is not one
	if e.bad == "" && e.mine().Mode == On {
		return ErrNotNow
	}
	return e.look(jobPreview)
}

// Fetch is Preview for a user who asked for the account's list: where nothing
// here could be lost it is taken without asking again.
func (e *Engine) Fetch() error {
	if err := e.Preview(); err != nil {
		return err
	}
	e.take = true
	return nil
}

func (e *Engine) previewed(now time.Time, cloud CloudState, remote watch.List, body, etag, gen string) {
	d := e.host.Data()
	s := e.mine()
	here := d.Watchlist(s.Kept)
	empty := len(codes(here)) == 0 && len(here.Groups) == 0 && len(here.Top) == 0 && here.Sort == ""
	p := &preview{Preview: Preview{Cloud: cloud, Here: len(codes(here))}, body: body, etag: etag, generation: gen}
	if cloud == Never {
		p.etag, p.generation = "", ""
	}
	merged := here
	if cloud == Present {
		p.list, p.There = &remote, len(codes(remote))
		if d.Untouched() {
			merged = watch.List{}
		}
		merged = watch.Merge(nil, merged, remote)
	}
	p.AfterTogether = len(codes(merged))
	e.preview = p
	take := e.take
	e.take = false
	if take && cloud == Present && (len(remote.Stocks) > 0 || len(remote.Groups) > 0) && (d.Untouched() || empty) {
		// A failure leaves the preview, to be confirmed by hand.
		e.takeFailed = e.Enable(false, now)
	}
}

// Enable turns the sync on by the preview shown. remake is the user's yes to
// making a deleted list again.
func (e *Engine) Enable(remake bool, now time.Time) error {
	e.takeFailed = nil
	p := e.preview
	switch {
	case p == nil || e.account == "" || p.Cloud == Gone && !remake || e.asked() || e.host.Broken() ||
		e.del != nil && e.del.Stage == DeleteSent:
		return ErrNotNow
	case e.grant == "":
		return ErrSignInAgain
	}
	// The data first. Should the state then not be written, the Link an earlier
	// state names is gone, and it stays gone.
	link := newLink()
	if e.setLink(link) != nil {
		return ErrNotSaved
	}
	next := e.mine()
	if e.bad == Damaged {
		next = state{Version: version}
	}
	next.leave(On, NoReason)
	next.Account, next.Grant, next.Link = e.account, e.grant, link
	// What was seen goes down with the consent to it.
	next.Start = &start{p.Cloud, p.etag, p.generation}
	if !e.write(next) {
		return ErrNotSaved
	}
	e.bad, e.op = "", ""
	e.turned()
	delete(e.rejected, e.account)
	e.readAt = now.Add(every)
	if p.Cloud == Present {
		e.submit(now, *p.list, p.body, p.etag, p.generation)
		e.stalled(now)
	}
	return nil
}

// Decline is the user's no to the offer.
func (e *Engine) Decline() error {
	_, err := e.leaveFor(Declined)
	return err
}

// Disable turns the sync off. underway is that something already sent may
// still be done.
func (e *Engine) Disable() (underway bool, err error) { return e.leaveFor(Off) }

// leaveFor turns the sync off for good as soon as either the state says so or
// the data has lost its Link. With neither, nothing is done from now on, and the
// error says that a restart may find it on.
func (e *Engine) leaveFor(mode Mode) (underway bool, err error) {
	s := e.mine()
	if e.account == "" || e.bad != "" || s.Why == Deleting {
		return false, ErrNotNow
	}
	underway = s.Send != nil || e.flying != nil && e.flying.req.Method != http.MethodGet
	s.leave(mode, NoReason)
	s.Account = e.account
	e.turned()
	e.op = ""
	if !e.must(s) && !e.unlink() {
		return underway, ErrNotSaved
	}
	return underway, nil
}

// Approve lets the deletion asked about be made: it is read again, and asked
// about again if anything it was asked for has changed.
func (e *Engine) Approve(now time.Time) error {
	if e.ask == nil {
		return ErrNotNow
	}
	e.ok, e.ask = e.ask, nil
	e.readAt = now
	return nil
}

// Refuse turns the sync off instead.
func (e *Engine) Refuse() error {
	if e.ask == nil {
		return ErrNotNow
	}
	_, err := e.leaveFor(Off)
	return err
}

// AskDelete reads what deleting the account's list would delete. From now until
// Delete, CancelDelete or the end of what was shown, the sync only finishes what
// it has on the way.
func (e *Engine) AskDelete() error {
	if e.account == "" || e.bad != "" || e.asked() || e.latest().Why == Deleting ||
		e.del != nil && e.del.Stage != DeleteShown {
		return ErrNotNow
	}
	e.del, e.op = &intent{DeleteAsk: DeleteAsk{Stage: DeleteQueued}}, ""
	e.outdate()
	e.unask()
	if j := e.flying; j != nil && (j.kind == jobRead || j.kind == jobSend) {
		j.overtaken = true
	}
	return nil
}

// CancelDelete calls off a deletion not yet confirmed; it is to be called when
// the view of it is closed, however it is.
func (e *Engine) CancelDelete() {
	if e.del != nil && e.del.Stage != DeleteSent {
		e.op = ""
		e.endDelete()
	}
}

// endDelete forgets the deletion. The sync starts over from a read.
func (e *Engine) endDelete() {
	if e.del == nil {
		return
	}
	e.del, e.readAt = nil, time.Time{}
	e.unask()
}

// expire withdraws what was shown once its time is up.
func (e *Engine) expire(now time.Time) {
	if d := e.del; d != nil && d.Stage == DeleteShown && !now.Before(d.until) {
		e.endDelete()
	}
}

// halt stops the consent j was made under, if it still stands, for an answer
// that forbids going on with it: whatever else has become of the request or of
// the sign-in, that much holds. It takes the pending upload with it.
func (e *Engine) halt(j *Job, r Result) bool {
	s := e.latest()
	why := Unpermitted
	switch {
	case j.kind != jobRead && j.kind != jobSend && j.kind != jobLook:
		return false
	case r.res.Status == http.StatusForbidden:
	// A list never stored is no loss to a consent that saw none.
	case r.res.Status == http.StatusNotFound &&
		(j.kind == jobSend || j.kind == jobRead && (s.Start == nil || s.Start.Cloud != Never)):
		why = Missing
	default:
		return false
	}
	if e.bad != "" || s.Mode != On || s.Account != j.account || s.Grant != j.grant || s.Link != j.link {
		return false
	}
	e.stopFor(why)
	e.endDelete()
	return true
}

// stopFor has the user look.
func (e *Engine) stopFor(why Why) {
	s := e.latest()
	grant := s.Grant
	s.leave(Confirm, why)
	// Which sign-in was refused, so that another is not taken for it.
	if why == Unpermitted {
		s.Grant = grant
	}
	e.stop()
	e.must(s)
}

// looked shows what there is to delete. It takes nothing in and settles
// nothing: that is for the sync's own read once this is over.
func (e *Engine) looked(cloud CloudState, remote watch.List, etag string, now time.Time) {
	s := e.mine()
	switch {
	// What was sent or being taken in may yet change what is there.
	case cloud != Present && (s.Send != nil || s.Apply != nil):
		e.endDelete()
		e.op = Uncertain
		return
	case cloud == Gone:
		e.gone()
	case cloud == Never && s.Mode == On && (s.Start == nil || s.Start.Cloud != Never):
		e.stopFor(Missing)
	default:
		e.del.Stage, e.del.Cloud, e.del.etag, e.del.until = DeleteShown, cloud, etag, now.Round(0).Add(asking)
		if cloud == Present {
			e.del.Codes = len(codes(remote))
		}
		return
	}
	e.endDelete()
}

// Delete deletes the list AskDelete showed, and turns the sync off.
func (e *Engine) Delete(now time.Time) error {
	e.expire(now)
	if e.del == nil || e.del.Stage != DeleteShown || e.del.Cloud != Present || e.account == "" {
		return ErrNotNow
	}
	next := e.mine()
	next.leave(Off, Deleting)
	next.Account = e.account
	if !e.write(next) {
		return ErrNotSaved
	}
	// Not through turned, which would take this for one to be given up.
	e.stop()
	e.gen++
	e.preview, e.op = nil, ""
	e.del.Stage, e.del.job = DeleteSent, nil
	return nil
}

func (e *Engine) deleteDone(r Result, now time.Time) {
	s := e.latest()
	if s.Why != Deleting {
		return
	}
	status := r.res.Status
	switch {
	case r.err == nil && status == http.StatusNoContent && named(r.res):
		e.gone()
	case r.err == nil && status == http.StatusPreconditionFailed:
		// Not deleted. It is read again, and asked again.
		s.Why = NoReason
		e.must(s)
		e.del = &intent{DeleteAsk: DeleteAsk{Stage: DeleteQueued}}
		return
	case status == http.StatusForbidden:
		s.leave(Confirm, Unpermitted)
		s.Grant = e.grant
		e.must(s)
		e.op = Unpermitted
	case status == http.StatusNotFound:
		// Never stored, or the service is off: there is nothing to ask after.
		s.Why, e.op = Missing, Missing
		e.must(s)
	case notDone(r):
		// Not deleted, and it may be asked for again.
		s.Why = NoReason
		e.must(s)
		if e.op == "" {
			e.op = Rejected
		}
	default:
		s.Why, e.op = Unsure, Failed
		e.must(s)
	}
	e.endDelete()
}

// Verify asks whether a deletion of unknown outcome was made.
func (e *Engine) Verify() error {
	if e.mine().Why != Unsure {
		return ErrNotNow
	}
	return e.look(jobVerify)
}
