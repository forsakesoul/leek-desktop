// Package store keeps what the user chose in one JSON file.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const version = 4 // 2 gave holdings a shape, 3 alerts, 4 the hint

// What went wrong, for the views to say in their own words.
var (
	ErrUnreadable = errors.New("读不了数据文件")
	ErrDamaged    = errors.New("数据文件已损坏，原文件保留不动")
	ErrNewer      = errors.New("数据文件来自更新的版本，原文件保留不动")
	ErrMissing    = errors.New("数据文件不见了，还有上一份备份")
	ErrDuplicate  = errors.New("已在列表中")
	ErrNoGroup    = errors.New("分组不存在")
	ErrGroupName  = errors.New("分组名不能为空")
	ErrSameName   = errors.New("已有同名分组")
	ErrNotEmpty   = errors.New("只能删除空分组")
	ErrAlias      = errors.New("别名只能用 1 到 16 个小写字母、数字和 . _ -")
	ErrHolding    = errors.New("数量和成本都要填大于 0 的数字")
	ErrRule       = errors.New("价格要大于 0，涨跌幅填带正负号的非 0 数字")

	// An alias stays plain ASCII, so that it cannot give a name away.
	aliasForm = regexp.MustCompile(`^[a-z0-9._-]{1,16}$`)
)

type Group struct {
	Name  string   `json:"name"`
	Codes []string `json:"codes"`
}

type Data struct {
	Version    int      `json:"version"`
	Stocks     []string `json:"stocks"`
	FundGroups []Group  `json:"fundGroups"`
	MenuBar    string   `json:"menuBar"`
	// Aliases is what a code is called while veiled, after its market.
	Aliases map[string]string `json:"aliases,omitempty"`
	// The zero value of each setting is its default.
	Plain       bool   `json:"plain,omitempty"`       // not veiled
	Hint        bool   `json:"hint,omitempty"`        // the first run's is still to be read
	Unprotected bool   `json:"unprotected,omitempty"` // shows in screenshots
	HideKey     string `json:"hideKey,omitempty"`
	LookKey     string `json:"lookKey,omitempty"`
	ShowKey     string `json:"showKey,omitempty"`
	Theme       string `json:"theme,omitempty"`
	Mode        string `json:"mode,omitempty"` // "light", "dark" or the system's
	Pinned      bool   `json:"pinned,omitempty"`
	// NoUpdateCheck turns off the daily look for a new version.
	NoUpdateCheck bool `json:"noUpdateCheck,omitempty"`
	// Fade is how much of the floating panel shows through, in percent. A
	// pointer: 0 is solid, and none is the default.
	Fade *int `json:"fade,omitempty"`
	// Holdings is by code: one for a fund listed in several groups.
	Holdings map[string]Holding `json:"holdings,omitempty"`
	Alerts   Alerts             `json:"alerts,omitzero"`
	// Panel is what the floating and the small panel show, all if none.
	Panel []string `json:"panel,omitempty"`
	// Top is listed before the rest, by code: a fund in several groups is in
	// each of them.
	Top         []string `json:"top,omitempty"`
	Sort        string   `json:"sort,omitempty"`        // "low" first, by "hand", or high first
	QuietClosed bool     `json:"quietClosed,omitempty"` // the icon alone while the market is closed
	PrevKey     string   `json:"prevKey,omitempty"`
	NextKey     string   `json:"nextKey,omitempty"`
	Tones       string   `json:"tones,omitempty"` // "green" for a rise, "none", or red
	NoChart     bool     `json:"noChart,omitempty"`
	NoMarket    bool     `json:"noMarket,omitempty"`   // without the indexes above the list
	ReviewTold  bool     `json:"reviewTold,omitempty"` // where reviews are kept has been said
	// Fresh marks a new install whose lists have never been saved changed.
	Fresh bool `json:"fresh,omitempty"`
	// Link ties the data to the state of the sync. Data put in its place, from
	// a backup or the like, is written without it.
	Link string `json:"link,omitempty"`
}

const (
	DefaultFade = 20
	MaxFade     = 60
)

