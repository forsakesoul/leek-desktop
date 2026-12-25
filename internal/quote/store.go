package quote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	sinaURL    = "https://hq.sinajs.cn/list="
	tencentURL = "https://qt.gtimg.cn/q="

	sinaTimeout    = 5 * time.Second
	tencentTimeout = 5 * time.Second
	minProbe       = time.Minute
	maxProbe       = 10 * time.Minute
	stableAfter    = 10 * time.Minute // a failure sooner after recovering is flapping
	refusedFor     = 10 * time.Minute // then a refused code is tried again
	atOnce         = 5                // codes asked for one by one
	userAgent      = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// The groups are fetched apart, so that one that hangs holds up no other.
const (
	stocks = iota
	funds
	hongKong
	crypto
	groups
)

func groupOf(code string) int {
	switch {
	case IsCoin(code):
		return crypto
	case isFund(code):
		return funds
	case strings.HasPrefix(code, "hk"):
		return hongKong
	}
	return stocks
}

// Store holds the last quote of every instrument. A failed request never
// takes one away.
type Store struct {
	client *http.Client
	now    func() time.Time
	onDown func(bool)
	wg     sync.WaitGroup

	mu                   sync.Mutex
	quotes               map[string]Quote
	bad                  map[string]time.Time // when a code was refused
	minutesBlocked       time.Time            // until when the series are left alone
	coinsBlocked         time.Time            // the quotes of the coins
	barsBlocked          time.Time            // and their minute line
	asked                [groups]time.Time    // when each group was last
	busy, loaded         [groups]bool
	flight, next         [groups][]string // being asked for, and to ask for after
	last                 [groups][]string // asked for at asked
	down, probing        bool
	interval             time.Duration
	lastProbe, recovered time.Time
}

// New makes a store. down is whether Sina was unreachable last time, and
// onDown, which may be nil, hears of changes to it, to save.
func New(client *http.Client, down bool, onDown func(bool)) *Store {
	s := &Store{
		client: client, now: time.Now, onDown: onDown,
		quotes: map[string]Quote{}, bad: map[string]time.Time{}, down: down, interval: minProbe,
	}
	if down {
		s.mu.Lock()
		s.probe()
		s.mu.Unlock()
	}
	return s
}

// Refresh starts a fetch of codes and returns. A group still waiting for
// the last one is left alone, unless codes has one it was not asked for,
// which is fetched as soon as it answers. changed is called, on another
// goroutine, as each group is done.
func (s *Store) Refresh(codes []string, changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var byGroup [groups][]string
	for _, c := range codes {
		if Valid(c) && !s.refused(c) {
			g := groupOf(c)
			byGroup[g] = append(byGroup[g], c)
		}
	}
	for g, list := range byGroup {
		if len(list) == 0 {
			continue
		}
		// Coins are asked for while every market is closed, and the others
		// then no more often than without them.
		if g != crypto && len(byGroup[crypto]) > 0 && s.loaded[g] && Interval(list, s.now()) == Idle &&
			s.now().Sub(s.asked[g]) < Idle && !slices.ContainsFunc(list, func(c string) bool { return !slices.Contains(s.last[g], c) }) {
			continue
		}
		if s.busy[g] {
			if slices.ContainsFunc(list, func(c string) bool { return !slices.Contains(s.flight[g], c) }) {
				s.next[g] = list
			}
			continue
		}
		s.busy[g], s.flight[g] = true, list
		s.asked[g], s.last[g] = s.now(), list
		s.wg.Go(func() {
			for list != nil {
				got := s.fetch(g, list)
				s.mu.Lock()
				s.merge(got)
				// Without coins there is no hurrying: they have the one source.
				s.loaded[g] = s.loaded[g] || len(got) > 0 || g == crypto
				list, s.next[g] = s.next[g], nil
				s.busy[g], s.flight[g] = list != nil, list
				s.mu.Unlock()
				if changed != nil {
					changed()
				}
			}
		})
	}
}

// refused reports whether code was refused lately. s.mu is held.
func (s *Store) refused(code string) bool {
	at, ok := s.bad[code]
	return ok && s.now().Sub(at) < refusedFor
}

