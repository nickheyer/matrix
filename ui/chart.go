package ui

import (
	"math"
)

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// finiteRange returns the min and max over the finite values of data (ok=false if none).
func finiteRange(data []float64) (lo, hi float64, ok bool) {
	for _, v := range data {
		if !isFinite(v) {
			continue
		}
		if !ok {
			lo, hi, ok = v, v, true
			continue
		}
		lo = min(lo, v)
		hi = max(hi, v)
	}
	return lo, hi, ok
}

// normalize maps v from [lo, hi] to [0, 1] (0 for an empty span), without overflowing to
// Inf/NaN when hi-lo exceeds the float64 range.
func normalize(v, lo, hi float64) float64 {
	span := hi - lo
	if span == 0 {
		return 0
	}
	if math.IsInf(span, 0) {
		return (v/2 - lo/2) / (hi/2 - lo/2)
	}
	return (v - lo) / span
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