// Faded is Fade within its range.
func (d Data) Faded() int {
	if d.Fade == nil {
		return DefaultFade
	}
	return min(max(*d.Fade, 0), MaxFade)
}

// Holding is what is owned of a stock or a fund.
type Holding struct {
	Quantity float64 `json:"quantity"` // shares
	Cost     float64 `json:"cost"`     // of one, in its currency
}

// ParseHolding reads the two fields a holding is typed into.
func ParseHolding(quantity, cost string) (Holding, error) {
	number := func(s string) float64 {
		v, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
		if err != nil || !(v > 0) || math.IsInf(v, 1) {
			return 0
		}
		return v
	}
	h := Holding{number(quantity), number(cost)}
	if h.Quantity == 0 || h.Cost == 0 {
		return Holding{}, ErrHolding
	}
	return h, nil
}

// SetHolding records h for code, or forgets the holding if h is zero. A coin
// is shown for its price and never held.
func (d *Data) SetHolding(code string, h Holding) {
	if h == (Holding{}) || strings.HasPrefix(code, "cc_") {
		delete(d.Holdings, code)
		return
	}
	if d.Holdings == nil {
		d.Holdings = map[string]Holding{}
	}
	d.Holdings[code] = h
}

func defaults() Data {
	return Data{
		Version:    version,
		Stocks:     []string{"sh600519", "sh000001", "sh510300", "bj920047", "hk00700", "usr_aapl", "nf_IF0", "hf_CL"},
		FundGroups: []Group{{Name: "默认", Codes: []string{"110022"}}},
		MenuBar:    "sh600519",
	}
}

// Store is the data of one directory. It is not safe for concurrent use.
type Store struct {
	Data
	dir string
	// Broken says why the file is left as it is, and nothing can be saved.
	Broken error
}

// Dir is where the data is kept.
func (s *Store) Dir() string { return s.dir }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

// Open reads the data of dir. Without any it starts with the defaults. A
// file it cannot take is left as it is, with nothing listed: anything added
// then would be lost.
func Open(dir string) *Store {
	s := &Store{Data: defaults(), dir: dir}
	d, err := s.read("data.json")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A backup alone is no first run: something went wrong.
		if _, err := os.Stat(s.Backup()); !errors.Is(err, fs.ErrNotExist) {
			s.Data, s.Broken = Data{Version: version}, ErrMissing
		} else {
			// Whoever is new has to see what this is before it is veiled.
			s.Plain, s.Hint, s.Fresh = true, true, true
		}
	case err != nil:
		s.Data, s.Broken = Data{Version: version}, err
	default:
		s.Data = d
	}
	return s
}