// merge takes in what was fetched, never for an older net value. s.mu is held.
func (s *Store) merge(got map[string]Quote) {
	for code, q := range got {
		old := s.quotes[code]
		if q.Empty && old.Price > 0 {
			continue // an empty answer takes no value away
		}
		if !q.Empty {
			delete(s.bad, code)
		}
		if !q.Empty && q.NavDate < old.NavDate {
			if !q.Estimated {
				continue
			}
			q.Nav, q.PrevNav, q.NavDate, q.DayClose = old.Nav, old.PrevNav, old.NavDate, old.DayClose
		}
		s.quotes[code] = q
	}
}

// Snapshot is what is known of codes, in their order.
func (s *Store) Snapshot(codes []string) []Quote {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Quote, len(codes))
	for i, c := range codes {
		q, ok := s.quotes[c]
		if !ok {
			q = Quote{Code: c, Name: c}
		}
		q.Bad = s.refused(c) || !Valid(c)
		out[i] = q
	}
	return out
}

// Forget drops what is known of codes. A code listed again after a while
// would be seen at its old price first, and the next one taken for a move.
func (s *Store) Forget(codes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range codes {
		delete(s.quotes, c)
		// Or a group left alone while closed is not asked for it.
		g := groupOf(c)
		s.last[g] = slices.DeleteFunc(slices.Clone(s.last[g]), func(o string) bool { return o == c })
	}
}

// Loaded reports whether every group of codes has had an answer.
func (s *Store) Loaded(codes []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range codes {
		if Valid(c) && !s.refused(c) && !s.loaded[groupOf(c)] {
			return false
		}
	}
	return true
}

func (s *Store) fetch(group int, codes []string) map[string]Quote {
	if group == crypto {
		return s.fetchCoins(codes)
	}
	if group == hongKong {
		got, _ := s.fromTencent(codes)
		return got
	}
	s.mu.Lock()
	down := s.down
	if down && s.now().Sub(s.lastProbe) >= s.interval {
		s.probe()
	}
	s.mu.Unlock()
	if !down {
		body, err := s.sina(sinaTokens(codes))
		if err == nil && !failed(body) {
			return s.parseSinaBody(codes, body)
		}
		if err == nil {
			if got, ok := s.oneByOne(codes); ok {
				return got
			}
		}
	}
	got, err := s.fromTencent(codes)
	// If Tencent fails too it is the network that is down, not Sina.
	if !down && err == nil && len(got) > 0 {
		s.setDown(true)
	}
	return got
}

func sinaToken(code string) string {
	if strings.HasPrefix(code, "usr_") {
		return strings.ReplaceAll(code, ".", "$")
	}
	return code
}

func sinaTokens(codes []string) []string {
	var out []string
	for _, c := range codes {
		if isFund(c) {
			out = append(out, "fu_"+c, "f_"+c)
		} else {
			out = append(out, sinaToken(c))
		}
	}
	return out
}

// failed is Sina refusing a whole request, as it does for one bad code.
func failed(body string) bool {
	return strings.TrimSpace(body) == "FAILED" || strings.Contains(body, `="FAILED"`)
}

// oneByOne finds which of codes Sina refused. ok is false if it refuses a
// code known to be good too, and so is no use at all.
func (s *Store) oneByOne(codes []string) (got map[string]Quote, ok bool) {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		refused []string
		slots   = make(chan struct{}, atOnce)
	)
	got = map[string]Quote{}
	for _, c := range codes {
		wg.Go(func() {
			slots <- struct{}{}
			body, err := s.sina(sinaTokens([]string{c}))
			<-slots
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
			case failed(body):
				refused = append(refused, c)
			default:
				maps.Copy(got, s.parseSinaBody([]string{c}, body))
			}
		})
	}
	wg.Wait()
	if len(got) == 0 && !s.sinaAnswers() {
		return nil, false
	}
	s.mu.Lock()
	for _, c := range refused {
		s.bad[c] = s.now()
	}
	s.mu.Unlock()
	return got, true
}

