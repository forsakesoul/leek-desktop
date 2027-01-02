package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

const (
	me    = "mark-me"
	other = "mark-other"
)

// world is the service and the clock that the computers of a test share.
type world struct {
	t   *testing.T
	srv *syncfake.Server
	now time.Time
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, srv: syncfake.New(), now: time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)}
	w.srv.Admit("token-me", me)
	w.srv.Admit("token-other", other)
	return w
}

// doer carries account.Request to the fake service, as account.Client would.
type doer struct {
	srv *syncfake.Server
	// With leave set, the next request is given up on once it has reached the
	// service, which goes on with it.
	leave chan struct{}
	late  []chan struct{}
	err   error // instead of making a request
	// The next cut requests, of cutting alone if set, do not get through.
	cut     int
	cutting string
}

func (d *doer) Do(_ context.Context, who string, turn uint64, req account.Request) (account.Response, account.Status, error) {
	status := account.Status{State: account.SignedIn, Account: who, Turn: turn}
	if d.err != nil {
		return account.Response{}, status, d.err
	}
	if d.cut > 0 && (d.cutting == "" || d.cutting == req.Method) {
		d.cut--
		return account.Response{}, status, account.ErrNoAnswer
	}
	r := httptest.NewRequest(req.Method, req.Path, strings.NewReader(string(req.Body)))
	for name, v := range req.Header {
		r.Header[name] = v
	}
	r.Header.Set("Authorization", "Bearer token-"+strings.TrimPrefix(who, "mark-"))
	rec := httptest.NewRecorder()
	dropped := false
	serve := func() {
		defer func() {
			if v := recover(); v == http.ErrAbortHandler {
				dropped = true
			} else if v != nil {
				panic(v)
			}
		}()
		d.srv.ServeHTTP(rec, r)
	}
	if reached := d.leave; reached != nil {
		d.leave = nil
		done := make(chan struct{})
		go func() { defer close(done); serve() }()
		<-reached
		d.late = append(d.late, done)
		return account.Response{Sent: true}, status, account.ErrNoAnswer
	}
	serve()
	if dropped {
		return account.Response{Sent: true}, status, account.ErrNoAnswer
	}
	res := rec.Result()
	out := account.Response{Sent: true, Status: res.StatusCode, ETag: res.Header.Get("ETag"),
		Generation: res.Header.Get("Watchlist-Generation")}
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
		out.RetryAfter = time.Duration(n) * time.Second
	}
	out.Body, _ = io.ReadAll(res.Body)
	return out, status, nil
}

// pc is one computer: its data, its engine and the app between them.
type pc struct {
	w    *world
	dir  string
	s    *store.Store
	e    *Engine
	d    *doer
	who  string
	turn uint64
	// grant is the sign-in as the keychain has it: it outlasts the app.
	grant  string
	grants int

	busy, unsaved, nolink bool
	// disk fails a write of the data, and dirty is what that leaves unsaved.
	disk     func() bool
	dirty    bool
	replaced func() // after a Replace has saved
}

func (w *world) pc() *pc {
	c := &pc{w: w, dir: w.t.TempDir(), d: &doer{srv: w.srv}, who: me}
	c.grants, c.grant = 1, "grant-1"
	c.open()
	return c
}

// open is the app starting.
func (c *pc) open() {
	c.s, c.dirty = store.Open(c.dir), false
	c.e = Open(c.dir, c)
	if c.s.Broken == nil {
		if err := c.s.Save(); err != nil {
			c.w.t.Fatal(err)
		}
	}
	c.resume()
}

// signIn is a new sign-in.
func (c *pc) signIn(who string) {
	c.who = who
	c.grants++
	c.grant = fmt.Sprint("grant-", c.grants)
	c.resume()
}

// resume is the sign-in there is being told again, as at a start.
func (c *pc) resume() {
	c.turn++
	c.e.Account(account.Status{State: account.SignedIn, Account: c.who, Turn: c.turn, Grant: c.grant}, c.w.now)
}

func (c *pc) SetLink(link string) error {
	if c.nolink || c.diskFails() {
		return errors.New("disk")
	}
	err := c.s.Swap(func(d *store.Data) { d.Link = link })
	if err == nil {
		c.e.Saved(c.w.now)
	}
	return err
}

// restore is the app replacing the lists, as by a backup: told first, and the
// Link goes with the data.
func (c *pc) restore(codes ...string) {
	c.w.t.Helper()
	c.e.Invalidate()
	if _, err := c.s.Replace("restore", func(d *store.Data) {
		d.Stocks, d.FundGroups, d.Top = []string{}, []store.Group{}, nil
		for _, code := range codes {
			add(d, code)
		}
	}); err != nil {
		c.w.t.Fatal(err)
	}
	c.e.Saved(c.w.now)
}

func (c *pc) Data() store.Data { return c.s.Data }
func (c *pc) Broken() bool     { return c.s.Broken != nil }
func (c *pc) Ready() bool      { return !c.busy && !c.dirty }
func (c *pc) Unsaved() bool    { return c.dirty }
func (c *pc) diskFails() bool  { return c.disk != nil && c.disk() }

func (c *pc) Replace(edit func(*store.Data)) Outcome {
	if c.busy {
		return Busy
	}
	old := c.s.Data.Clone()
	edit(&c.s.Data)
	if c.unsaved || c.diskFails() || c.s.Save() != nil {
		c.s.Data = old
		return Unsaved
	}
	if c.replaced != nil {
		c.replaced()
	}
	c.e.Saved(c.w.now) // as every save of the app does
	return Replaced
}

// edit is the user changing something, saved.
func (c *pc) edit(f func(d *store.Data)) {
	c.w.t.Helper()
	f(&c.s.Data)
	if c.dirty = c.diskFails(); c.dirty {
		return // kept in memory, and no save to tell of
	}
	if err := c.s.Save(); err != nil {
		c.w.t.Fatal(err)
	}
	c.e.Saved(c.w.now)
}

