package quote

import "strings"

// Holdable reports whether code can be held: futures need a multiplier
// there is none of here, an index cannot be bought, and coins are for their
// price alone.
func Holdable(code string) bool {
	if !Valid(code) || IsCoin(code) {
		return false
	}
	switch {
	case hasAnyPrefix(code, "nf_", "hf_", "sh000", "sz399", "bj899"):
		return false
	case code == "usr_ixic", code == "usr_dji", code == "usr_inx":
		return false
	case strings.HasPrefix(code, "hk"):
		return strings.Trim(code[2:], "0123456789") == ""
	}
	return true
}
