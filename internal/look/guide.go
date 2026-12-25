package look

import "leek-desktop/internal/quote"

// What explains the veiled look to whoever is not in it. Every word of the
// table is the one the looks themselves use.

// Hint is the once-only line of a first run.
func (l Look) Hint(key string) string {
	return "按 " + key + " 伪装成服务监控，再按一次切回"
}

func (l Look) Dismiss() string { return "知道了" }

// VeiledName says what code goes by while veiled.
func (l Look) VeiledName(code, alias string) string { return "伪装时叫 " + Alias(code, alias) }

func (l Look) Comparison() (title, real, veiled string) {
	return "伪装对照", "真实说法", "伪装说法"
}

// Pairs is each word as it reads plain and veiled.
func Pairs() [][2]string {
	sample := quote.Quote{Code: "sh600000", Price: 10.5, Percent: 0.31, Decimals: 2}
	var out [][2]string
	add := func(say func(Look) string) {
		out = append(out, [2]string{say(Look{}), say(Look{Veiled: true})})
	}
	for _, m := range Markets {
		out = append(out, [2]string{Look{}.MarketName(m), prefix(m) + "…"})
	}
	out = append(out, [2]string{plainWords.Funds, veiledWords.Funds + "，" + prefix("") + "…"})
	for _, word := range []func(Words) string{
		func(w Words) string { return w.Price },
		func(w Words) string { return w.Change }, func(w Words) string { return w.Open },
		func(w Words) string { return w.High }, func(w Words) string { return w.Low },
		func(w Words) string { return w.Prev }, func(w Words) string { return w.Today },
		func(w Words) string { return w.TotalGain },
	} {
		add(func(l Look) string { return word(l.Words()) })
	}
	add(func(l Look) string { return l.Tray(sample) })
	for _, s := range []quote.Source{quote.Sina, quote.Tencent} {
		add(func(l Look) string { return l.source(s) })
	}
	return out
}
