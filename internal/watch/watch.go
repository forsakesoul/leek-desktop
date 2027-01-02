// Package watch is the watchlist as it is kept for an account: what goes over
// the wire, and how two computers' changes to it are put together. It reads no
// file and makes no request.
package watch

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"leek-desktop/internal/quote"
)

// The most the service keeps for an account. Limit is of the bytes of a list,
// MaxCodes of the codes among the stocks and in every group, a fund once for
// each it is in, and MaxName of the code points of a group's name, trimmed.
const (
	Limit     = 16 << 10
	MaxCodes  = 500
	MaxGroups = 30
	MaxName   = 20
)

const version = 1

var (
	ErrTooBig        = errors.New("watchlist too big")
	ErrTooMany       = errors.New("watchlist has too many codes")
	ErrTooManyGroups = errors.New("watchlist has too many groups")
	ErrNameTooLong   = errors.New("watchlist has a group name too long")
	ErrNewer         = errors.New("watchlist from a newer version")
	ErrInvalid       = errors.New("watchlist not valid")
)

// List is all of a watchlist that is shared. It has no field for a holding, a
// rule or an alias, so that none can be sent.
type List struct {
	Stocks []string
	Top    []string
	Groups []Group
	Sort   string
}

// Group is one group of funds.
type Group struct {
	Name  string   `json:"name"`
	Codes []string `json:"codes"`
}

type wire struct {
	Version int      `json:"version"`
	Stocks  []string `json:"stocks"`
	Top     []string `json:"top"`
	Groups  []Group  `json:"groups"`
	Sort    string   `json:"sort"`
}

// Encode is l as it is sent. A list that breaks a rule or is over what is kept
// is refused whole: leaving something out would delete it on the other
// computers.
func Encode(l List) ([]byte, error) {
	if err := l.check(); err != nil {
		return nil, err
	}
	if err := l.fits(); err != nil {
		return nil, err
	}
	return l.marshal()
}

// Canonical is Encode without the counts, which the service asks only of what
// is saved: a list it already has is read whatever they come to.
func Canonical(l List) ([]byte, error) {
	if err := l.check(); err != nil {
		return nil, err
	}
	return l.marshal()
}

// Check is whether l breaks no rule, however much it holds.
func Check(l List) error { return l.check() }

func (l List) fits() error {
	count, long := len(l.Stocks), false
	for _, g := range l.Groups {
		count += len(g.Codes)
		long = long || utf8.RuneCountInString(key(g.Name)) > MaxName
	}
	switch {
	case count > MaxCodes:
		return ErrTooMany
	case len(l.Groups) > MaxGroups:
		return ErrTooManyGroups
	case long:
		return ErrNameTooLong
	}
	return nil
}

func (l List) marshal() ([]byte, error) {
	w := wire{version, list(l.Stocks), list(l.Top), make([]Group, len(l.Groups)), l.Sort}
	for i, g := range l.Groups {
		w.Groups[i] = Group{g.Name, list(g.Codes)}
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(w); err != nil {
		return nil, err
	}
	out := bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	if len(out) > Limit {
		return nil, ErrTooBig
	}
	return out, nil
}

// list is s, written as [] when empty.
func list(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Decode reads what Encode writes and nothing looser: encoding/json alone would
// take a key in another case, twice or not at all.
func Decode(b []byte) (List, error) {
	if len(b) > Limit {
		return List{}, ErrTooBig
	}
	// Valid is also what rules out a second document after the first.
	if !utf8.Valid(b) || !json.Valid(b) {
		return List{}, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := value(d)
	if err != nil {
		return List{}, err
	}
	top, _ := v.(map[string]any)
	n, _ := top["version"].(json.Number)
	// Asked first: a newer version may well have other keys.
	if s := n.String(); s != "" && s != "0" && s != "1" && strings.Trim(s, "0123456789") == "" {
		return List{}, ErrNewer
	}
	var l List
	var ok [4]bool
	l.Stocks, ok[0] = texts(top["stocks"])
	l.Top, ok[1] = texts(top["top"])
	l.Groups, ok[2] = groups(top["groups"])
	l.Sort, ok[3] = top["sort"].(string)
	if n != "1" || len(top) != 5 || ok != [4]bool{true, true, true, true} {
		return List{}, ErrInvalid
	}
	if err := l.check(); err != nil {
		return List{}, err
	}
	return l, nil
}

// value reads the next value of d, refusing a key an object has already.
func value(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, ErrInvalid
	}
	switch t {
	case json.Delim('{'):
		out := map[string]any{}
		for d.More() {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok {
				return nil, ErrInvalid
			}
			if _, twice := out[key]; twice {
				return nil, ErrInvalid
			}
			if out[key], err = value(d); err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return out, err
	case json.Delim('['):
		out := []any{}
		for d.More() {
			v, err := value(d)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		_, err = d.Token()
		return out, err
	}
	return t, nil
}

func texts(v any) ([]string, bool) {
	a, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(a))
	for i, v := range a {
		if out[i], ok = v.(string); !ok {
			return nil, false
		}
	}
	return out, true
}

func groups(v any) ([]Group, bool) {
	a, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]Group, len(a))
	for i, v := range a {
		g, _ := v.(map[string]any)
		name, named := g["name"].(string)
		codes, listed := texts(g["codes"])
		if len(g) != 2 || !named || !listed {
			return nil, false
		}
		out[i] = Group{name, codes}
	}
	return out, true
}

// fund reports whether code is a fund off the exchange, which is listed in a
// group; anything else is listed among the stocks.
func fund(code string) bool { return len(code) == 6 && strings.Trim(code, "0123456789") == "" }

func (l List) check() error {
	listed := map[string]bool{}
	seen := map[string]bool{}
	for _, c := range l.Stocks {
		if !quote.Valid(c) || fund(c) || seen[c] {
			return ErrInvalid
		}
		seen[c], listed[c] = true, true
	}
	names := map[string]bool{}
	for _, g := range l.Groups {
		name := key(g.Name)
		if name == "" || !utf8.ValidString(g.Name) || strings.ContainsFunc(g.Name, unicode.IsControl) || names[name] {
			return ErrInvalid
		}
		names[name] = true
		in := map[string]bool{}
		for _, c := range g.Codes {
			if !fund(c) || !quote.Valid(c) || in[c] {
				return ErrInvalid
			}
			in[c], listed[c] = true, true
		}
	}
	for i, c := range l.Top {
		if !listed[c] || slices.Contains(l.Top[:i], c) {
			return ErrInvalid
		}
	}
	if l.Sort != "" && l.Sort != "low" && l.Sort != "hand" {
		return ErrInvalid
	}
	return nil
}

// key is what tells one group from another.
func key(name string) string { return strings.TrimSpace(name) }