func (s *Store) read(name string) (Data, error) {
	var d Data
	b, err := os.ReadFile(s.path(name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return d, err
	case err != nil:
		return d, fmt.Errorf("%w：%w", ErrUnreadable, err)
	}
	switch err := json.Unmarshal(b, &d); {
	case err != nil || d.Version < 1:
		return d, ErrDamaged
	case d.Version > version:
		return d, ErrNewer
	}
	d.Version = version // as it will be written
	return d, nil
}

// Backup is where the copy of the file before the last change is kept.
func (s *Store) Backup() string { return s.path("data.json.bak") }

// Restorable reports whether to offer that copy: the file is damaged or
// gone, and the copy reads. A newer version's file is not to be traded for
// an older one.
func (s *Store) Restorable() bool {
	if !errors.Is(s.Broken, ErrDamaged) && !errors.Is(s.Broken, ErrMissing) {
		return false
	}
	_, err := s.read("data.json.bak")
	return err == nil
}

// Restore takes the backup for the data, keeping the file it replaces. What it
// writes has no Link.
func (s *Store) Restore() error {
	d, err := s.read("data.json.bak")
	if err != nil {
		return err
	}
	b, err := os.ReadFile(s.Backup())
	if err != nil {
		return err
	}
	// Written as it is where that will do: never first with the Link and then
	// without.
	if d.Link != "" {
		d.Link = ""
		if b, err = json.MarshalIndent(d, "", "  "); err != nil {
			return err
		}
	}
	// Copied, not moved: the file is replaced in one step or not at all.
	switch bad, err := os.ReadFile(s.path("data.json")); {
	case err == nil:
		if err := s.write("data.json.damaged-"+time.Now().Format("20060102-150405"), bad); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := s.write("data.json", b); err != nil {
		return err
	}
	s.Data, s.Broken = d, nil
	return nil
}

// Save writes the data beside the file and renames it over, keeping the
// file it replaces as .bak.
func (s *Store) Save() error {
	if s.Broken != nil {
		return s.Broken
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	// Changed once is changed, even if it is later changed back.
	s.Fresh = s.Fresh && s.listsDefaults()
	b, err := json.MarshalIndent(s.Data, "", "  ")
	if err != nil {
		return err
	}
	switch old, err := os.ReadFile(s.path("data.json")); {
	case err == nil:
		if err := s.write("data.json.bak", old); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return s.write("data.json", b)
}

// Swap puts what edit makes of the data in its place and saves it, or leaves
// all as it was. No copy is kept aside.
func (s *Store) Swap(edit func(*Data)) error {
	if s.Broken != nil {
		return s.Broken
	}
	old := s.Data
	next := old.Clone()
	edit(&next)
	s.Data = next
	if err := s.Save(); err != nil {
		s.Data = old
		return err
	}
	return nil
}

func (s *Store) write(name string, b []byte) error { return WriteFile(s.path(name), b) }

// SinaDown is whether Sina was unreachable last time. It has its own file
// so that a flaky network does not keep rewriting the data.
func (s *Store) SinaDown() bool {
	_, err := os.Stat(s.path("sina-down"))
	return err == nil
}

// SetSinaDown is a hint only: losing it costs one 5 second wait.
func (s *Store) SetSinaDown(down bool) {
	if !down {
		_ = os.Remove(s.path("sina-down"))
	} else if os.MkdirAll(s.dir, 0o700) == nil {
		_ = os.WriteFile(s.path("sina-down"), nil, 0o600)
	}
}

// Clone shares no slice, map or pointer with d.
func (d Data) Clone() Data {
	if d.Fade != nil {
		fade := *d.Fade
		d.Fade = &fade
	}
	d.Aliases = maps.Clone(d.Aliases)
	d.Holdings = maps.Clone(d.Holdings)
	d.Alerts.Rules = maps.Clone(d.Alerts.Rules)
	for code, rules := range d.Alerts.Rules {
		d.Alerts.Rules[code] = slices.Clone(rules)
	}
	d.Stocks = slices.Clone(d.Stocks)
	d.Panel = slices.Clone(d.Panel)
	d.Top = slices.Clone(d.Top)
	d.FundGroups = slices.Clone(d.FundGroups)
	for i := range d.FundGroups {
		d.FundGroups[i].Codes = slices.Clone(d.FundGroups[i].Codes)
	}
	return d
}

// Codes is every instrument once: the stocks, then the funds.
func (d *Data) Codes() []string {
	out := slices.Clone(d.Stocks)
	for _, g := range d.FundGroups {
		for _, c := range g.Codes {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}

// PanelCodes is the codes of Panel in the order they are listed, or every
// code if none of them is.
func (d *Data) PanelCodes() []string {
	all := d.Codes()
	picked := slices.DeleteFunc(slices.Clone(all), func(c string) bool { return !slices.Contains(d.Panel, c) })
	if len(picked) == 0 {
		return all
	}
	return picked
}

// drop forgets the holding, rules and places in Panel and Top of a code
// no longer listed anywhere.
func (d *Data) drop(code string) {
	if !slices.Contains(d.Codes(), code) {
		delete(d.Holdings, code)
		delete(d.Alerts.Rules, code)
		d.Panel = slices.DeleteFunc(d.Panel, func(c string) bool { return c == code })
		d.Top = slices.DeleteFunc(d.Top, func(c string) bool { return c == code })
	}
}

// ReadCache reads into v what WriteCache kept under name. Losing it costs a
// fetch, so there is no more to say than whether it is there.
func (s *Store) ReadCache(name string, v any) bool {
	b, err := os.ReadFile(s.path(name))
	return err == nil && json.Unmarshal(b, v) == nil
}

func (s *Store) WriteCache(name string, v any) error {
	b, err := json.Marshal(v)
	if err == nil {
		err = os.MkdirAll(s.dir, 0o700)
	}
	if err != nil {
		return err
	}
	return s.write(name, b)
}

// fixMenuBar keeps the menu bar on something listed.
func (d *Data) fixMenuBar() {
	codes := d.Codes()
	if !slices.Contains(codes, d.MenuBar) {
		d.MenuBar = ""
		if len(codes) > 0 {
			d.MenuBar = codes[0]
		}
	}
}

func (d *Data) AddStock(code string) error {
	if slices.Contains(d.Stocks, code) {
		return ErrDuplicate
	}
	d.Stocks = append(d.Stocks, code)
	d.fixMenuBar()
	return nil
}

func (d *Data) RemoveStock(code string) {
	d.Stocks = slices.DeleteFunc(d.Stocks, func(c string) bool { return c == code })
	d.drop(code)
	d.fixMenuBar()
}

func (d *Data) group(g int) (*Group, error) {
	if g < 0 || g >= len(d.FundGroups) {
		return nil, ErrNoGroup
	}
	return &d.FundGroups[g], nil
}

func (d *Data) AddFund(g int, code string) error {
	group, err := d.group(g)
	if err != nil {
		return err
	}
	if slices.Contains(group.Codes, code) {
		return ErrDuplicate
	}
	group.Codes = append(group.Codes, code)
	d.fixMenuBar()
	return nil
}

func (d *Data) RemoveFund(g int, code string) error {
	group, err := d.group(g)
	if err != nil {
		return err
	}
	group.Codes = slices.DeleteFunc(group.Codes, func(c string) bool { return c == code })
	d.drop(code)
	d.fixMenuBar()
	return nil
}

func (d *Data) groupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrGroupName
	}
	if slices.ContainsFunc(d.FundGroups, func(g Group) bool { return strings.TrimSpace(g.Name) == name }) {
		return "", ErrSameName
	}
	return name, nil
}

func (d *Data) AddGroup(name string) error {
	name, err := d.groupName(name)
	if err == nil {
		d.FundGroups = append(d.FundGroups, Group{Name: name, Codes: []string{}})
	}
	return err
}

func (d *Data) RenameGroup(g int, name string) error {
	group, err := d.group(g)
	if err != nil {
		return err
	}
	name, err = d.groupName(name)
	if err == nil {
		group.Name = name
	}
	return err
}

// RemoveGroup removes an empty group.
func (d *Data) RemoveGroup(g int) error {
	group, err := d.group(g)
	if err != nil {
		return err
	}
	if len(group.Codes) > 0 {
		return ErrNotEmpty
	}
	d.FundGroups = slices.Delete(d.FundGroups, g, g+1)
	return nil
}

// SetAlias names code, or forgets its name if alias is empty.
func (d *Data) SetAlias(code, alias string) error {
	alias = strings.ToLower(strings.TrimSpace(alias))
	if alias == "" {
		delete(d.Aliases, code)
		return nil
	}
	if !aliasForm.MatchString(alias) {
		return ErrAlias
	}
	if d.Aliases == nil {
		d.Aliases = map[string]string{}
	}
	d.Aliases[code] = alias
	return nil
}

// Reorder moves rows of shown, a subset of all in its order, to before
// index to, and fills the places shown had in all with the new order, so
// that what is not shown stays put.
func Reorder(all, shown []string, rows []int, to int) []string {
	var moved, rest []string
	at := 0
	for i, c := range shown {
		switch {
		case slices.Contains(rows, i):
			moved = append(moved, c)
		default:
			rest = append(rest, c)
			if i < to {
				at++
			}
		}
	}
	order := slices.Insert(rest, at, moved...)
	out := slices.Clone(all)
	for i, c := range out {
		if slices.Contains(shown, c) {
			out[i], order = order[0], order[1:]
		}
	}
	return out
}
