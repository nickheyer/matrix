package interact

import (
	"github.com/nickheyer/matrix/style"
)

// SortOrder specifies column sort direction in a table.
type SortOrder uint8

// SortOrder constants enumerate table column sort directions.
const (
	SortNone SortOrder = iota
	SortAsc
	SortDesc
)

// Next cycles SortNone -> SortAsc -> SortDesc -> SortNone.
func (o SortOrder) Next() SortOrder {
	switch o {
	case SortAsc:
		return SortDesc
	case SortDesc:
		return SortNone
	default:
		return SortAsc
	}
}

// String returns a human-readable arrow badge for the sort order.
func (o SortOrder) String() string {
	switch o {
	case SortAsc:
		return "▲"
	case SortDesc:
		return "▼"
	default:
		return ""
	}
}

// TableColumn describes a column layout and sort specification for tables.
type TableColumn struct {
	Key      string
	Title    string
	Width    int
	MinWidth int
	Flex     float64
	Sortable bool
	Align    style.TextAlign
}

// TableState holds active sort, filter, column focus, and row window state.
type TableState struct {
	SortCol   string
	SortDir   SortOrder
	Filter    string
	ActiveCol int
	Window    ListWindow
}

// ToggleSort switches sort state for column key: new keys start at [SortAsc],
// repeating the current key cycles via [SortOrder.Next].
func (s TableState) ToggleSort(colKey string) TableState {
	if colKey == "" {
		return s
	}
	if s.SortCol != colKey {
		s.SortCol = colKey
		s.SortDir = SortAsc
		return s
	}
	s.SortDir = s.SortDir.Next()
	if s.SortDir == SortNone {
		s.SortCol = ""
	}
	return s
}

// MoveCol shifts ActiveCol within [0, nCols-1].
func (s TableState) MoveCol(delta, nCols int) TableState {
	if nCols <= 0 {
		s.ActiveCol = 0
		return s
	}
	s.ActiveCol = max(0, min(nCols-1, s.ActiveCol+delta))
	return s
}

// ResolveColumnWidths computes integer cell widths for cols within availW,
// subtracting colGap*(len(cols)-1) for separators and distributing remaining
// space across columns with Flex > 0 (or fixed Width otherwise).
func ResolveColumnWidths(cols []TableColumn, overrides map[string]int, availW, colGap int) []int {
	if len(cols) == 0 {
		return nil
	}
	widths := make([]int, len(cols))
	usable := max(0, availW-max(0, len(cols)-1)*max(0, colGap))
	used := 0
	totalFlex := 0.0

	for i, c := range cols {
		minW := max(1, c.MinWidth)
		if w, ok := overrides[c.Key]; ok && w > 0 {
			widths[i] = max(minW, w)
			used += widths[i]
			continue
		}
		if c.Width > 0 {
			widths[i] = max(minW, c.Width)
			used += widths[i]
			continue
		}
		if c.Flex > 0 {
			widths[i] = minW
			used += minW
			totalFlex += c.Flex
			continue
		}
		fallback := max(minW, len([]rune(c.Title))+2)
		widths[i] = fallback
		used += fallback
	}

	extra := usable - used
	if extra > 0 && totalFlex > 0 {
		rem := extra
		for i, c := range cols {
			if _, ok := overrides[c.Key]; ok || c.Width > 0 || c.Flex <= 0 {
				continue
			}
			share := int(float64(extra) * c.Flex / totalFlex)
			if share > rem {
				share = rem
			}
			widths[i] += share
			rem -= share
		}
		// Give any rounding remainder to the first flex column.
		for i, c := range cols {
			if rem == 0 {
				break
			}
			if _, ok := overrides[c.Key]; !ok && c.Width <= 0 && c.Flex > 0 {
				widths[i]++
				rem--
			}
		}
	}
	return widths
}

// ResizeColumnWidth computes an updated clamped width for column c given delta.
func ResizeColumnWidth(curWidth int, c TableColumn, delta int) int {
	minW := max(1, c.MinWidth)
	return max(minW, curWidth+delta)
}
