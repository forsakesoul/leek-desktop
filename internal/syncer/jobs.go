package syncer

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/watch"
)

// path is where the account keeps the list.
const path = "/oidc/sync/watchlist"

// Doer makes a request as the signed-in account; an account.Client is one.
type Doer interface {
	Do(ctx context.Context, account string, turn uint64, req account.Request) (account.Response, account.Status, error)
}

type jobKind int

const (
	jobNone    jobKind = iota
	jobRead            // to merge
	jobSend            // an upload
	jobPreview         // to show what turning on would do
	jobLook            // to show what would be deleted
	jobDelete
	jobVerify // whether it was
)

// Job is one request that is due. Run is for a goroutine: it touches nothing
// of the Engine.
type Job struct {
	kind    jobKind
	account string
	turn    uint64
	gen     int
	// The consent it was made under.
	grant, link string
	signed      string // the sign-in it was sent with, whatever was consented to
	first       bool   // an upload not sent before
	overtaken   bool   // a deletion was asked for while this was out
	withdrawn   bool   // a preview given up while it was out
	req         account.Request
}

// Result is what Run brought back, for Done.
type Result struct {
	job    *Job
	res    account.Response
	status account.Status
	err    error
}

// Run makes the request.
func (j *Job) Run(ctx context.Context, d Doer) Result {
	res, status, err := d.Do(ctx, j.account, j.turn, j.req)
	return Result{j, res, status, err}
}

// Next is the request due at now, if any, and else when to ask again: the zero
// time where only something else happening can make one due. No second is
// given until Done has had the first. What is to be sent is worked out here,
// from the data as it is, and recorded as the Job is handed out.
func (e *Engine) Next(now time.Time) (*Job, time.Time) {
	var never time.Time
	e.expire(now)
	if e.flying != nil {
		return nil, never
	}
	saved := e.flush()
	if d := e.del; d != nil && d.Stage == DeleteShown && (saved || d.until.Before(now.Add(shortest))) {
		return nil, d.until
	}
	if !saved {
		return nil, now.Add(shortest)
	}
	if e.account == "" || e.bad != "" && (e.bad != Damaged || e.want != jobPreview) {
		return nil, never
	}
	if wait := later(e.wait[e.account], e.lapsed); now.Before(wait) {
		return nil, wait
	}
	if d := e.del; d != nil {
		kind := jobDelete
		if d.Stage == DeleteQueued {
			kind, d.Stage = jobLook, DeleteReading
		}
		d.job = e.job(kind)
		return d.job, never
	}
	if kind := e.want; kind != jobNone {
		e.want = jobNone
		return e.job(kind), never
	}
	if !e.check() || e.ask != nil {
		return nil, never
	}
	if e.s.Apply != nil && !e.settle() {
		return nil, now.Add(shortest)
	}
	if e.resend && e.s.Send != nil {
		e.resend = false
		return e.job(jobSend), never
	}
	if !now.Before(e.readAt) {
		return e.job(jobRead), never
	}
	sooner := func(t time.Time) time.Time {
		// A time gone by is of a change that waits on a read.
		if t.After(now) && t.Before(e.readAt) {
			return t
		}
		return e.readAt
	}
	// What may have been sent is read back before anything else is, and over a
	// list that could not be read or taken in nothing is sent.
	unread := e.trouble == RemoteNewer || e.trouble == RemoteInvalid || e.trouble == RemoteTooBig
	_, may := e.s.condition()
	if e.s.Send != nil || e.dirtyAt.After(now) || unread || e.local != "" || !may {
		return nil, sooner(e.dirtyAt)
	}
	job, again := e.upload(now)
	switch {
	case job != nil:
		return job, never
	case e.ask != nil:
		return nil, never
	}
	return nil, sooner(again)
}

// settle records what came of a change of the data that was not recorded.
func (e *Engine) settle() bool {
	s := e.latest()
	switch a := s.Apply; fingerprint(e.host.Data()) {
	case a.After:
		s.commit(a.Remote, a.ETag, a.Generation, a.Kept)
		e.stalls = 0
		s.Send = nil
	case a.Before:
		s.Apply = nil
	default:
		s.leave(Confirm, Uncertain)
		e.stop()
	}
	return e.must(s) && s.Mode == On
}

