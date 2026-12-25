package store

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"leek-desktop/internal/quote"
)

// Rule is one condition to be told of.
type Rule struct {
	Change bool    `json:"change,omitempty"` // of the percentage, else of the price
	Below  bool    `json:"below,omitempty"`  // on falling to Target, else on rising
	Target float64 `json:"target"`
}

// Alerts is the rules of each code and the switch over all of them.
type Alerts struct {
	Off   bool              `json:"off,omitempty"`
	Rules map[string][]Rule `json:"rules,omitempty"`
}

// UnmarshalJSON also takes what version 2 stored: the extension's own form.
func (a *Alerts) UnmarshalJSON(b []byte) error {
	type current Alerts
	var v struct {
		current
		On     *bool          `json:"on"`
		Stocks map[string]any `json:"stocks"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*a = Alerts(v.current)
	if v.On != nil || v.Stocks != nil {
		a.Off = v.On != nil && !*v.On
		a.Rules = PluginRules(v.Stocks)
	}
	return nil
}

// PluginRules reads the extension's stocksRemind: by code, lists of prices
// and percentages whose sign gives the direction. What it cannot read, or
// is 0, is left out.
func PluginRules(remind map[string]any) map[string][]Rule {
	out := map[string][]Rule{}
	for key, v := range remind {
		code := quote.Futures(key)
		if code == "" {
			code = key
		}
		item, _ := v.(map[string]any)
		if !quote.Valid(code) {
			continue
		}
		for _, kind := range []string{"price", "percent"} {
			list, _ := item[kind].([]any)
			for _, raw := range list {
				n, ok := raw.(float64)
				switch s := raw.(type) {
				case string:
					var err error
					n, err = strconv.ParseFloat(strings.TrimSpace(s), 64)
					ok = err == nil
				case json.Number:
					var err error
					n, err = s.Float64()
					ok = err == nil
				}
				if !ok || n == 0 || math.IsNaN(n) || math.IsInf(n, 0) {
					continue
				}
				r := Rule{Change: kind == "percent", Below: n < 0, Target: n}
				if !r.Change {
					r.Target = math.Abs(n)
				}
				if !slices.Contains(out[code], r) {
					out[code] = append(out[code], r)
				}
			}
		}
	}
	return out
}

// ParseRule reads the value typed for a rule. A price is above 0; a
// percentage carries its own sign.
func ParseRule(change, below bool, value string) (Rule, error) {
	n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "%")), ",", ""), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n == 0 || !change && n < 0 {
		return Rule{}, ErrRule
	}
	return Rule{Change: change, Below: below, Target: n}, nil
}

func (d *Data) AddRule(code string, r Rule) error {
	if slices.Contains(d.Alerts.Rules[code], r) {
		return ErrDuplicate
	}
	if d.Alerts.Rules == nil {
		d.Alerts.Rules = map[string][]Rule{}
	}
	d.Alerts.Rules[code] = append(d.Alerts.Rules[code], r)
	return nil
}

func (d *Data) RemoveRule(code string, r Rule) {
	rules := slices.DeleteFunc(slices.Clone(d.Alerts.Rules[code]), func(o Rule) bool { return o == r })
	if len(rules) == 0 {
		delete(d.Alerts.Rules, code)
		return
	}
	d.Alerts.Rules[code] = rules
}
