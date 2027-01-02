// Package syncfake stands in for the service that keeps a watchlist for an
// account, for tests and for trying the app by hand. No released build may hold
// it. It listens on nothing and says nothing; serve it on this computer only.
package syncfake

import (
	"bytes"
	"crypto/rand"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"leek-desktop/internal/watch"
)

// Path is where the watchlist is.
const Path = "/oidc/sync/watchlist"

// State is what an account has stored.
type State int

const (
	Never State = iota
	Present
	Deleted
)

// Fault changes what is done with one request.
type Fault struct {
	Status     int // answer this and do nothing
	RetryAfter string
	Drop       bool            // do it, then break the connection without an answer
	ETag       *string         // answer with this one in place of the real one; "" for none
	Generation *string         // likewise Watchlist-Generation
	Body       []byte          // answer a GET with this
	Reached    chan<- struct{} // told once the request is in, before anything is done
	Hold       <-chan struct{} // done only once this is closed, even if the client has gone
}

// Seen is one request that was answered, or dropped.
type Seen struct {
	Method, IfMatch, IfNoneMatch string
	Status                       int
}

// document is what an account has. Its generation stays until the list is made
// again after being deleted.
type document struct {
	body             []byte
	etag, generation string
	state            State
}

// Server is the service. Its methods may be called from any goroutine.
type Server struct {
	mu     sync.Mutex
	tokens map[string]string // the account of each
	plain  map[string]bool   // tokens with no leave to the watchlist
	shut   bool
	docs   map[string]document
	faults map[string][]Fault // by method
	seen   []Seen
}

// New is a server that admits no one and holds nothing.
func New() *Server {
	return &Server{tokens: map[string]string{}, plain: map[string]bool{},
		docs: map[string]document{}, faults: map[string][]Fault{}}
}

// Admit takes requests with that bearer token to be from account.
func (s *Server) Admit(token, account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[token] = account
	delete(s.plain, token)
}

// AdmitPlain is Admit for a sign-in that was not given leave to the watchlist.
func (s *Server) AdmitPlain(token, account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[token], s.plain[token] = account, true
}

// Shut has the service off, where its whole address is not found.
func (s *Server) Shut(shut bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shut = shut
}

// Generation is that of the account's list, "" where nothing was ever stored.
func (s *Server) Generation(account string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.docs[account].generation
}

// Stored is what account has. The ETag is "" where nothing was ever stored.
func (s *Server) Stored(account string) (body []byte, etag string, state State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.docs[account]
	return bytes.Clone(d.body), d.etag, d.state
}

// Store puts body there as another computer would. It is not checked, so that
// what no client should send can be put in a client's way.
func (s *Server) Store(account string, body []byte) (etag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(account, body)
}

// Delete removes the account's list as another computer would.
func (s *Server) Delete(account string) (etag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remove(account)
}

// Next has f done to the next request of method that has had none.
func (s *Server) Next(method string, f Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f.Body = bytes.Clone(f.Body)
	if f.ETag != nil {
		etag := *f.ETag
		f.ETag = &etag
	}
	if f.Generation != nil {
		generation := *f.Generation
		f.Generation = &generation
	}
	s.faults[method] = append(s.faults[method], f)
}

// Seen is the requests so far, in the order they were done.
func (s *Server) Seen() []Seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// put and remove are the two writes, each with an ETag of its own that none can
// be guessed from. s.mu is held.
func (s *Server) put(account string, body []byte) string {
	d := document{bytes.Clone(body), `"` + rand.Text() + `"`, s.docs[account].generation, Present}
	if s.docs[account].state != Present {
		d.generation = rand.Text()
	}
	s.docs[account] = d
	return d.etag
}

func (s *Server) remove(account string) string {
	d := document{etag: `"` + rand.Text() + `"`, generation: s.docs[account].generation, state: Deleted}
	if d.generation == "" {
		d.generation = rand.Text()
	}
	s.docs[account] = d
	return d.etag
}

type reply struct {
	status           int
	etag, generation string
	body             []byte
}