// upload is the request that sends what is here and not at the account, if that
// may be done now, and else when to try again where time alone may change it.
// The record is written as the Job is made: one not written was never sent.
func (e *Engine) upload(now time.Time) (*Job, time.Time) {
	s := e.latest()
	e.dirtyAt = time.Time{}
	d := e.host.Data()
	if !e.differs(s) {
		e.ok = nil
		e.recheck()
		return nil, time.Time{}
	}
	e.local, e.over = "", ""
	here := d.Watchlist(s.Kept)
	body, err := watch.Encode(here)
	if err != nil {
		e.unfit(err, nil, here)
		return nil, time.Time{}
	}
	if r := e.rejected[e.account]; r.body == string(body) {
		return nil, time.Time{}
	}
	if !e.host.Ready() {
		return nil, now.Add(batch)
	}
	var had []string
	if base, err := watch.Decode([]byte(s.Base)); err == nil {
		had = codes(base)
	}
	sent, _ := watch.Decode(body)
	lost := lacks(had, codes(sent))
	if !e.cleared(e.binding(s.ETag, d, lost, nil), much(len(had), len(lost), len(codes(sent)))) {
		return nil, time.Time{}
	}
	match, may := s.condition()
	if !may {
		return nil, time.Time{}
	}
	s.Send = &sending{Body: string(body), Match: match}
	if !e.write(s) {
		e.trouble = NotSaved
		return nil, now.Add(shortest)
	}
	e.ok, e.sent = nil, s.Send.Body
	job := e.job(jobSend)
	job.first = true
	return job, time.Time{}
}

func (e *Engine) job(kind jobKind) *Job {
	s := e.latest()
	j := &Job{kind: kind, account: e.account, turn: e.turn, gen: e.gen, grant: s.Grant, link: s.Link, signed: e.grant,
		req: account.Request{Method: http.MethodGet, Path: path, Header: http.Header{}}}
	switch kind {
	case jobSend:
		j.req.Method, j.req.Body = http.MethodPut, []byte(e.s.Send.Body)
		j.req.Header.Set("Content-Type", "application/json")
		if e.s.Send.Match == "" {
			j.req.Header.Set("If-None-Match", "*")
		} else {
			j.req.Header.Set("If-Match", e.s.Send.Match)
		}
	case jobDelete:
		j.req.Method = http.MethodDelete
		j.req.Header.Set("If-Match", e.del.etag)
	}
	e.flying = j
	return j
}

// named is whether an answer that succeeded says which version it speaks of.
func named(res account.Response) bool {
	return strong.MatchString(res.ETag) && generation.MatchString(res.Generation)
}