// set lists these: six digits are funds, of one group.
func (c *pc) set(codes ...string) {
	c.edit(func(d *store.Data) {
		d.Stocks, d.FundGroups, d.Top, d.Sort = []string{}, []store.Group{}, nil, ""
		for _, code := range codes {
			add(d, code)
		}
	})
}

func add(d *store.Data, code string) {
	code = full(code)
	if len(code) != 6 {
		_ = d.AddStock(code)
		return
	}
	if len(d.FundGroups) == 0 {
		_ = d.AddGroup("g")
	}
	_ = d.AddFund(0, code)
}

func del(d *store.Data, code string) {
	code = full(code)
	if len(code) != 6 {
		d.RemoveStock(code)
		return
	}
	for g := range d.FundGroups {
		_ = d.RemoveFund(g, code)
	}
}

// full spells a letter out as a stock.
func full(code string) string {
	if len(code) == 1 {
		return fmt.Sprintf("sh%06d", code[0])
	}
	return code
}

func (c *pc) add(codes ...string) {
	c.edit(func(d *store.Data) {
		for _, code := range codes {
			add(d, code)
		}
	})
}

func (c *pc) del(codes ...string) {
	c.edit(func(d *store.Data) {
		for _, code := range codes {
			del(d, code)
		}
	})
}

// next is Next, which is never to name a time already past: whoever waits for
// it would spin.
func (c *pc) next() (*Job, time.Time) {
	c.w.t.Helper()
	job, wake := c.e.Next(c.w.now)
	if job == nil && !wake.IsZero() && !wake.After(c.w.now) {
		c.w.t.Errorf("woken in the past: %v, now %v (%+v)", wake, c.w.now, c.e.Status())
	}
	return job, wake
}

// run makes every request that is due now.
func (c *pc) run() {
	c.w.t.Helper()
	for range 20 {
		job, _ := c.next()
		if job == nil {
			return
		}
		c.e.Done(job.Run(context.Background(), c.d), c.w.now)
	}
	c.w.t.Fatalf("never done: %+v %v", c.e.Status(), c.w.srv.Seen())
}

// one makes the one request that is due.
func (c *pc) one() {
	c.w.t.Helper()
	job, _ := c.next()
	if job == nil {
		c.w.t.Fatalf("nothing due: %+v", c.e.Status())
	}
	c.e.Done(job.Run(context.Background(), c.d), c.w.now)
}

// later passes time, and does what has become due.
func (c *pc) later() {
	c.w.t.Helper()
	c.w.now = c.w.now.Add(31 * time.Minute)
	c.run()
}

func (c *pc) enable() {
	c.w.t.Helper()
	if err := c.e.Preview(); err != nil {
		c.w.t.Fatal(err)
	}
	c.run()
	if c.e.Status().Mode == On {
		return
	}
	if err := c.e.Enable(false, c.w.now); err != nil {
		c.w.t.Fatal(err, c.e.Status())
	}
	c.run()
}

func sorted(codes []string) string {
	out := slices.Clone(codes)
	slices.Sort(out)
	return strings.Join(out, " ")
}

func want(codes ...string) string {
	out := []string{}
	for _, c := range codes {
		out = append(out, full(c))
	}
	return sorted(out)
}

// has checks what c lists.
func (c *pc) has(codes ...string) {
	c.w.t.Helper()
	if got := sorted(c.s.Codes()); got != want(codes...) {
		c.w.t.Errorf("here: %s, want %s (%+v)", got, want(codes...), c.e.Status())
	}
}

func (w *world) list() (watch.List, syncfake.State) {
	w.t.Helper()
	body, _, state := w.srv.Stored(me)
	if state != syncfake.Present {
		return watch.List{}, state
	}
	l, err := watch.Decode(body)
	if err != nil {
		w.t.Fatal(err)
	}
	return l, state
}

// cloud checks what the account has.
func (w *world) cloud(wanted ...string) {
	w.t.Helper()
	l, _ := w.list()
	if got := sorted(codes(l)); got != want(wanted...) {
		w.t.Errorf("account: %s, want %s", got, want(wanted...))
	}
}

// put is another computer storing these stocks.
func (w *world) put(wanted ...string) {
	w.t.Helper()
	l := watch.List{}
	for _, c := range wanted {
		if c = full(c); len(c) == 6 {
			if len(l.Groups) == 0 {
				l.Groups = []watch.Group{{Name: "g"}}
			}
			l.Groups[0].Codes = append(l.Groups[0].Codes, c)
		} else {
			l.Stocks = append(l.Stocks, c)
		}
	}
	b, err := watch.Encode(l)
	if err != nil {
		w.t.Fatal(err)
	}
	w.srv.Store(me, b)
}

// pair is two computers that agree on codes.
func (w *world) pair(codes ...string) (a, b *pc) {
	w.t.Helper()
	a = w.pc()
	a.set(codes...)
	a.enable()
	b = w.pc()
	if err := b.e.Fetch(); err != nil {
		w.t.Fatal(err)
	}
	b.run()
	a.has(codes...)
	b.has(codes...)
	w.cloud(codes...)
	return a, b
}

// failing has the writes of the state file fail while it is on.
func failing(t *testing.T, on func() bool) {
	was := writeFile
	t.Cleanup(func() { writeFile = was })
	writeFile = func(path string, b []byte) error {
		if on() {
			return errors.New("disk")
		}
		return was(path, b)
	}
}

func requests(w *world) int { return len(w.srv.Seen()) }

var errDisk = errors.New("disk")

func fault(status int) syncfake.Fault { return syncfake.Fault{Status: status} }
