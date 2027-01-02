package syncfake

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"leek-desktop/internal/watch"
)

const (
	listA = `{"version":1,"stocks":["sh600519"],"top":[],"groups":[],"sort":""}`
	listB = `{"version":1,"stocks":["hk00700"],"top":[],"groups":[],"sort":"hand"}`
)

type answer struct {
	status           int
	etag, retryAfter string
	body             string
	err              error
}

type peer struct {
	t *testing.T
	*Server
	url    string
	client *http.Client
}

func start(t *testing.T) *peer {
	s := New()
	s.Admit("one", "a")
	s.Admit("also-one", "a")
	s.Admit("two", "b")
	h := httptest.NewServer(s)
	t.Cleanup(h.Close)
	// No connection is used twice: on one that is, Go sends a dropped GET again.
	return &peer{t, s, h.URL, &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}}
}

// send may be called from any goroutine. header holds names and values in turn.
func (p *peer) send(ctx context.Context, token, method, path, body string, header ...string) answer {
	req, err := http.NewRequestWithContext(ctx, method, p.url+path, strings.NewReader(body))
	if err != nil {
		return answer{err: err}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	res, err := p.client.Do(req)
	if err != nil {
		return answer{err: err}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return answer{res.StatusCode, res.Header.Get("ETag"), res.Header.Get("Retry-After"), string(b), err}
}

func (p *peer) get(token string) answer {
	return p.send(context.Background(), token, "GET", Path, "")
}

func (p *peer) put(token, body string, condition ...string) answer {
	return p.send(context.Background(), token, "PUT", Path, body, append([]string{"Content-Type", "application/json"}, condition...)...)
}

func (p *peer) delete(token string, header ...string) answer {
	return p.send(context.Background(), token, "DELETE", Path, "", header...)
}

func (p *peer) want(got answer, status int, etag, body string) {
	p.t.Helper()
	if got.err != nil || got.status != status || got.etag != etag || got.body != body {
		p.t.Fatalf("got %d %q %q %v, want %d %q %q", got.status, got.etag, got.body, got.err, status, etag, body)
	}
}

func (p *peer) stored(account, body, etag string, state State) {
	p.t.Helper()
	b, e, s := p.Stored(account)
	if string(b) != body || e != etag || s != state {
		p.t.Fatalf("stored %q %q %d, want %q %q %d", b, e, s, body, etag, state)
	}
}

// fresh is the ETag of a write that went through: strong, and not one seen.
func (p *peer) fresh(got answer, before ...string) string {
	p.t.Helper()
	if got.err != nil || got.status != 204 || got.body != "" || len(got.etag) < 20 || got.etag[0] != '"' ||
		got.etag[len(got.etag)-1] != '"' || slices.Contains(before, got.etag) {
		p.t.Fatalf("got %d %q %v", got.status, got.etag, got.err)
	}
	return got.etag
}

func TestAListGoesFromNeverToStoredToDeletedAndBack(t *testing.T) {
	p := start(t)
	p.want(p.get("one"), 404, "", "")
	p.stored("a", "", "", Never)
	p.want(p.put("one", listA, "If-Match", `"x"`), 412, "", "")
	p.want(p.delete("one", "If-Match", `"x"`), 404, "", "")

	first := p.fresh(p.put("one", listA, "If-None-Match", "*"))
	p.want(p.get("one"), 200, first, listA)
	p.stored("a", listA, first, Present)
	p.want(p.put("one", listB, "If-None-Match", "*"), 412, "", "")
	p.want(p.put("one", listB, "If-Match", `"x"`), 412, "", "")
	p.want(p.put("one", listB, "If-Match", "*"), 400, "", "")
	p.stored("a", listA, first, Present)
	// The same content again is a write all the same.
	second := p.fresh(p.put("one", listA, "If-Match", first), first)
	p.want(p.put("one", listB, "If-Match", first), 412, "", "")

	p.want(p.delete("one"), 428, "", "")
	p.want(p.delete("one", "If-Match", first), 412, "", "")
	gone := p.fresh(p.delete("one", "If-Match", second), first, second)
	p.stored("a", "", gone, Deleted)
	p.want(p.get("one"), 410, gone, "")
	p.want(p.delete("one", "If-Match", gone), 204, gone, "")
	p.want(p.delete("one", "If-Match", second), 412, "", "")
	p.want(p.delete("one"), 428, "", "")

	p.want(p.put("one", listB, "If-None-Match", "*"), 412, "", "")
	p.want(p.put("one", listB, "If-Match", second), 412, "", "")
	back := p.fresh(p.put("one", listB, "If-Match", gone), first, second, gone)
	p.want(p.get("one"), 200, back, listB)
}

func TestWhatAnotherComputerDoesIsThere(t *testing.T) {
	p := start(t)
	body := []byte(listA)
	etag := p.Store("a", body)
	body[0] = 'x'
	p.want(p.get("one"), 200, etag, listA)
	got, _, _ := p.Stored("a")
	got[0] = 'x'
	p.stored("a", listA, etag, Present)
	gone := p.Delete("a")
	if gone == etag {
		t.Fatal("the same ETag")
	}
	p.want(p.get("one"), 410, gone, "")
}

func TestAPutMustBeConditionalAndAList(t *testing.T) {
	p := start(t)
	p.want(p.put("one", listA), 428, "", "")
	for name, header := range map[string][]string{
		"both":                {"If-Match", `"x"`, "If-None-Match", "*"},
		"none match a tag":    {"If-None-Match", `"x"`},
		"none match two ways": {"If-None-Match", "*", "If-None-Match", `"x"`},
		"weak":                {"If-Match", `W/"x"`},
		"two tags":            {"If-Match", `"x", "y"`},
		"any":                 {"If-Match", "*"},
	} {
		if got := p.put("one", listA, header...); got.status != 400 || got.body != "" {
			t.Error(name, got.status)
		}
	}
	for _, kind := range []string{"", "text/plain", "application/json-patch+json"} {
		p.want(p.send(context.Background(), "one", "PUT", Path, listA, "If-None-Match", "*", "Content-Type", kind), 415, "", "")
	}
	for name, body := range map[string]string{
		"empty":      "",
		"not one":    "{}",
		"a key more": `{"version":1,"stocks":[],"top":[],"groups":[],"sort":"","cost":1}`,
		"newer":      `{"version":2}`,
	} {
		if got := p.put("one", body, "If-None-Match", "*"); got.status != 400 || got.body != "" {
			t.Error(name, got.status)
		}
	}
	full := listA + strings.Repeat(" ", watch.Limit-len(listA))
	p.want(p.put("one", full+" ", "If-None-Match", "*"), 413, "", "")
	p.stored("a", "", "", Never)
	etag := p.fresh(p.send(context.Background(), "one", "PUT", Path, full,
		"If-None-Match", "*", "Content-Type", "application/json; charset=utf-8"))
	p.stored("a", full, etag, Present)
}

func TestOnlyTheOneRequestIsServed(t *testing.T) {
	p := start(t)
	etag := p.Store("a", []byte(listA))
	for _, token := range []string{"three", "one-no", "On"} {
		for _, method := range []string{"GET", "PUT", "DELETE", "POST"} {
			p.want(p.send(context.Background(), token, method, Path, ""), 401, "", "")
		}
	}
	p.want(p.send(context.Background(), "", "GET", Path, ""), 401, "", "")
	p.want(p.send(context.Background(), "", "GET", Path, "", "Authorization", "one"), 401, "", "")
	for _, method := range []string{"POST", "PATCH", "OPTIONS"} {
		p.want(p.send(context.Background(), "one", method, Path, ""), 405, "", "")
	}
	for _, path := range []string{"/", Path + "/", "/sync/watchlist", "/oidc/me"} {
		p.want(p.send(context.Background(), "one", "GET", path, ""), 404, "", "")
	}
	for _, path := range []string{Path + "?", Path + "?account=b"} {
		p.want(p.send(context.Background(), "one", "GET", path, ""), 400, "", "")
	}
	p.stored("a", listA, etag, Present)
}

func TestAccountsAreApart(t *testing.T) {
	p := start(t)
	a := p.fresh(p.put("one", listA, "If-None-Match", "*"))
	p.want(p.get("two"), 404, "", "")
	p.want(p.put("two", listB, "If-Match", a), 412, "", "")
	p.want(p.delete("two", "If-Match", a), 404, "", "")
	b := p.fresh(p.put("two", listB, "If-None-Match", "*"), a)
	p.want(p.get("also-one"), 200, a, listA)
	p.want(p.get("two"), 200, b, listB)
}

func TestRequestsAtOnceLeaveOneWinner(t *testing.T) {
	p := start(t)
	etag := p.Store("a", []byte(listA))
	statuses := make(chan int, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- p.put("one", listB, "If-Match", etag).status
			p.get("two")
			p.Seen()
		}()
	}
	wg.Wait()
	close(statuses)
	count := map[int]int{}
	for s := range statuses {
		count[s]++
	}
	if count[204] != 1 || count[412] != 7 {
		t.Fatal(count)
	}
}

func TestAFaultIsForTheNextRequestOfItsMethod(t *testing.T) {
	p := start(t)
	etag := p.Store("a", []byte(listA))
	p.Next("PUT", Fault{Status: 429, RetryAfter: "30"})
	p.Next("PUT", Fault{Status: 503})
	// Neither another method nor another path takes it.
	p.want(p.get("one"), 200, etag, listA)
	p.want(p.send(context.Background(), "one", "PUT", "/other", ""), 404, "", "")
	if got := p.put("one", listB, "If-Match", etag); got.status != 429 || got.retryAfter != "30" || got.body != "" || got.etag != "" {
		t.Fatal(got)
	}
	p.want(p.put("one", listB, "If-Match", etag), 503, "", "")
	p.stored("a", listA, etag, Present)
	p.fresh(p.put("one", listB, "If-Match", etag), etag)
}

func TestADroppedRequestIsDone(t *testing.T) {
	p := start(t)
	p.Next("PUT", Fault{Drop: true})
	if got := p.put("one", listA, "If-None-Match", "*"); got.err == nil {
		t.Fatal(got.status)
	}
	_, etag, state := p.Stored("a")
	if state != Present {
		t.Fatal("not stored")
	}
	p.Next("GET", Fault{Drop: true})
	if got := p.get("one"); got.err == nil {
		t.Fatal(got.status)
	}
	p.Next("DELETE", Fault{Drop: true})
	if got := p.delete("one", "If-Match", etag); got.err == nil {
		t.Fatal(got.status)
	}
	if _, _, state := p.Stored("a"); state != Deleted {
		t.Fatal("not deleted")
	}
	want := []Seen{{"PUT", "", "*", 204}, {"GET", "", "", 200}, {"DELETE", etag, "", 204}}
	if got := p.Seen(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestAnAnswerCanBeMadeWrong(t *testing.T) {
	p := start(t)
	none, other, body := "", `"other"`, []byte("not a list")
	p.Next("PUT", Fault{ETag: &none})
	p.want(p.put("one", listA, "If-None-Match", "*"), 204, "", "")
	_, etag, _ := p.Stored("a")
	p.Next("GET", Fault{ETag: &other, Body: body})
	p.Next("GET", Fault{Body: []byte{}})
	// What was handed over is not looked at again.
	other, body[0] = "changed", 'x'
	p.want(p.get("one"), 200, `"other"`, "not a list")
	p.want(p.get("one"), 200, etag, "")
	p.want(p.get("one"), 200, etag, listA)
	gone := `"w"`
	p.Next("GET", Fault{Status: 410, ETag: &gone})
	p.want(p.get("one"), 410, `"w"`, "")
	p.Next("GET", Fault{Body: []byte(listB)})
	p.want(p.get("no-one"), 401, "", "")
}

func TestAHeldRequestIsJudgedWhenLetGo(t *testing.T) {
	p := start(t)
	etag := p.Store("a", []byte(listA))
	reached, hold := make(chan struct{}), make(chan struct{})
	p.Next("PUT", Fault{Reached: reached, Hold: hold})
	first := make(chan answer, 1)
	go func() { first <- p.put("one", listA, "If-Match", etag) }()
	<-reached
	// The others go on meanwhile.
	p.want(p.get("one"), 200, etag, listA)
	second := p.fresh(p.put("one", listB, "If-Match", etag), etag)
	close(hold)
	p.want(<-first, 412, "", "")
	p.stored("a", listB, second, Present)
	want := []Seen{{"GET", "", "", 200}, {"PUT", etag, "", 204}, {"PUT", etag, "", 412}}
	if got := p.Seen(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// done tells when the server has let go of a request.
type done struct {
	http.Handler
	ch chan struct{}
}

func (d done) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() { d.ch <- struct{}{} }()
	d.Handler.ServeHTTP(w, r)
}

func TestAHeldRequestIsDoneThoughTheClientHasGone(t *testing.T) {
	s := New()
	s.Admit("one", "a")
	ended := done{s, make(chan struct{}, 1)}
	h := httptest.NewServer(ended)
	defer h.Close()
	p := &peer{t, s, h.URL, &http.Client{}}
	reached, hold := make(chan struct{}), make(chan struct{})
	s.Next("PUT", Fault{Reached: reached, Hold: hold})
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan answer, 1)
	go func() {
		first <- p.send(ctx, "one", "PUT", Path, listA, "If-None-Match", "*", "Content-Type", "application/json")
	}()
	<-reached
	cancel()
	if got := <-first; got.err == nil {
		t.Fatal(got.status)
	}
	p.stored("a", "", "", Never)
	close(hold)
	<-ended.ch
	if b, _, state := s.Stored("a"); state != Present || string(b) != listA {
		t.Fatal("not done", state)
	}
}

func TestNothingIsSaid(t *testing.T) {
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	p := start(t)
	p.Next("PUT", Fault{Drop: true})
	p.put("one", listA, "If-None-Match", "*")
	p.get("one")
	if said.Len() != 0 {
		t.Fatal(said.String())
	}
}

func TestNoProgramIsBuiltWithThis(t *testing.T) {
	for _, system := range []string{"darwin", "windows", "linux"} {
		cmd := exec.Command("go", "list", "-f", `{{if eq .Name "main"}}{{.ImportPath}}:{{range .Deps}} {{.}}{{end}}{{end}}`, "leek-desktop/...")
		cmd.Env = append(os.Environ(), "GOOS="+system, "GOFLAGS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(system, err)
		}
		if !strings.Contains(string(out), "leek-desktop:") {
			t.Fatal(system, "the app is not listed")
		}
		if slices.Contains(strings.Fields(string(out)), "leek-desktop/internal/syncfake") {
			t.Fatal(system, "built in")
		}
	}
}

func TestWithoutLeaveAndWithTheServiceOff(t *testing.T) {
	p := start(t)
	etag := p.Store("a", []byte(listA))
	p.AdmitPlain("plain", "a")
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		p.want(p.send(context.Background(), "plain", method, Path, ""), 403, "", "")
	}
	p.Shut(true)
	p.want(p.get("one"), 404, "", "")
	p.want(p.put("one", listB, "If-Match", etag), 404, "", "")
	p.want(p.delete("one", "If-Match", etag), 404, "", "")
	p.Shut(false)
	p.want(p.get("one"), 200, etag, listA)
}

// A body is refused for its size, then for what it says, then for how much of
// it there is, and only then for the version it was to replace.
func TestWhyABodyIsRefused(t *testing.T) {
	p := start(t)
	long := `{"version":1,"stocks":[],"top":[],"groups":[{"name":"` + strings.Repeat("长", 21) + `","codes":[]}],"sort":""}`
	p.want(p.put("one", long, "If-Match", `"x"`), 422, "", "")
	p.want(p.put("one", long+strings.Repeat(" ", watch.Limit), "If-Match", `"x"`), 413, "", "")
	p.want(p.put("one", long+"{", "If-Match", `"x"`), 400, "", "")
	p.stored("a", "", "", Never)
}

func TestAGenerationLastsUntilTheListIsMadeAgain(t *testing.T) {
	p := start(t)
	seen := func(status int, header ...string) (etag, generation string) {
		t.Helper()
		method := "GET"
		if len(header) > 0 {
			method = "DELETE"
		}
		req, err := http.NewRequest(method, p.url+Path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer one")
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := p.client.Do(req)
		if err != nil || res.StatusCode != status {
			t.Fatal(res, err)
		}
		res.Body.Close()
		return res.Header.Get("ETag"), res.Header.Get("Watchlist-Generation")
	}
	first := p.fresh(p.put("one", listA, "If-None-Match", "*"))
	_, one := seen(200)
	second := p.fresh(p.put("one", listB, "If-Match", first), first)
	_, same := seen(200)
	gone, deleted := seen(204, "If-Match", second)
	_, marked := seen(410)
	p.fresh(p.put("one", listA, "If-Match", gone), gone)
	_, other := seen(200)
	if one == "" || same != one || deleted != one || marked != one || other == one || other != p.Generation("a") {
		t.Fatal(one, same, deleted, marked, other)
	}
}