// Done takes what a Job brought back.
func (e *Engine) Done(r Result, now time.Time) {
	j := r.job
	if j == nil || j != e.flying {
		return
	}
	e.flying = nil
	status := r.res.Status
	// Where the status says it all, a body cut short changes nothing of it.
	if decides(j, status) {
		r.err = nil
	}
	limited := status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable
	denied := status == http.StatusUnauthorized || errors.Is(r.err, account.ErrNoAccess)
	// What the service asks for, and what it will not take, hold for all that
	// the account asks next, whatever has become of this request meanwhile.
	switch {
	case limited:
		e.hold(j.account, now.Add(max(r.res.RetryAfter, shortest)))
	case denied:
		e.hold(j.account, now.Add(refused))
	}
	// A failure counts against the account that asked, once, whatever the answer
	// is still good for. A 429, 503 or 401 has had its wait already.
	if !limited && !denied && failure(j, r, j.gen != e.gen || j.withdrawn) {
		e.failed(j.account, now)
	}
	if why := refusedBody(status); j.kind == jobSend && why != "" {
		e.rejected[j.account] = refusal{string(j.req.Body), why}
	}
	halted := e.halt(j, r)
	// A 403 says this sign-in may not, however stale what it was asked for, and
	// though what it stops could not be written.
	if status == http.StatusForbidden && j.account == e.account && j.signed == e.grant {
		e.unpermitted()
	}
	if halted {
		return
	}
	// Dropped whatever has become of the sign-in meanwhile: later it could no
	// longer be told from an upload of unknown outcome. What is refused for what
	// it says was never taken, however often it was sent.
	if j.kind == jobSend && (j.first && notDone(r) || refusedBody(status) != "") {
		e.drop(j)
		e.recheck()
	}
	if j.gen != e.gen {
		return
	}
	// The sign-in is not that one: the app is about to say so.
	over := errors.Is(r.err, account.ErrSession)
	if over {
		e.lapsed = now.Add(shortest)
	}
	answered := r.err == nil && (status == http.StatusNotFound ||
		(status == http.StatusOK || status == http.StatusGone) && named(r.res))
	if j.withdrawn {
		return
	}
	// A deletion called off is read for nothing.
	if j.kind == jobLook && (e.del == nil || e.del.job != j) {
		return
	}
	// What a request out when a deletion was asked for leaves in mind is worked
	// out anew: by a read made at once, if the deletion is over by now.
	if j.overtaken {
		defer func() {
			e.unask()
			if e.del == nil {
				e.readAt = time.Time{}
			}
		}()
	}
	if j.kind == jobLook {
		// A read that showed nothing ends the deletion: it waits for no other.
		defer func() {
			if e.del != nil && e.del.job == j && e.del.Stage == DeleteReading {
				e.op = cmp.Or(e.op, Failed)
				e.endDelete()
			}
		}()
	}
	// Of what the user asked for, why it was not done is told by itself.
	note := &e.trouble
	if j.kind != jobRead && j.kind != jobSend {
		note = &e.op
	}
	switch {
	case limited:
		*note = Limited
	case denied:
		*note = Refused
	}
	switch j.kind {
	case jobSend:
		e.sentBack(j, r, now)
		return
	case jobDelete:
		e.deleteDone(r, now)
		return
	}
	// again is when a read that got nowhere is made once more: one the user asked
	// for leaves the sync's own reading as it was.
	again := func() {
		if j.kind == jobRead {
			e.readAt = later(e.wait[j.account], now.Add(shortest))
		}
	}
	if status == http.StatusForbidden {
		*note = Unpermitted
		again()
		return
	}
	if !answered {
		if !limited && !denied && !over {
			*note = Failed
		}
		if j.kind == jobVerify && r.err != nil && e.want == jobNone {
			e.want = jobVerify // still to be asked
		}
		again()
		return
	}
	var remote watch.List
	var body string
	cloud := Never
	switch status {
	case http.StatusOK:
		l, err := watch.Decode(r.res.Body)
		var b []byte
		if err == nil {
			// The account may hold more than it would take now.
			b, err = watch.Canonical(l)
		}
		switch {
		case errors.Is(err, watch.ErrNewer):
			*note = RemoteNewer
		case errors.Is(err, watch.ErrTooBig):
			*note = RemoteTooBig
		case err != nil:
			*note = RemoteInvalid
		}
		if err != nil {
			if j.kind == jobRead {
				e.lastRead, e.readAt = now.Round(0), now.Add(every)
			}
			return
		}
		remote, body, cloud = l, string(b), Present
	case http.StatusGone:
		cloud = Gone
	}
	*note, e.lastRead = "", now.Round(0)
	etag, gen := r.res.ETag, r.res.Generation
	switch j.kind {
	case jobVerify:
		if cloud == Gone {
			e.gone()
		}
	case jobLook:
		e.looked(cloud, remote, etag, now)
	case jobPreview:
		e.previewed(now, cloud, remote, body, etag, gen)
	case jobRead:
		e.readAt = now.Add(every)
		e.read(now, cloud, remote, body, etag, gen)
	}
}

// decides is whether an answer of this status means the same whatever became of
// its body.
func decides(j *Job, status int) bool {
	switch status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusPreconditionFailed:
		return true
	}
	return j.kind == jobSend && refusedBody(status) != ""
}

// unpermitted gives up all that is yet to be asked for the user, and what was
// shown to be confirmed: none of it would be answered. Nothing stored changes.
func (e *Engine) unpermitted() {
	e.want = jobNone
	e.outdate()
	if d := e.del; d != nil && d.Stage != DeleteSent {
		e.endDelete()
	}
	e.op = Unpermitted
}

// failure is whether the request got nowhere in a way that is waited out. An
// answer that says how things stand is none, and neither is a request of a
// sign-in that is over or may not be used, or one the app called off: called is
// that nothing waits for it any more.
func failure(j *Job, r Result, called bool) bool {
	if r.err != nil {
		return !(called && errors.Is(r.err, context.Canceled)) && !errors.Is(r.err, account.ErrSession) &&
			!errors.Is(r.err, account.ErrNoAccess)
	}
	read := j.req.Method == http.MethodGet
	switch status := r.res.Status; status {
	case http.StatusForbidden, http.StatusNotFound, http.StatusPreconditionFailed:
		return false
	case http.StatusGone:
		return !read
	case http.StatusNoContent:
		return read || !named(r.res)
	case http.StatusOK:
		return !read || !named(r.res)
	default:
		return j.kind != jobSend || refusedBody(status) == ""
	}
}

