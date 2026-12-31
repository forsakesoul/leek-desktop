// Package review keeps one Markdown review a day in a directory on this
// machine. The user writes them in an editor of their own: the app only makes
// a new one, adds sections at its end, reads and searches. Nothing is sent
// anywhere or logged.
package review

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// No error carries a path, a file name, a text or what the system said: any of
// them may end up in a log that is handed over.
var (
	ErrPlace   = errors.New("review: unsafe place")
	ErrExists  = errors.New("review: already there")
	ErrGone    = errors.New("review: file is gone")
	ErrChanged = errors.New("review: content has changed")
	ErrFormat  = errors.New("review: not UTF-8 text")
	ErrTooBig  = errors.New("review: larger than 1 MiB")
	ErrFence   = errors.New("review: code fence not closed")
	ErrAccess  = errors.New("review: cannot read or write")
	ErrUnsure  = errors.New("review: written but not as meant")
)

const maxSize = 1 << 20

// Library is the reviews under one directory.
type Library struct {
	root  string
	valid func(code string) bool
	mu    sync.Mutex // one write at a time
}

// New is the library at root, which need not be there yet. valid says whether
// a code is one.
func New(root string, valid func(code string) bool) *Library {
	return &Library{root: root, valid: valid}
}

// Stock is an instrument a review has a section on.
type Stock struct{ Name, Code, Gist string }

// Meta is what a list of reviews shows of one.
type Meta struct {
	Key     string // the file name in the root
	Day     string // "2026-12-25", "" when the name has none
	Gist    string
	Stocks  []Stock
	Version string // hash of the content
	Problem error  // why this one cannot be read
}

// Doc is a review with its text.
type Doc struct {
	Meta
	Text string
}

// Section is what is added for one instrument. Note is a whole line or "".
type Section struct{ Name, Code, Note string }

// Hit is a review a search found, with the line it was found in.
type Hit struct{ Key, Line string }

