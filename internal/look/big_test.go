package look

import "testing"

func TestBigAmounts(t *testing.T) {
	for v, want := range map[float64]string{
		0: "0", 980: "980", 9999: "9,999", 10000: "1.00万", 3120000: "312万",
		10120000: "1012万", 99994000: "9999万", 99996000: "1.00亿",
		4820000000: "48.2亿", 988969000000: "9890亿", 1914487000000: "1.91万亿",
	} {
		if got := (Look{}).Big(v); got != want {
			t.Errorf("%v: %q, want %q", v, got, want)
		}
	}
	if got := (Look{Veiled: true}).Big(3120000); got != "" {
		t.Errorf("veiled: %q", got)
	}
}