func (s *Store) sinaAnswers() bool {
	body, err := s.sina([]string{"sh000001"})
	return err == nil && !failed(body)
}

func (s *Store) parseSinaBody(codes []string, body string) map[string]Quote {
	values, now, got := vars(sinaVar, body), s.now(), map[string]Quote{}
	for _, c := range codes {
		var q Quote
		var ok bool
		if isFund(c) {
			estimate, has := values["fu_"+c]
			nav, hasNav := values["f_"+c]
			q, ok = parseSinaFund(c, estimate, nav)
			ok = ok && has
			if has && hasNav && estimate == "" && nav == "" {
				q, ok = Quote{Code: c, Name: c, Empty: true}, true
			}
		} else {
			value, has := values[sinaToken(c)]
			q, ok = parseSina(c, value, now)
			if has && value == "" {
				q, ok = Quote{Code: c, Name: c, Empty: true}, true
			}
		}
		if ok {
			q.Source = Sina
			got[c] = q
		}
	}
	return got
}

// tencentCode is what Tencent calls code, "" for what it does not have.
func tencentCode(code string) string {
	switch {
	case isFund(code):
		return "jj" + code
	case isAShare(code), strings.HasPrefix(code, "hf_"):
		return code
	case strings.HasPrefix(code, "usr_"):
		return "us" + strings.ToUpper(code[4:])
	case strings.HasPrefix(code, "hk"):
		return "r_hk" + strings.ToUpper(code[2:])
	}
	return ""
}

// fromTencent gives nil if there is nothing of codes to ask it for.
func (s *Store) fromTencent(codes []string) (map[string]Quote, error) {
	var names []string
	for _, c := range codes {
		if n := tencentCode(c); n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	body, err := s.get(tencentURL+strings.Join(names, ","), tencentTimeout, "", simplifiedchinese.GBK)
	if err != nil {
		return nil, err
	}
	values, got := vars(tencentVar, body), map[string]Quote{}
	for _, c := range codes {
		if q, ok := parseTencent(c, values[tencentCode(c)]); ok {
			q.Source = Tencent
			got[c] = q
		}
	}
	return got, nil
}

// Known fetches code once and reports whether the source has a price for it.
func (s *Store) Known(code string) bool {
	if !Valid(code) {
		return false
	}
	q, ok := s.fetch(groupOf(code), []string{code})[code]
	return ok && q.Price > 0
}

func (s *Store) sina(tokens []string) (string, error) {
	body, err := s.get(sinaURL+strings.Join(tokens, ","), sinaTimeout, "http://finance.sina.com.cn/", simplifiedchinese.GB18030)
	// A captive portal or a proxy's block page also says 200.
	if err == nil && !strings.Contains(body, "hq_str_") && !failed(body) {
		err = errors.New("not a Sina quote response")
	}
	return body, err
}

func (s *Store) get(url string, timeout time.Duration, referer string, charset encoding.Encoding) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return "", statusError(res.StatusCode)
	}
	b, err := io.ReadAll(charset.NewDecoder().Reader(io.LimitReader(res.Body, 1<<20)))
	return string(b), err
}

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", int(e)) }

// probe asks Sina in the background whether it answers again. s.mu is held.
func (s *Store) probe() {
	if s.probing {
		return
	}
	s.probing, s.lastProbe = true, s.now()
	s.wg.Go(func() {
		ok := s.sinaAnswers()
		s.mu.Lock()
		s.probing = false
		s.mu.Unlock()
		if ok {
			s.setDown(false)
		}
	})
}

func (s *Store) setDown(down bool) {
	s.mu.Lock()
	if s.down == down {
		s.mu.Unlock()
		return
	}
	s.down, s.lastProbe = down, s.now()
	switch {
	case !down:
		s.recovered = s.lastProbe
	case !s.recovered.IsZero() && s.lastProbe.Sub(s.recovered) < stableAfter:
		s.interval = min(s.interval*2, maxProbe)
	default:
		s.interval = minProbe
	}
	s.mu.Unlock()
	if s.onDown != nil {
		s.onDown(down)
	}
}
