package syncer

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"testing"
	"time"

	"leek-desktop/internal/account"
	"leek-desktop/internal/store"
	"leek-desktop/internal/syncfake"
	"leek-desktop/internal/watch"
)

// settleAsked answers what the engine has stopped for, as a user would.
func (c *pc) settleAsked() (revived bool) {
	c.w.t.Helper()
	c.w.now = c.w.now.Add(2 * time.Hour) // past any wait
	switch s := c.e.Status(); {
	case s.Ask != nil:
		if err := c.e.Approve(c.w.now); err != nil {
			c.w.t.Fatal(err)
		}
		c.run()
	case s.Mode == Confirm || s.Mode == Off:
		// A fault still queued may take the preview.
		for range 200 {
			c.w.now = c.w.now.Add(2 * time.Hour)
			c.run() // what was asked for while it could not be sent
			if c.e.Status().Mode == On {
				return true
			}
			if err := c.e.Preview(); err != nil {
				c.w.t.Fatal(err)
			}
			c.run()
			if c.e.Status().Mode == On {
				return true
			}
			if c.e.Status().Preview != nil {
				if err := c.e.Enable(false, c.w.now); err != nil {
					c.w.t.Fatal(err, c.e.Status())
				}
				c.run()
				return true
			}
		}
		c.w.t.Fatal("no preview", c.e.Status())
	}
	return false
}

// Two computers add and delete at random through a service and disks that fail.
// In the end they agree, and what no one deleted is still there.
func TestAtRandom(t *testing.T)     { atRandom(t, 0, 30) }
func TestAtRandomMore(t *testing.T) { atRandom(t, 30, 60) }

func atRandom(t *testing.T, from, to uint64) {
	var confirms, asks, reopens, restarts, runs int
	whys := map[Why]int{}
	for seed := from; seed < to; seed++ {
		r := rand.New(rand.NewPCG(seed, 7))
		w := newWorld(t)
		var pool []string
		for i := range 8 {
			pool = append(pool, fmt.Sprintf("sh%06d", i), fmt.Sprintf("%06d", i))
		}
		pick := func() string { return pool[r.IntN(len(pool))] }
		base := []string{pool[0], pool[1], pool[2], pool[3]}
		a, b := w.pair(base...)
		added, deleted := map[string]bool{}, map[string]bool{}
		for _, c := range base {
			added[c] = true
		}
		down := false
		was := writeFile
		writeFile = func(path string, data []byte) error {
			if down && r.IntN(4) == 0 {
				return account.ErrNoAnswer
			}
			return was(path, data)
		}
		modes := map[*pc]Mode{a: On, b: On}
		// stopped counts each turn into Confirm.
		stopped := func() {
			for _, c := range []*pc{a, b} {
				mode := c.e.Status().Mode
				if mode == Confirm && modes[c] != Confirm {
					confirms++
					whys[c.e.Status().Why]++
				}
				modes[c] = mode
			}
		}
		for range 60 {
			c := []*pc{a, b}[r.IntN(2)]
			down = r.IntN(5) == 0
			c.unsaved = r.IntN(12) == 0
			c.busy = r.IntN(12) == 0
			switch r.IntN(18) {
			case 0, 1:
				code := pick()
				added[code] = true
				c.add(code)
			case 2, 8:
				if list := c.s.Codes(); len(list) > 0 {
					code := list[r.IntN(len(list))]
					deleted[code] = true
					c.del(code)
				}
			case 3:
				if r.IntN(2) == 0 {
					c.d.cut, c.d.cutting = 1+r.IntN(3), []string{"", http.MethodPut}[r.IntN(2)]
					break
				}
				method := []string{http.MethodGet, http.MethodPut}[r.IntN(2)]
				w.srv.Next(method, []syncfake.Fault{{Drop: true}, {Status: 500}, {Status: 429, RetryAfter: "90"}}[r.IntN(3)])
			case 4:
				c.open()
			case 17:
				// Turned on anew, and the app ends before the first agreement.
				if r.IntN(3) == 0 && c.e.Status().Mode == On {
					if _, err := c.e.Disable(); err != nil {
						break
					}
					if c.e.Preview() != nil {
						break
					}
					c.run()
					if c.e.Status().Preview == nil {
						break
					}
					was := c.busy
					c.busy = r.IntN(2) == 0
					if c.e.Enable(true, w.now) == nil {
						c.open()
						restarts++
					}
					c.busy = was
				}
			case 9:
				// Deleted elsewhere and made again, with what it had.
				if body, _, state := w.srv.Stored(me); state == syncfake.Present && r.IntN(10) == 0 {
					w.srv.Delete(me)
					w.srv.Store(me, body)
					reopens++
				}
			case 5:
				if list := c.s.Codes(); len(list) > 0 {
					code := list[r.IntN(len(list))]
					c.edit(func(d *store.Data) {
						if i := slices.Index(d.Top, code); i >= 0 {
							d.Top = slices.Delete(d.Top, i, i+1)
						} else {
							d.Top = append(d.Top, code)
						}
					})
				}
			case 6:
				sort := []string{"", "low", "hand"}[r.IntN(3)]
				c.edit(func(d *store.Data) { d.Sort = sort })
			case 7:
				if n := len(c.s.Stocks); n > 1 {
					i, j := r.IntN(n), r.IntN(n)
					c.edit(func(d *store.Data) { d.Stocks[i], d.Stocks[j] = d.Stocks[j], d.Stocks[i] })
				}
			default:
				w.now = w.now.Add(time.Duration(r.IntN(40)) * time.Minute)
				c.run()
			}
			stopped()
			if r.IntN(6) == 0 {
				if c.e.Status().Ask != nil {
					asks++
				}
				down, c.unsaved, c.busy = false, false, false
				c.settleAsked()
				stopped()
			}
		}
		down = false
		a.d.cut, b.d.cut = 0, 0
		a.unsaved, a.busy, b.unsaved, b.busy = false, false, false, false
		for range 20 {
			for _, c := range []*pc{a, b} {
				c.w.now = c.w.now.Add(2 * time.Hour)
				c.run()
				stopped()
				c.settleAsked()
			}
		}
		writeFile = was
		runs++
		l, _ := w.list()
		// Order, pins and sort too, not the codes alone.
		encoded := func(l watch.List) string {
			b, err := watch.Encode(l)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		got := encoded(l)
		if here, there := encoded(a.s.Watchlist(store.Kept{})), encoded(b.s.Watchlist(store.Kept{})); here != got || there != got {
			t.Fatalf("seed %d: apart\n%s\n%s\n%s\n%+v\n%+v", seed, here, there, got, a.e.Status(), b.e.Status())
		}
		for c := range added {
			if !deleted[c] && !slices.Contains(codes(l), c) {
				t.Fatalf("seed %d: lost %s", seed, c)
			}
		}
		for _, c := range []*pc{a, b} {
			if s := c.e.Status(); s.Mode != On || s.Unsent || s.Ask != nil || s.Why != "" {
				t.Fatalf("seed %d: %+v", seed, s)
			}
		}
	}
	t.Log("runs", runs, "confirms", confirms, "asks", asks, "reopens", reopens, "restarts", restarts, "why", whys)
}
