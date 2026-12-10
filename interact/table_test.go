package interact_test

import (
	"slices"
	"testing"

	"github.com/nickheyer/matrix/interact"
)

func TestTableStateSortAndColumnWidths(t *testing.T) {
	var st interact.TableState
	st = st.ToggleSort("name")
	if st.SortCol != "name" || st.SortDir != interact.SortAsc {
		t.Fatalf("first toggle = %+v", st)
	}
	st = st.ToggleSort("name")
	if st.SortDir != interact.SortDesc || st.SortDir.String() != "▼" {
		t.Fatalf("second toggle = %+v", st)
	}
	st = st.ToggleSort("name")
	if st.SortCol != "" || st.SortDir != interact.SortNone {
		t.Fatalf("third toggle should clear sort: %+v", st)
	}

	st = st.MoveCol(2, 3)
	if st.ActiveCol != 2 {
		t.Fatalf("MoveCol(2) = %d", st.ActiveCol)
	}

	cols := []interact.TableColumn{
		{Key: "id", Title: "ID", Width: 6, MinWidth: 4},
		{Key: "name", Title: "Name", Flex: 2, MinWidth: 6},
		{Key: "role", Title: "Role", Flex: 1, MinWidth: 6},
	}
	widths := interact.ResolveColumnWidths(cols, nil, 38, 1)
	// avail=38, 2 separators => usable=36, id=6 => remaining=30, flex 2:1 (from min 6 each -> extra 18 => +12,+6)
	if !slices.Equal(widths, []int{6, 18, 12}) {
		t.Fatalf("ResolveColumnWidths = %v, want [6 18 12]", widths)
	}
	if w := interact.ResizeColumnWidth(widths[0], cols[0], -10); w != 4 {
		t.Fatalf("ResizeColumnWidth clamped = %d, want 4", w)
	}
}