// notDone is whether the service cannot have acted on the request: no refusal
// has, and a 503 says so only with a time to come back.
func notDone(r Result) bool {
	switch {
	case r.res.Status >= 400 && r.res.Status < 500:
		return true
	case r.res.Status == http.StatusServiceUnavailable:
		if r.res.RetryAfter > 0 {
			return true
		}
	}
	return !r.res.Sent
}

// refusedBody is why the service will not take a body however often it is sent,
// "" for a status that does not say so.
func refusedBody(status int) Why {
	switch status {
	case http.StatusRequestEntityTooLarge:
		return TooBig
	case http.StatusUnprocessableEntity:
		return OverLimit
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusPreconditionRequired:
		return Rejected
	}
	return ""
}

// drop forgets the upload of j, of which nothing reached the account. The
// change stays here, to go after the next read.
func (e *Engine) drop(j *Job) {
	s := e.latest()
	if s.Send != nil && s.Account == j.account && s.Grant == j.grant && s.Link == j.link &&
		s.Send.Body == string(j.req.Body) {
		s.Send = nil
		e.must(s)
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (e *Engine) hold(account string, until time.Time) {
	e.wait[account] = later(e.wait[account], until)
}

// failed waits longer after each failure in a row, until both sides agree.
func (e *Engine) failed(account string, now time.Time) {
	wait := shortest
	for range e.fails[account] {
		if wait >= longest {
			break
		}
		wait *= 2
	}
	e.fails[account]++
	e.hold(account, now.Add(min(wait, longest)))
}

func (e *Engine) read(now time.Time, cloud CloudState, remote watch.List, body, etag, gen string) {
	if !e.check() {
		return
	}
	s := e.latest()
	switch v, why := decide(s, fresh(s, e.host.Data()), cloud, body, etag, gen); v {
	case nothing:
		e.fails[e.account] = 0
	case toResend:
		e.resend = true
	case toMerge:
		e.submit(now, remote, body, etag, gen)
		e.stalled(now)
	case taken:
		e.commitSent(etag, gen, now)
	case deleted:
		e.gone()
	case stopped:
		e.stopFor(why)
	}
}

// stalled waits longer each time what was seen at the account could not be taken
// in: nothing is sent until it has been.
func (e *Engine) stalled(now time.Time) {
	if s := e.latest(); s.Start == nil || s.Start.Cloud != Present || e.ask != nil {
		return
	}
	wait := shortest
	for range e.stalls {
		wait = min(wait*2, longest)
	}
	e.stalls++
	e.readAt = now.Add(wait)
}

// commitSent records that the account has the pending upload, as the version
// named. Both are the same, and said to be, only where nothing here has changed
// since it was sent.
func (e *Engine) commitSent(etag, gen string, now time.Time) {
	s := e.latest()
	s.commit(s.Send.Body, etag, gen, s.Kept)
	s.Send = nil
	delete(e.rejected, e.account)
	e.ok, e.trouble, e.stalls = nil, "", 0
	if !e.differs(s) {
		s.Aligned = now
		e.fails[e.account], e.reread = 0, 0
	}
	e.must(s)
}

// gone is the account's list having been deleted.
func (e *Engine) gone() {
	s := e.mine()
	s.leave(Deleted, NoReason)
	s.Account = e.account
	e.stop()
	e.must(s)
}

func (e *Engine) sentBack(j *Job, r Result, now time.Time) {
	s := e.latest()
	status := r.res.Status
	switch {
	case r.err == nil && status == http.StatusNoContent && named(r.res):
		switch {
		case s.Send == nil || !e.check():
		// An update keeps the generation: only a list made anew has another.
		case s.Start == nil && r.res.Generation != s.Generation:
			e.stopFor(Reopened)
		case s.Start != nil && r.res.Generation == s.Start.Generation:
			e.stopFor(Changed)
		default:
			e.commitSent(r.res.ETag, r.res.Generation, now)
		}
		return
	case refusedBody(status) != "":
		e.trouble = "" // Status tells the refusal while it holds
		return
	case r.err == nil && status == http.StatusPreconditionFailed:
		e.ok = nil
		if e.reread++; e.reread >= reads {
			e.reread = 0
			e.failed(j.account, now)
			e.trouble = Failed
		}
	case status == http.StatusTooManyRequests, status == http.StatusServiceUnavailable,
		status == http.StatusUnauthorized, errors.Is(r.err, account.ErrNoAccess),
		errors.Is(r.err, account.ErrSession):
		// Held already.
	default:
		e.trouble = Failed
	}
	// Read first, once any wait is over.
	e.readAt = now
}
