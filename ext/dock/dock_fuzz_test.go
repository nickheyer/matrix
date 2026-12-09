package dock_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
)

func FuzzLayoutOpsAndJSON(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18})
	f.Add([]byte(`{"root":{"id":"g1","kind":"tabs","tabs":["a"]},"panes":{"a":{"id":"a","title":"A"}},"active_pane_id":"a","next_z_index":200}`))
	f.Add([]byte(`{bad json`))

	f.Fuzz(func(t *testing.T, data []byte) {
		// Arbitrary JSON must never panic DecodeLayout.
		if dec, err := dock.DecodeLayout(data); err == nil {
			if err := dec.Validate(); err != nil {
				t.Fatalf("DecodeLayout returned invalid layout: %v", err)
			}
		}

		l := dock.NewLayout(
			dock.PaneSpec{ID: "p0", Title: "P0", Closable: true, Floatable: true},
			dock.PaneSpec{ID: "p1", Title: "P1", Closable: true, Floatable: true},
		)
		seq := 2

		for i := 0; i+2 < len(data); i += 3 {
			op := data[i] % 18
			a := data[i+1]
			b := data[i+2]

			paneID := ""
			if len(l.Panes) > 0 {
				paneID = fmt.Sprintf("p%d", int(a)%seq)
			}
			groupID := collectNthGroupID(l.Root, int(a))
			splitID := collectNthSplitID(l.Root, int(a))
			floatID := ""
			if len(l.Floating) > 0 {
				floatID = l.Floating[int(a)%len(l.Floating)].ID
			}
			zones := []dock.DropZone{dock.ZoneLeft, dock.ZoneRight, dock.ZoneTop, dock.ZoneBottom, dock.ZoneCenter}
			zone := zones[int(b)%len(zones)]

			switch op {
			case 0:
				id := fmt.Sprintf("p%d", seq)
				seq++
				dir := dock.SplitHorizontal
				if b%2 == 1 {
					dir = dock.SplitVertical
				}
				ratio := float64(b%100) / 100.0
				l = l.SplitPane(paneID, dir, dock.PaneSpec{ID: id, Title: id, Closable: true, Floatable: true}, a%2 == 0, ratio)
			case 1:
				id := fmt.Sprintf("p%d", seq)
				seq++
				l = l.AddTab(groupID, dock.PaneSpec{ID: id, Title: id, Closable: true, Floatable: true}, b%2 == 0)
			case 2:
				l = l.SelectTab(paneID)
			case 3:
				l = l.SelectTabInGroup(groupID, int(b)-5)
			case 4:
				l = l.MoveTab(paneID, groupID, zone)
			case 5:
				l = l.ClosePane(paneID)
			case 6:
				l = l.UndockToFloat(paneID, term.Rect{X: int(a % 40), Y: int(b % 15), W: int(a%30) + 4, H: int(b%12) + 2})
			case 7:
				l = l.DockFloating(floatID, groupID, zone)
			case 8:
				l = l.ResizeSplit(splitID, float64(b)/100.0)
			case 9:
				l = l.MoveFloating(floatID, int(a)-10, int(b)-5)
			case 10:
				l = l.ResizeFloating(floatID, int(a%50), int(b%25))
			case 11:
				l = l.FocusFloating(floatID)
			case 12:
				l = l.MinimizeFloating(floatID)
			case 13:
				l = l.RestoreFloating(floatID)
			case 14:
				l = l.MaximizePane(paneID)
			case 15:
				l = l.RestoreMaximize()
			case 16:
				l = l.ToggleMaximize(paneID)
			case 17:
				switch b % 3 {
				case 0:
					l = l.CyclePane(int(a%5) - 2)
				case 1:
					l = l.NextTab()
				default:
					l = l.PrevTab()
				}
			}

			if err := l.Validate(); err != nil {
				t.Fatalf("op %d produced invalid layout: %v\nlayout=%+v", op, err, l)
			}
		}

		// Final JSON round-trip invariant.
		raw, err := dock.EncodeLayout(l)
		if err != nil {
			t.Fatalf("EncodeLayout: %v", err)
		}
		dec, err := dock.DecodeLayout(raw)
		if err != nil {
			t.Fatalf("DecodeLayout: %v", err)
		}
		if !reflect.DeepEqual(l, dec) {
			t.Fatalf("fuzz JSON round-trip mismatch:\nwant=%+v\ngot=%+v", l, dec)
		}
	})
}

func collectNthGroupID(n *dock.Node, idx int) string {
	var ids []string
	var walk func(*dock.Node)
	walk = func(cur *dock.Node) {
		if cur == nil {
			return
		}
		if cur.Kind == dock.KindTabs {
			ids = append(ids, cur.ID)
			return
		}
		walk(cur.First)
		walk(cur.Second)
	}
	walk(n)
	if len(ids) == 0 {
		return ""
	}
	return ids[idx%len(ids)]
}

func collectNthSplitID(n *dock.Node, idx int) string {
	var ids []string
	var walk func(*dock.Node)
	walk = func(cur *dock.Node) {
		if cur == nil {
			return
		}
		if cur.Kind == dock.KindSplit {
			ids = append(ids, cur.ID)
			walk(cur.First)
			walk(cur.Second)
		}
	}
	walk(n)
	if len(ids) == 0 {
		return ""
	}
	return ids[idx%len(ids)]
}
