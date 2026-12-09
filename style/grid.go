package style

import "slices"

// Display selects the container layout algorithm (Flexbox by default, or 2D CSS Grid).
type Display uint8

// Display constants choose between Flexbox and 2D CSS Grid container layout.
const (
	DisplayFlex Display = iota
	DisplayGrid
)

// TrackKind identifies how a CSS Grid track's size is calculated.
type TrackKind uint8

// TrackKind constants identify how a [GridTrack] is sized.
const (
	TrackKindAuto TrackKind = iota
	TrackKindCells
	TrackKindPct
	TrackKindFr
	TrackKindMinMax
)

// GridTrack defines the sizing rule for a single CSS Grid column or row track.
type GridTrack struct {
	Kind    TrackKind
	Value   float64
	MinKind TrackKind
	MinVal  float64
	MaxKind TrackKind
	MaxVal  float64
}

// TrackAuto creates an intrinsic content-sized grid track.
func TrackAuto() GridTrack {
	return GridTrack{Kind: TrackKindAuto}
}

// TrackCells creates a fixed terminal-cell grid track.
func TrackCells(n int) GridTrack {
	if n < 0 {
		n = 0
	}
	return GridTrack{Kind: TrackKindCells, Value: float64(n)}
}

// TrackPct creates a percentage-sized grid track (0..100).
func TrackPct(p float64) GridTrack {
	if p < 0 {
		p = 0
	}
	return GridTrack{Kind: TrackKindPct, Value: p}
}

// Fr creates a flexible fractional grid track (e.g. style.Fr(1), style.Fr(2)).
func Fr(weight float64) GridTrack {
	if weight < 0 {
		weight = 0
	}
	return GridTrack{Kind: TrackKindFr, Value: weight}
}

// MinMax creates a CSS Grid minmax(minTrack, maxTrack) track definition.
// minTrack and maxTrack should be non-nested tracks (TrackAuto, TrackCells, TrackPct, or Fr).
func MinMax(minTrack, maxTrack GridTrack) GridTrack {
	return GridTrack{
		Kind:    TrackKindMinMax,
		MinKind: minTrack.Kind,
		MinVal:  minTrack.Value,
		MaxKind: maxTrack.Kind,
		MaxVal:  maxTrack.Value,
	}
}

// Repeat repeats a track pattern count times, mirroring CSS grid repeat(N, ...).
func Repeat(count int, tracks ...GridTrack) []GridTrack {
	if count <= 0 || len(tracks) == 0 {
		return nil
	}
	out := make([]GridTrack, 0, count*len(tracks))
	for i := 0; i < count; i++ {
		out = append(out, tracks...)
	}
	return out
}

// Tracks returns a []GridTrack slice from variadic track arguments.
func Tracks(tracks ...GridTrack) []GridTrack {
	return tracks
}

// GridAutoFlow controls how auto-placed grid items fill rows and columns.
type GridAutoFlow uint8

// GridAutoFlow constants control automatic placement direction and dense packing.
const (
	GridFlowRow GridAutoFlow = iota
	GridFlowColumn
	GridFlowRowDense
	GridFlowColumnDense
)

// IsColumn reports whether auto-placement fills columns before rows.
func (f GridAutoFlow) IsColumn() bool {
	return f == GridFlowColumn || f == GridFlowColumnDense
}

// IsDense reports whether auto-placement backfills earlier holes in the occupancy grid.
func (f GridAutoFlow) IsDense() bool {
	return f == GridFlowRowDense || f == GridFlowColumnDense
}

func tracksEqual(a, b []GridTrack) bool {
	return slices.Equal(a, b)
}