// List reads every review anew, the latest day first and those of no day last.
func (l *Library) List(ctx context.Context) ([]Meta, error) {
	var out []Meta
	err := l.each(ctx, func(key string, b []byte, problem error) {
		m := Meta{Key: key, Day: dayOf(key), Problem: problem}
		if problem == nil {
			m = l.meta(key, b)
		}
		out = append(out, m)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Read is one review.
func (l *Library) Read(key string) (Doc, error) {
	root, err := l.place()
	if err != nil {
		return Doc{}, err
	}
	b, err := load(root, key)
	if err != nil {
		return Doc{}, err
	}
	return Doc{Meta: l.meta(key, b), Text: string(b)}, nil
}

// Search finds query, in any case, in the names and the texts, once a review.
func (l *Library) Search(ctx context.Context, query string) ([]Hit, error) {
	query = strings.ToLower(query)
	if strings.TrimSpace(query) == "" {
		return nil, ctx.Err()
	}
	var out []Hit
	err := l.each(ctx, func(key string, b []byte, problem error) {
		if problem == nil {
			for _, line := range lines(b) {
				if strings.Contains(strings.ToLower(line), query) {
					// A part of the text would hold all of it in memory.
					out = append(out, Hit{key, strings.Clone(line)})
					return
				}
			}
		}
		if strings.Contains(strings.ToLower(key), query) {
			out = append(out, Hit{key, key})
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Create makes the review of day under its standard name and never touches one
// that is there. head is a line under the title, or "".
func (l *Library) Create(day, head string, sections []Section) (string, error) {
	date, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return "", ErrFormat
	}
	add, _, err := l.sections(sections, map[string]bool{}, "\n")
	if err != nil {
		return "", err
	}
	text := "# " + day + " 周" + string([]rune("日一二三四五六")[date.Weekday()]) + " 复盘\n\n"
	if head = oneLine(head); head != "" {
		text += head + "\n\n"
	}
	text += "## 今天整体\n\n\n## 做了什么，为什么\n\n\n## 接下来注意什么\n\n\n教训：\n"
	if add != "" {
		text += "\n" + add
	}
	if len(text) > maxSize {
		return "", ErrTooBig
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	root, err := l.place()
	if err != nil {
		return "", err
	}
	if os.MkdirAll(root, 0o700) != nil {
		return "", ErrAccess
	}
	if root, err = l.place(); err != nil {
		return "", err
	}
	key := day + ".md"
	path := filepath.Join(root, key)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return "", ErrExists
	}
	if err != nil {
		// Windows does not say "exists" of a directory in the way.
		if _, serr := os.Lstat(path); serr == nil {
			return "", ErrExists
		}
		return "", ErrAccess
	}
	n, err := writeTo(f, []byte(text))
	if cerr := f.Close(); err != nil || cerr != nil || n != len(text) {
		// Left as it is: an editor may have put a file of its own there by now.
		return "", ErrUnsure
	}
	return key, nil
}

// Swapped by a test, to fail a write.
var writeTo = (*os.File).Write

// Append adds the sections whose codes the review does not have yet, if it is
// still at version, and returns those codes. No byte already there is touched.
// A write that fails is neither undone nor tried again.
func (l *Library) Append(key, version string, sections []Section) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	root, err := l.place()
	if err != nil {
		return nil, err
	}
	old, err := load(root, key)
	if err != nil {
		return nil, err
	}
	if versionOf(old) != version {
		return nil, ErrChanged
	}
	p := l.parse(old)
	if p.open {
		return nil, ErrFence
	}
	have := map[string]bool{}
	for _, s := range p.stocks {
		have[s.Code] = true
	}
	eol := "\n"
	if strings.Contains(string(old), "\r\n") {
		eol = "\r\n"
	}
	add, added, err := l.sections(sections, have, eol)
	if err != nil || add == "" {
		return nil, err
	}
	switch text := string(old); {
	case text == "" || strings.HasSuffix(text, "\n\n") || strings.HasSuffix(text, "\n\r\n"):
	case strings.HasSuffix(text, "\n"):
		add = eol + add
	default:
		add = eol + eol + add
	}
	if len(old)+len(add) > maxSize {
		return nil, ErrTooBig
	}

	path := filepath.Join(root, key)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0) // never makes one
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrGone
	}
	if err != nil {
		return nil, ErrAccess
	}
	n, err := writeTo(f, []byte(add))
	cerr := f.Close()
	if err != nil && n <= 0 {
		return nil, ErrAccess
	}
	if err != nil || cerr != nil || n != len(add) {
		return nil, ErrUnsure
	}
	if now, err := load(root, key); err != nil || string(now) != string(old)+add {
		return nil, ErrUnsure
	}
	return added, nil
}

// Path is where a review is, checked again, for opening, showing and trashing.
func (l *Library) Path(key string) (string, error) {
	root, err := l.place()
	if err != nil {
		return "", err
	}
	if err := stat(root, key); err != nil {
		return "", err
	}
	return filepath.Join(root, key), nil
}

// sections writes out those not in have, each code once.
func (l *Library) sections(in []Section, have map[string]bool, eol string) (text string, codes []string, err error) {
	var b []string
	for _, s := range in {
		if have[s.Code] {
			continue
		}
		// One that does not parse back would be added again and again.
		if !l.valid(s.Code) || strings.ContainsFunc(s.Code, unicode.IsSpace) {
			return "", nil, ErrFormat
		}
		have[s.Code] = true
		codes = append(codes, s.Code)
		name := oneLine(s.Name)
		if name == "" {
			name = s.Code
		}
		if len(b) > 0 {
			b = append(b, "")
		}
		b = append(b, "## "+name+" "+s.Code, "")
		if note := oneLine(s.Note); note != "" {
			b = append(b, note, "")
		}
		b = append(b, "想法：", "", "什么情况说明我错了：")
	}
	if len(b) == 0 {
		return "", nil, nil
	}
	return strings.Join(b, eol) + eol, codes, nil
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s))
}

// each gives fn every review in the order of the list.
func (l *Library) each(ctx context.Context, fn func(key string, b []byte, problem error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := l.place()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrAccess
	}
	var keys []string
	for _, e := range entries {
		if e.Type().IsRegular() && isKey(e.Name()) {
			keys = append(keys, e.Name())
		}
	}
	slices.SortFunc(keys, compareKeys)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := load(root, key)
		if errors.Is(err, ErrGone) {
			continue // since the directory was read
		}
		fn(key, b, err)
	}
	return nil
}

// compareKeys puts the latest day first, the standard name before the others
// of a day, and names without a day last.
func compareKeys(a, b string) int {
	da, db := dayOf(a), dayOf(b)
	if c := strings.Compare(db, da); c != 0 {
		return c
	}
	if sa, sb := strings.EqualFold(a, da+".md"), strings.EqualFold(b, db+".md"); sa != sb {
		if sa {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func dayOf(key string) string {
	if len(key) <= 10 {
		return ""
	}
	if _, err := time.Parse(time.DateOnly, key[:10]); err != nil {
		return ""
	}
	if r, _ := utf8.DecodeRuneInString(key[10:]); unicode.IsDigit(r) {
		return ""
	}
	return key[:10]
}

// isKey says whether key is the name of a Markdown file and nothing more.
func isKey(key string) bool {
	if strings.ContainsAny(key, "/\\\x00") || runtime.GOOS == "windows" && strings.Contains(key, ":") {
		return false
	}
	return strings.EqualFold(filepath.Ext(key), ".md")
}

// stat says why key is not a file to read, if it is not.
func stat(root, key string) error {
	if !isKey(key) {
		return ErrGone
	}
	switch fi, err := os.Lstat(filepath.Join(root, key)); {
	case errors.Is(err, fs.ErrNotExist):
		return ErrGone
	case err != nil:
		return ErrAccess
	case !fi.Mode().IsRegular():
		return ErrPlace
	}
	return nil
}

func load(root, key string) ([]byte, error) {
	if err := stat(root, key); err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(root, key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrGone
	}
	if err != nil {
		return nil, ErrAccess
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	switch {
	case err != nil:
		return nil, ErrAccess
	case len(b) > maxSize:
		return nil, ErrTooBig
	case !utf8.Valid(b) || slices.Contains(b, 0):
		return nil, ErrFormat
	}
	return b, nil
}

func versionOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
