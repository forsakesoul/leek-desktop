package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"leek-desktop/internal/store"
	"leek-desktop/internal/watch"
)

// File is the state file, beside the data. It is no part of a backup.
const File = "sync.json"

const version = 1

// state is what is kept across runs. Lists are kept as they are encoded.
type state struct {
	Version int    `json:"version"`
	Account string `json:"account,omitempty"`
	// Grant is the sign-in, and Link the data, that On was agreed to for. With
	// Unpermitted, Grant is the one the service refused.
	Grant string `json:"grant,omitempty"`
	Link  string `json:"link,omitempty"`
	Mode  Mode   `json:"mode"`
	Why   Why    `json:"why,omitempty"`
	// Base is the list this computer and the account last agreed on, and ETag
	// and Generation the ones it came with. The generation is another once the
	// account's list has been deleted and made again.
	Base       string `json:"base,omitempty"`
	ETag       string `json:"etag,omitempty"`
	Generation string `json:"generation,omitempty"`
	// On has either a base or, until the first one, a start.
	Start *start     `json:"start,omitempty"`
	Kept  store.Kept `json:"kept,omitzero"`
	Told  []string   `json:"told,omitempty"`
	// The one thing under way. Send stays beneath an Apply, to be what is
	// under way again if that is given up.
	Send    *sending  `json:"send,omitempty"`
	Apply   *applying `json:"apply,omitempty"`
	Aligned time.Time `json:"last,omitzero"`
}

// sending is an upload that may have been made and has not been answered. Match
// is the ETag it was to replace, "" for a first one.
type sending struct {
	Body  string `json:"body"`
	Match string `json:"match,omitempty"`
}

// applying is a change of the data between its being meant and recorded.
type applying struct {
	Remote     string     `json:"remote"`
	ETag       string     `json:"etag"`
	Generation string     `json:"generation"`
	Kept       store.Kept `json:"kept,omitzero"`
	Before     string     `json:"before"`
	After      string     `json:"after"`
}

// strong is an ETag that tells one version from another.
var strong = regexp.MustCompile(`^"[\x21\x23-\x7e]{1,128}"$`)

// generation is what the service may name one with.
var generation = regexp.MustCompile(`^[\x21-\x2b\x2d-\x7e]{1,128}$`)

func (s state) clone() state {
	s.Kept = store.Kept{Codes: slices.Clone(s.Kept.Codes), Groups: slices.Clone(s.Kept.Groups)}
	s.Told = slices.Clone(s.Told)
	if s.Start != nil {
		v := *s.Start
		s.Start = &v
	}
	if s.Send != nil {
		v := *s.Send
		s.Send = &v
	}
	if s.Apply != nil {
		v := *s.Apply
		s.Apply = &v
	}
	return s
}

func (s state) equal(o state) bool {
	a, _ := json.Marshal(s)
	b, _ := json.Marshal(o)
	return string(a) == string(b)
}

// leave puts s out of On. What a change under way meant to keep is kept too:
// sending it would be worse than holding it back.
func (s *state) leave(mode Mode, why Why) {
	if a := s.Apply; a != nil {
		s.Kept.Codes = union(s.Kept.Codes, a.Kept.Codes)
		s.Kept.Groups = union(s.Kept.Groups, a.Kept.Groups)
	}
	s.Mode, s.Why, s.Grant, s.Link = mode, why, "", ""
	s.Base, s.ETag, s.Generation, s.Start, s.Send, s.Apply = "", "", "", nil, nil, nil
}

func (s *state) commit(remote, etag, generation string, kept store.Kept) {
	s.Base, s.ETag, s.Generation, s.Kept, s.Start, s.Apply = remote, etag, generation, kept, nil, nil
	s.prune()
}

// prune forgets that a code no longer kept was read of.
func (s *state) prune() {
	s.Told = slices.DeleteFunc(s.Told, func(c string) bool { return !slices.Contains(s.Kept.Codes, c) })
}

func union(a, b []string) []string {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(a, v)
		}
	}
	return a
}

// load is the state of dir, and why it cannot be used if it cannot. A file
// that is not there is a state never changed; one that cannot be taken is not.
func load(dir string) (state, Why) {
	empty := state{Version: version}
	b, err := os.ReadFile(filepath.Join(dir, File))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return empty, ""
	case err != nil:
		return empty, Unreadable
	}
	var s state
	switch err := json.Unmarshal(b, &s); {
	case err != nil:
		// A newer version's may not read as this one's.
		var v struct{ Version int }
		if json.Unmarshal(b, &v) == nil && v.Version > version {
			return empty, NewerState
		}
		return empty, Damaged
	case s.Version > version:
		return empty, NewerState
	case !s.sound():
		return empty, Damaged
	}
	return s, ""
}

// whys are the reasons that go with each mode.
var whys = map[Mode][]Why{
	Unasked: {NoReason}, Declined: {NoReason}, Deleted: {NoReason}, On: {NoReason},
	Off:     {NoReason, Deleting, Unsure, Missing},
	Confirm: {Restored, SignedInAgain, Missing, Uncertain, Reopened, Unpermitted, Changed},
}

// sound is whether the parts of s go together.
func (s state) sound() bool {
	list := func(v string) bool { _, err := watch.Decode([]byte(v)); return err == nil }
	switch {
	case s.Version != version:
		return false
	case !slices.Contains(whys[s.Mode], s.Why):
		return false
	case s.Mode != Unasked && s.Account == "":
		return false
	case s.Mode != On:
		return s.Base == "" && s.ETag == "" && s.Generation == "" && s.Start == nil && s.Send == nil && s.Apply == nil
	case (s.Base == "") == (s.Start == nil):
		return false
	}
	if s.Send != nil && !list(s.Send.Body) {
		return false
	}
	if a := s.Apply; a != nil && (!list(a.Remote) || !strong.MatchString(a.ETag) || !generation.MatchString(a.Generation) ||
		a.Before == "" || a.After == "") {
		return false
	}
	named := func(etag, gen string) bool { return strong.MatchString(etag) && generation.MatchString(gen) }
	if s.Start == nil {
		// What was to replace the agreed version names it: one naming none would
		// make a list again where the account has lost it.
		return list(s.Base) && named(s.ETag, s.Generation) && (s.Send == nil || s.Send.Match == s.ETag) &&
			(s.Apply == nil || s.Apply.Generation == s.Generation)
	}
	if s.ETag != "" || s.Generation != "" {
		return false
	}
	switch at := s.Start; at.Cloud {
	case Never:
		return at.ETag == "" && at.Generation == "" && (s.Send == nil || s.Send.Match == "" && s.Apply == nil)
	case Gone:
		return named(at.ETag, at.Generation) && s.Apply == nil && (s.Send == nil || s.Send.Match == at.ETag)
	case Present:
		return named(at.ETag, at.Generation) && s.Send == nil &&
			(s.Apply == nil || s.Apply.Generation == at.Generation)
	}
	return false
}

// Swapped by a test, to fail a write.
var writeFile = store.WriteFile

func save(dir string, s state) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, File), b)
}

func hash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fingerprint tells the four lists that are synced, as they are stored: none
// and empty are the same.
func fingerprint(d store.Data) string {
	list := func(s []string) []string { return append([]string{}, s...) }
	groups := make([]store.Group, len(d.FundGroups))
	for i, g := range d.FundGroups {
		groups[i] = store.Group{Name: g.Name, Codes: list(g.Codes)}
	}
	return hash([]any{list(d.Stocks), groups, list(d.Top), d.Sort})
}
