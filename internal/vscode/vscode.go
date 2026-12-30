// Package vscode reads what the LeekHub.leek-fund extension keeps in VS
// Code's settings. It only reads.
package vscode

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"leek-desktop/internal/quote"
	"leek-desktop/internal/store"
)

var (
	ErrRead    = errors.New("读不了这个文件")
	ErrSyntax  = errors.New("不是能识别的配置文件")
	ErrNothing = errors.New("文件里没有找到插件的设置")
)

// Reason is why something was left behind.
type Reason int

const (
	Unrecognized Reason = iota
	Repeated
	SoldOut
	NotHoldable
	NoCost
	NoQuantity
	NotListed
)

type Skip struct {
	Code   string
	Reason Reason
}

// Plan is what a file holds. A part whose key is missing is not there to
// replace what there is: the extension was running on its own defaults.
type Plan struct {
	Stocks    []string
	Groups    []store.Group
	StockHeld map[string]store.Holding
	FundHeld  map[string]store.Holding
	Alerts    store.Alerts
	MenuBar   string

	HasStocks, HasFunds, HasStockHeld, HasFundHeld, HasAlerts bool
	// Newer is a layout of holdings this cannot read, of version 4 on.
	Newer   bool
	Skipped []Skip
}

// DefaultPath is where VS Code keeps the settings of the user.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Code", "User", "settings.json")
}

// Load reads the file at path.
func Load(path string) (Plan, error) {
	f, err := os.Open(path)
	if err != nil {
		return Plan{}, ErrRead
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil {
		return Plan{}, ErrRead
	}
	return Parse(b)
}

func Parse(b []byte) (Plan, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(plain(bytes.TrimPrefix(b, []byte("\ufeff"))), &all); err != nil {
		return Plan{}, ErrSyntax
	}
	p := Plan{StockHeld: map[string]store.Holding{}, FundHeld: map[string]store.Holding{}}
	found := false
	// value decodes a key of the extension. null is as good as missing.
	value := func(key string) (any, bool) {
		var v any
		d := json.NewDecoder(bytes.NewReader(all["leek-fund."+key]))
		d.UseNumber()
		if d.Decode(&v) != nil || v == nil {
			return nil, false
		}
		found = true
		return v, true
	}
	if v, ok := value("stocks"); ok {
		p.HasStocks = true
		p.stocks(v)
	}
	if v, ok := value("funds"); ok {
		p.HasFunds = true
		names, _ := value("fundGroups")
		p.funds(v, names)
	}
	if v, ok := value("stockPrice"); ok {
		p.HasStockHeld = true
		p.stockHeld(v)
	}
	if v, ok := value("fundAmount"); ok {
		p.HasFundHeld = true
		p.fundHeld(v)
	}
	remind, hasRemind := value("stocksRemind")
	on, hasSwitch := value("stockRemindSwitch")
	// The switch alone replaces no rules.
	if hasRemind {
		p.HasAlerts = true
		m, _ := remind.(map[string]any)
		// The extension has it on unless it is turned off.
		p.Alerts = store.Alerts{Off: hasSwitch && (text(on) == "0" || on == false), Rules: store.PluginRules(m)}
	}
	if v, ok := value("statusBarStock"); ok {
		if list, _ := v.([]any); len(list) > 0 {
			p.MenuBar = code(list[0])
		}
	}
	for _, key := range []string{"stockPortfolio", "fundPortfolio", "holdingsLedger"} {
		if _, ok := value(key); ok {
			p.Newer = true
		}
	}
	if !found {
		return Plan{}, ErrNothing
	}
	return p, nil
}

func text(v any) string {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	}
	return ""
}

// num is a positive number, or 0. Amounts may have been saved as strings.
func num(v any) float64 {
	n, err := strconv.ParseFloat(strings.ReplaceAll(text(v), ",", ""), 64)
	if err != nil || !(n > 0) || math.IsInf(n, 1) {
		return 0
	}
	return n
}

// code is a stock code as this app writes it, or "".
func code(v any) string {
	c := text(v)
	if f := quote.Futures(c); f != "" {
		return f
	}
	if quote.Valid(c) {
		return c
	}
	return ""
}

func fundCode(v any) string {
	c := text(v)
	if c == "" || len(c) > 6 || strings.Trim(c, "0123456789") != "" {
		return ""
	}
	return strings.Repeat("0", 6-len(c)) + c // saved as a number, it lost them
}

func (p *Plan) skip(c string, r Reason) { p.Skipped = append(p.Skipped, Skip{c, r}) }

func (p *Plan) stocks(v any) {
	if list, ok := v.([]any); ok { // old versions nested them
		for _, item := range list {
			p.stocks(item)
		}
		return
	}
	switch c := code(v); {
	case c == "" || fundCode(c) != "":
		p.skip(text(v), Unrecognized)
	case slices.Contains(p.Stocks, c):
		p.skip(c, Repeated)
	default:
		p.Stocks = append(p.Stocks, c)
	}
}

func (p *Plan) funds(v, names any) {
	list, _ := v.([]any)
	if len(list) > 0 {
		if _, nested := list[0].([]any); !nested {
			list = []any{list} // one group, from before there were several
		}
	}
	given, _ := names.([]any)
	for i, item := range list {
		name := ""
		if i < len(given) {
			name = text(given[i])
		}
		if name == "" {
			name = "分组 " + strconv.Itoa(i+1)
		}
		for n, base := 2, name; slices.ContainsFunc(p.Groups, func(g store.Group) bool { return g.Name == name }); n++ {
			name = base + " " + strconv.Itoa(n)
		}
		g := store.Group{Name: name, Codes: []string{}}
		codes, _ := item.([]any)
		for _, raw := range codes {
			switch c := fundCode(raw); {
			case c == "":
				p.skip(text(raw), Unrecognized)
			case slices.Contains(g.Codes, c):
				p.skip(c, Repeated)
			default:
				g.Codes = append(g.Codes, c)
			}
		}
		p.Groups = append(p.Groups, g)
	}
}

