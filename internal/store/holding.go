package store

import "math"

// Add is h with more bought: the quantities together, and the cost of one
// that they average to. Six places are kept of both, so that no tail of the
// arithmetic is shown to the holder.
func (h Holding) Add(more Holding) (Holding, error) {
	quantity := h.Quantity + more.Quantity
	cost := (h.Quantity*h.Cost + more.Quantity*more.Cost) / quantity
	round := func(v float64) float64 {
		if r := math.Round(v*1e6) / 1e6; !math.IsInf(r, 0) {
			return r
		}
		return v // too large to have places
	}
	out := Holding{round(quantity), round(cost)}
	if !(out.Quantity > 0 && out.Cost > 0) || math.IsInf(out.Quantity, 1) || math.IsInf(out.Cost, 1) {
		return Holding{}, ErrHolding
	}
	return out, nil
}