// of is an answer that names the version d is.
func (d document) of(status int, body []byte) reply {
	return reply{status, d.etag, d.generation, body}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// All of the request is taken in before any wait: the client may be gone by
	// the end of it. One byte over the limit is enough to tell.
	body, err := io.ReadAll(io.LimitReader(r.Body, watch.Limit+1))
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	asked := r.URL.Path == Path && r.URL.RawQuery == "" && !r.URL.ForceQuery

	var f Fault
	s.mu.Lock()
	if queue := s.faults[r.Method]; asked && len(queue) > 0 {
		f, s.faults[r.Method] = queue[0], queue[1:]
	}
	s.mu.Unlock()
	if f.Reached != nil {
		f.Reached <- struct{}{}
	}
	if f.Hold != nil {
		<-f.Hold
	}

	s.mu.Lock()
	var out reply
	switch {
	case f.Status != 0:
		out.status = f.Status
	case s.shut || r.URL.Path != Path:
		out.status = http.StatusNotFound
	case !asked:
		out.status = http.StatusBadRequest
	default:
		out = s.do(r, body, f)
	}
	s.seen = append(s.seen, Seen{r.Method, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"), out.status})
	s.mu.Unlock()

	if f.Drop {
		panic(http.ErrAbortHandler)
	}
	if f.ETag != nil {
		out.etag = *f.ETag
	}
	if f.Generation != nil {
		out.generation = *f.Generation
	}
	h := w.Header()
	if out.generation != "" {
		h.Set("Watchlist-Generation", out.generation)
	}
	if out.etag != "" {
		h.Set("ETag", out.etag)
	}
	if f.RetryAfter != "" {
		h.Set("Retry-After", f.RetryAfter)
	}
	if out.status == http.StatusMethodNotAllowed {
		h.Set("Allow", "GET, PUT, DELETE")
	}
	if out.body != nil {
		h.Set("Content-Type", "application/json")
	}
	w.WriteHeader(out.status)
	w.Write(out.body)
}

// tag is the one strong ETag a condition may name.
var tag = regexp.MustCompile(`^"[\x21\x23-\x7e]{1,128}"$`)

// condition is the version a request depends on: "" for none yet. Without one
// only a GET goes on.
func condition(r *http.Request) (version string, status int) {
	match, none := r.Header["If-Match"], r.Header["If-None-Match"]
	named := match
	switch {
	case len(match) > 0 && len(none) > 0:
		return "", http.StatusBadRequest
	case len(match) == 0 && len(none) == 0:
		if r.Method == http.MethodGet {
			return "", 0
		}
		return "", http.StatusPreconditionRequired
	case r.Method == http.MethodPut && len(none) == 1 && none[0] == "*":
		return "", 0
	case r.Method == http.MethodGet:
		named = none
	}
	if len(named) != 1 || !tag.MatchString(named[0]) {
		return "", http.StatusBadRequest
	}
	return named[0], 0
}

// do answers a request for the list, checking in the order the service does.
// Its allowance of requests is a Fault's to use up. s.mu is held.
func (s *Server) do(r *http.Request, body []byte, f Fault) reply {
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	account, known := s.tokens[token]
	switch {
	case !bearer || !known:
		return reply{status: http.StatusUnauthorized}
	case s.plain[token]:
		return reply{status: http.StatusForbidden}
	case r.Method != http.MethodGet && r.Method != http.MethodPut && r.Method != http.MethodDelete:
		return reply{status: http.StatusMethodNotAllowed}
	}
	version, status := condition(r)
	if status != 0 {
		return reply{status: status}
	}
	d := s.docs[account]
	switch r.Method {
	case http.MethodGet:
		switch {
		case f.Body != nil:
			return d.of(http.StatusOK, f.Body)
		case d.state == Never:
			return reply{status: http.StatusNotFound}
		case d.state == Deleted:
			return d.of(http.StatusGone, nil)
		}
		return d.of(http.StatusOK, bytes.Clone(d.body))
	case http.MethodPut:
		if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
			return reply{status: http.StatusUnsupportedMediaType}
		}
		if len(body) > watch.Limit {
			return reply{status: http.StatusRequestEntityTooLarge}
		}
		list, err := watch.Decode(body)
		if err != nil {
			return reply{status: http.StatusBadRequest}
		}
		if _, err := watch.Encode(list); err != nil {
			return reply{status: http.StatusUnprocessableEntity}
		}
		// A list once deleted is brought back only over its own mark.
		if version != d.etag {
			return reply{status: http.StatusPreconditionFailed}
		}
		s.put(account, body)
		return s.docs[account].of(http.StatusNoContent, nil)
	}
	switch {
	case d.state == Never:
		return reply{status: http.StatusNotFound}
	case version != d.etag:
		return reply{status: http.StatusPreconditionFailed}
	// Asked again over the mark, as by one whose answer was lost.
	case d.state == Deleted:
		return d.of(http.StatusNoContent, nil)
	}
	s.remove(account)
	return s.docs[account].of(http.StatusNoContent, nil)
}