// sorted goes through an object in a fixed order.
func sorted(v any, do func(key string, item map[string]any)) {
	m, _ := v.(map[string]any)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if item, ok := m[k].(map[string]any); ok {
			do(k, item)
		}
	}
}

func (p *Plan) stockHeld(v any) {
	sorted(v, func(key string, item map[string]any) {
		c := code(key)
		quantity, cost := num(item["amount"]), num(item["unitPrice"])
		sold, _ := item["isSellOut"].(bool)
		switch {
		case sold:
			p.skip(key, SoldOut)
		case quantity == 0: // the extension lists every stock, held or not
		case c == "":
			p.skip(key, Unrecognized)
		case !quote.Holdable(c):
			p.skip(c, NotHoldable)
		case cost == 0:
			p.skip(c, NoCost)
		default:
			p.StockHeld[c] = store.Holding{Quantity: quantity, Cost: cost}
		}
	})
}

func (p *Plan) fundHeld(v any) {
	sorted(v, func(key string, item map[string]any) {
		c := fundCode(key)
		shares, amount := num(item["shares"]), num(item["amount"])
		cost := num(item["unitPrice"])
		if shares == 0 && amount == 0 {
			return
		}
		// Old records have no shares: the amount at the net value saved with it.
		if nav := num(item["price"]); shares == 0 && nav > 0 {
			shares = math.Round(amount/nav*100) / 100
		}
		switch {
		case c == "":
			p.skip(key, Unrecognized)
		case shares == 0:
			p.skip(c, NoQuantity)
		case cost == 0:
			p.skip(c, NoCost)
		default:
			p.FundHeld[c] = store.Holding{Quantity: shares, Cost: cost}
		}
	})
}

// AlertCount is how many rules there are.
func (p Plan) AlertCount() (n int) {
	for _, rules := range p.Alerts.Rules {
		n += len(rules)
	}
	return n
}

// Funds is how many different funds are listed.
func (p Plan) Funds() int {
	d := store.Data{FundGroups: p.Groups}
	return len(d.Codes())
}

// Apply replaces in d each part the file has. holdings is whether to take
// those too. A holding stays only for a code still listed.
func (p Plan) Apply(d *store.Data, holdings bool) {
	if p.HasStocks {
		// The extension has no coins, so it has no say on those listed here.
		var coins []string
		for _, c := range d.Stocks {
			if quote.IsCoin(c) && !slices.Contains(p.Stocks, c) {
				coins = append(coins, c)
			}
		}
		d.Stocks = append(slices.Clone(p.Stocks), coins...)
	}
	if p.HasFunds {
		d.FundGroups = store.Data{FundGroups: p.Groups}.Clone().FundGroups
	}
	if p.HasAlerts {
		d.Alerts = store.Data{Alerts: p.Alerts}.Clone().Alerts
	}
	listed := d.Codes()
	if holdings {
		for c := range d.Holdings {
			isFund := fundCode(c) == c
			if isFund && p.HasFundHeld || !isFund && p.HasStockHeld {
				delete(d.Holdings, c)
			}
		}
		for _, part := range []map[string]store.Holding{p.StockHeld, p.FundHeld} {
			for c, h := range part {
				d.SetHolding(c, h)
			}
		}
	}
	for c := range d.Holdings {
		if !slices.Contains(listed, c) {
			delete(d.Holdings, c)
		}
	}
	for c := range d.Alerts.Rules {
		if !slices.Contains(listed, c) {
			delete(d.Alerts.Rules, c)
		}
	}
	unlisted := func(c string) bool { return !slices.Contains(listed, c) }
	d.Panel = slices.DeleteFunc(d.Panel, unlisted)
	d.Top = slices.DeleteFunc(d.Top, unlisted)
	if slices.Contains(listed, p.MenuBar) {
		d.MenuBar = p.MenuBar
	} else if !slices.Contains(listed, d.MenuBar) {
		d.MenuBar = ""
		if len(listed) > 0 {
			d.MenuBar = listed[0]
		}
	}
}

// Lost counts what there is now that applying would leave out for good:
// holdings, and alert rules.
func (p Plan) Lost(d store.Data, holdings bool) (held, rules int) {
	after := d.Clone()
	p.Apply(&after, holdings)
	for c := range d.Holdings {
		if _, ok := after.Holdings[c]; !ok {
			held++
		}
	}
	for c, list := range d.Alerts.Rules {
		for _, r := range list {
			if !slices.Contains(after.Alerts.Rules[c], r) {
				rules++
			}
		}
	}
	return held, rules
}

// Unlisted adds to Skipped the holdings that have nothing to belong to,
// given what would be listed after applying to d.
func (p *Plan) Unlisted(d store.Data) {
	after := d.Clone()
	p.Apply(&after, false)
	listed := after.Codes()
	for _, c := range slices.Sorted(maps.Keys(p.Alerts.Rules)) {
		if !slices.Contains(listed, c) {
			p.skip(c, NotListed)
			delete(p.Alerts.Rules, c)
		}
	}
	for _, part := range []map[string]store.Holding{p.StockHeld, p.FundHeld} {
		for c := range part {
			if !slices.Contains(listed, c) {
				p.skip(c, NotListed)
				delete(part, c)
			}
		}
	}
}
