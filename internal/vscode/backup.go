package vscode

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

// ErrNotBackup is a file that is no backup of this app, or far too large to
// be one.
var ErrNotBackup = errors.New("不是备份文件")

const (
	maxBackup = 1 << 20
	maxCodes  = 1000
)

// Backup is a backup file, cleaned of what cannot be taken.
type Backup struct {
	Data     store.Data // the lists alone
	SavedAt  time.Time  // zero if the file does not say
	Skipped  []Skip
	BadRules int // rules of no use or of nothing listed
}

// ReadBackup reads the backup at path, which is never written.
func ReadBackup(path string) (Backup, error) {
	f, err := os.Open(path)
	if err != nil {
		return Backup{}, ErrRead
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBackup+1))
	if err != nil {
		return Backup{}, ErrRead
	}
	return ParseBackup(b)
}

// ParseBackup takes a backup, or a copy of the data file, of this version or
// an older one.
func ParseBackup(b []byte) (Backup, error) {
	if len(b) > maxBackup {
		return Backup{}, ErrNotBackup
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	var head struct {
		Version    int             `json:"version"`
		Stocks     json.RawMessage `json:"stocks"`
		FundGroups json.RawMessage `json:"fundGroups"`
		SavedAt    string          `json:"savedAt"`
	}
	if json.Unmarshal(b, &head) != nil || head.Version < 1 || head.Stocks == nil || head.FundGroups == nil {
		return Backup{}, ErrNotBackup
	}
	// A newer version may have shaped the rest otherwise.
	if head.Version > (store.Data{}).Lists().Version {
		return Backup{}, store.ErrNewer
	}
	var d store.Data
	if json.Unmarshal(b, &d) != nil {
		return Backup{}, ErrNotBackup
	}
	n := len(d.Stocks)
	for _, g := range d.FundGroups {
		n += len(g.Codes)
	}
	if n > maxCodes {
		return Backup{}, ErrNotBackup
	}
	out := Backup{}
	out.SavedAt, _ = time.Parse(time.RFC3339, head.SavedAt)
	out.clean(d)
	return out, nil
}

func (b *Backup) skip(c string, r Reason) { b.Skipped = append(b.Skipped, Skip{c, r}) }

func (b *Backup) clean(d store.Data) {
	out := &b.Data
	out.Stocks, out.FundGroups = []string{}, []store.Group{}
	for _, raw := range d.Stocks {
		switch c := code(raw); {
		case c == "" || fundCode(c) != "":
			b.skip(raw, Unrecognized)
		case slices.Contains(out.Stocks, c):
			b.skip(c, Repeated)
		default:
			out.Stocks = append(out.Stocks, c)
		}
	}
	for i, g := range d.FundGroups {
		name := strings.TrimSpace(g.Name)
		if name == "" {
			name = "分组 " + strconv.Itoa(i+1)
		}
		at := slices.IndexFunc(out.FundGroups, func(o store.Group) bool { return o.Name == name })
		if at < 0 {
			at = len(out.FundGroups)
			out.FundGroups = append(out.FundGroups, store.Group{Name: name, Codes: []string{}})
		}
		for _, raw := range g.Codes {
			switch {
			case len(raw) != 6 || fundCode(raw) != raw:
				b.skip(raw, Unrecognized)
			case slices.Contains(out.FundGroups[at].Codes, raw):
				b.skip(raw, Repeated)
			default:
				out.FundGroups[at].Codes = append(out.FundGroups[at].Codes, raw)
			}
		}
	}
	listed := out.Codes()
	for _, c := range slices.Sorted(maps.Keys(d.Holdings)) {
		h := d.Holdings[c]
		switch {
		case !slices.Contains(listed, c):
			b.skip(c, NotListed)
		case !quote.Holdable(c):
			b.skip(c, NotHoldable)
		case !(h.Quantity > 0):
			b.skip(c, NoQuantity)
		case !(h.Cost > 0):
			b.skip(c, NoCost)
		default:
			out.SetHolding(c, h)
		}
	}
	for _, c := range slices.Sorted(maps.Keys(d.Alerts.Rules)) {
		for _, r := range d.Alerts.Rules[c] {
			if !slices.Contains(listed, c) || r.Target == 0 || !r.Change && r.Target < 0 || out.AddRule(c, r) != nil {
				b.BadRules++
			}
		}
	}
	for c, alias := range d.Aliases {
		// One of no use is left for the app to make up anew.
		if slices.Contains(listed, c) {
			_ = out.SetAlias(c, alias)
		}
	}
	once := func(codes []string) (kept []string) {
		for _, c := range codes {
			if slices.Contains(listed, c) && !slices.Contains(kept, c) {
				kept = append(kept, c)
			}
		}
		return kept
	}
	out.Panel, out.Top = once(d.Panel), once(d.Top)
	out.MenuBar = d.MenuBar // SetLists keeps it on something listed
}
