package store

import (
	"math"
	"testing"
)

func TestAddingToAHolding(t *testing.T) {
	for _, c := range []struct{ had, more, want Holding }{
		{Holding{100, 1480}, Holding{50, 1530}, Holding{150, 1496.666667}},
		{Holding{100.1, 2}, Holding{200.2, 2}, Holding{300.3, 2}},
		{Holding{1000, 1.2345}, Holding{0.5, 1.3}, Holding{1000.5, 1.234533}},
	} {
		if got, err := c.had.Add(c.more); err != nil || got != c.want {
			t.Errorf("%v add %v: %v %v, want %v", c.had, c.more, got, err, c.want)
		}
	}
	for _, c := range [][2]Holding{
		{{math.MaxFloat64, 1}, {math.MaxFloat64, 1}},
		{{1e308, 1e308}, {1, 1}},
		{{1, 1e-9}, {1, 1e-9}},
	} {
		if got, err := c[0].Add(c[1]); err == nil {
			t.Errorf("%v add %v: %v", c[0], c[1], got)
		}
	}
}
