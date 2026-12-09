package dock_test

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/term"
)

func TestEnumsStringAndJSON(t *testing.T) {
	dirs := []dock.SplitDir{dock.SplitHorizontal, dock.SplitVertical}
	for _, d := range dirs {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatalf("Marshal SplitDir(%v): %v", d, err)
		}
		var got dock.SplitDir
		if err := json.Unmarshal(b, &got); err != nil || got != d {
			t.Fatalf("Unmarshal SplitDir(%s): got=%v err=%v", string(b), got, err)
		}
		var fromNum dock.SplitDir
		numBytes, _ := json.Marshal(uint8(d))
		if err := json.Unmarshal(numBytes, &fromNum); err != nil || fromNum != d {
			t.Fatalf("Unmarshal numeric SplitDir(%s): got=%v err=%v", string(numBytes), fromNum, err)
		}
	}
	if _, err := json.Marshal(dock.SplitDir(99)); err == nil {
		t.Fatal("expected error marshaling invalid SplitDir")
	}
	if err := json.Unmarshal([]byte(`"diagonal"`), new(dock.SplitDir)); err == nil {
		t.Fatal("expected error unmarshaling invalid SplitDir string")
	}
	if err := json.Unmarshal([]byte(`99`), new(dock.SplitDir)); err == nil {
		t.Fatal("expected error unmarshaling invalid SplitDir int")
	}
	if err := json.Unmarshal([]byte(`true`), new(dock.SplitDir)); err == nil {
		t.Fatal("expected error unmarshaling invalid SplitDir bool")
	}
	if !strings.Contains(dock.SplitDir(99).String(), "SplitDir(99)") {
		t.Fatalf("unexpected invalid SplitDir.String: %q", dock.SplitDir(99).String())
	}

	kinds := []dock.NodeKind{dock.KindSplit, dock.KindTabs}
	for _, k := range kinds {
		b, err := json.Marshal(k)
		if err != nil {
			t.Fatalf("Marshal NodeKind(%v): %v", k, err)
		}
		var got dock.NodeKind
		if err := json.Unmarshal(b, &got); err != nil || got != k {
			t.Fatalf("Unmarshal NodeKind(%s): got=%v err=%v", string(b), got, err)
		}
		var fromNum dock.NodeKind
		numBytes, _ := json.Marshal(uint8(k))
		if err := json.Unmarshal(numBytes, &fromNum); err != nil || fromNum != k {
			t.Fatalf("Unmarshal numeric NodeKind(%s): got=%v err=%v", string(numBytes), fromNum, err)
		}
	}
	if _, err := json.Marshal(dock.NodeKind(0)); err == nil {
		t.Fatal("expected error marshaling invalid NodeKind")
	}
	if err := json.Unmarshal([]byte(`"leaf"`), new(dock.NodeKind)); err == nil {
		t.Fatal("expected error unmarshaling invalid NodeKind string")
	}
	if err := json.Unmarshal([]byte(`9`), new(dock.NodeKind)); err == nil {
		t.Fatal("expected error unmarshaling invalid NodeKind int")
	}
	if err := json.Unmarshal([]byte(`[]`), new(dock.NodeKind)); err == nil {
		t.Fatal("expected error unmarshaling invalid NodeKind array")
	}
	if !strings.Contains(dock.NodeKind(9).String(), "NodeKind(9)") {
		t.Fatalf("unexpected invalid NodeKind.String: %q", dock.NodeKind(9).String())
	}

	zones := []dock.DropZone{dock.ZoneNone, dock.ZoneLeft, dock.ZoneRight, dock.ZoneTop, dock.ZoneBottom, dock.ZoneCenter}
	for _, z := range zones {
		b, err := json.Marshal(z)
		if err != nil {
			t.Fatalf("Marshal DropZone(%v): %v", z, err)
		}
		var got dock.DropZone
		if err := json.Unmarshal(b, &got); err != nil || got != z {
			t.Fatalf("Unmarshal DropZone(%s): got=%v err=%v", string(b), got, err)
		}
		var fromNum dock.DropZone
		numBytes, _ := json.Marshal(uint8(z))
		if err := json.Unmarshal(numBytes, &fromNum); err != nil || fromNum != z {
			t.Fatalf("Unmarshal numeric DropZone(%s): got=%v err=%v", string(numBytes), fromNum, err)
		}
	}
	if _, err := json.Marshal(dock.DropZone(99)); err == nil {
		t.Fatal("expected error marshaling invalid DropZone")
	}
	if err := json.Unmarshal([]byte(`"corner"`), new(dock.DropZone)); err == nil {
		t.Fatal("expected error unmarshaling invalid DropZone string")
	}
	if err := json.Unmarshal([]byte(`99`), new(dock.DropZone)); err == nil {
		t.Fatal("expected error unmarshaling invalid DropZone int")
	}
	if err := json.Unmarshal([]byte(`{}`), new(dock.DropZone)); err == nil {
		t.Fatal("expected error unmarshaling invalid DropZone object")
	}
	if !strings.Contains(dock.DropZone(99).String(), "DropZone(99)") {
		t.Fatalf("unexpected invalid DropZone.String: %q", dock.DropZone(99).String())
	}
}

func TestNormalizeAndValidateEdgeCases(t *testing.T) {
	// Empty layout is valid.
	empty := dock.NewLayout()
	if err := empty.Validate(); err != nil {
		t.Fatalf("empty layout validate: %v", err)
	}
	if empty.Root != nil || len(empty.Panes) != 0 || empty.ActivePaneID != "" {
		t.Fatalf("unexpected empty layout: %+v", empty)
	}

	// Construct dirty layout with:
	// - empty split child to collapse
	// - empty tab group to prune
	// - out-of-range ratios and ActiveTab
	// - orphaned pane refs and duplicate pane refs
	// - floating windows with negative origins, too-small size, duplicate ZIndex
	// - invalid ActivePaneID and MaximizedPaneID
	dirty := dock.Layout{
		Panes: map[string]dock.PaneMeta{
			"":       {ID: "", Title: "blank"},
			"a":      {ID: "wrong", Title: "Alpha", MinW: -5, MinH: -2},
			"b":      {ID: "b", Title: "Beta", MinW: 16, MinH: 6},
			"c":      {ID: "c", Title: "Gamma"},
			"orphan": {ID: "orphan", Title: "Orphan"},
		},
		Root: &dock.Node{
			ID:        "",
			Kind:      dock.KindSplit,
			Direction: dock.SplitDir(99),
			Ratio:     0.02, // clamps to 0.10
			First: &dock.Node{
				ID:        "g1",
				Kind:      dock.KindTabs,
				Tabs:      []string{"", "a", "a", "missing", "b"},
				ActiveTab: 99, // clamps to last kept ("b" -> index 1)
			},
			Second: &dock.Node{
				ID:   "g-empty",
				Kind: dock.KindTabs,
				Tabs: []string{"missing2"},
			},
		},
		Floating: []dock.FloatingWindow{
			{ID: "", PaneID: "c", Rect: term.Rect{X: -4, Y: -2, W: 2, H: 1}, ZIndex: 0},
			{ID: "dup", PaneID: "a", Rect: term.Rect{X: 1, Y: 1, W: 20, H: 8}, ZIndex: 200}, // duplicate pane "a" dropped!
			{ID: "miss", PaneID: "nonexistent", Rect: term.Rect{W: 20, H: 8}, ZIndex: 200},
		},
		ActivePaneID:    "nonexistent",
		MaximizedPaneID: "nonexistent",
	}

	if err := dirty.Validate(); err == nil {
		t.Fatal("expected dirty layout to fail Validate()")
	}

	norm := dirty.Normalize()
	if err := norm.Validate(); err != nil {
		t.Fatalf("normalized layout failed Validate(): %v", err)
	}
	if norm.Root == nil || norm.Root.Kind != dock.KindTabs || norm.Root.ID != "g1" {
		t.Fatalf("expected single-child split collapsed to g1, got %+v", norm.Root)
	}
	if !reflect.DeepEqual(norm.Root.Tabs, []string{"a", "b"}) || norm.Root.ActiveTab != 1 {
		t.Fatalf("unexpected normalized tabs: %+v", norm.Root)
	}
	if _, hasOrphan := norm.Panes["orphan"]; hasOrphan {
		t.Fatal("expected orphan pane pruned")
	}
	if norm.Panes["a"].ID != "a" || norm.Panes["a"].MinW != 0 {
		t.Fatalf("expected pane 'a' normalized, got %+v", norm.Panes["a"])
	}
	if len(norm.Floating) != 1 || norm.Floating[0].PaneID != "c" {
		t.Fatalf("expected 1 floating window for 'c', got %+v", norm.Floating)
	}
	if norm.Floating[0].Rect.X != 0 || norm.Floating[0].Rect.Y != 0 || norm.Floating[0].Rect.W < 14 || norm.Floating[0].Rect.H < 5 {
		t.Fatalf("expected floating bounds clamped, got %+v", norm.Floating[0].Rect)
	}
	if norm.ActivePaneID != "b" {
		t.Fatalf("expected ActivePaneID fallback to 'b', got %q", norm.ActivePaneID)
	}
	if norm.MaximizedPaneID != "" {
		t.Fatalf("expected invalid MaximizedPaneID cleared, got %q", norm.MaximizedPaneID)
	}

	// Verify ratio clamping and NaN handling on valid split.
	nanSplit := dock.Layout{
		Panes: map[string]dock.PaneMeta{
			"p1": {ID: "p1", Title: "P1"},
			"p2": {ID: "p2", Title: "P2"},
		},
		Root: &dock.Node{
			ID:        "s1",
			Kind:      dock.KindSplit,
			Direction: dock.SplitVertical,
			Ratio:     math.NaN(),
			First:     &dock.Node{ID: "g1", Kind: dock.KindTabs, Tabs: []string{"p1"}},
			Second:    &dock.Node{ID: "g2", Kind: dock.KindTabs, Tabs: []string{"p2"}},
		},
	}.Normalize()
	if err := nanSplit.Validate(); err != nil {
		t.Fatalf("nanSplit Validate: %v", err)
	}
	if nanSplit.Root.Ratio != 0.5 {
		t.Fatalf("expected NaN ratio normalized to 0.5, got %v", nanSplit.Root.Ratio)
	}
	highSplit := nanSplit.ResizeSplit("s1", 0.99)
	if highSplit.Root.Ratio != 0.90 {
		t.Fatalf("expected high ratio clamped to 0.90, got %v", highSplit.Root.Ratio)
	}
	lowSplit := nanSplit.ResizeSplit("s1", 0.01)
	if lowSplit.Root.Ratio != 0.10 {
		t.Fatalf("expected low ratio clamped to 0.10, got %v", lowSplit.Root.Ratio)
	}

	// Verify Validate catches bad states explicitly.
	badCases := []dock.Layout{
		{
			Panes: map[string]dock.PaneMeta{"a": {ID: "a"}},
			Root:  &dock.Node{ID: "", Kind: dock.NodeKind(77)},
		},
		{
			Panes: map[string]dock.PaneMeta{"a": {ID: "a"}, "b": {ID: "b"}},
			Root: &dock.Node{
				ID:        "dup",
				Kind:      dock.KindSplit,
				Direction: dock.SplitDir(7),
				Ratio:     0.99,
				Tabs:      []string{"a"},
				First:     &dock.Node{ID: "dup", Kind: dock.KindTabs, Tabs: []string{"a", "b"}, ActiveTab: 5},
			},
			ActivePaneID:    "ghost",
			MaximizedPaneID: "ghost",
		},
		{
			Panes: map[string]dock.PaneMeta{"a": {ID: "a"}},
			Root:  &dock.Node{ID: "g", Kind: dock.KindTabs, First: &dock.Node{}, Tabs: []string{"", "missing"}},
		},
		{
			Panes: map[string]dock.PaneMeta{"a": {ID: "a"}},
			Floating: []dock.FloatingWindow{
				{ID: "", PaneID: "", MinW: 1, MinH: 1, Rect: term.Rect{X: -1, Y: -1, W: 0, H: 0}, ZIndex: 0},
				{ID: "f1", PaneID: "a", MinW: 10, MinH: 5, Rect: term.Rect{W: 12, H: 6}, ZIndex: 200},
				{ID: "f1", PaneID: "a", MinW: 10, MinH: 5, Rect: term.Rect{W: 12, H: 6}, ZIndex: 200},
			},
			NextZIndex: 100,
		},
	}
	for i, bc := range badCases {
		if err := bc.Validate(); err == nil {
			t.Fatalf("badCase[%d] unexpectedly validated", i)
		}
	}
}

func TestAllLayoutOpsAndImmutability(t *testing.T) {
	base := dock.NewLayout(
		dock.PaneSpec{ID: "ed", Title: "main.go", Icon: "✎", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "doc", Title: "README.md", Closable: true, Floatable: true},
	)
	if err := base.Validate(); err != nil {
		t.Fatalf("base Validate: %v", err)
	}
	origJSON, _ := dock.EncodeLayout(base)

	// SplitPane before=false and before=true, plus AddTab.
	s1 := base.SplitPane("ed", dock.SplitHorizontal, dock.PaneSpec{ID: "term", Title: "Term", Closable: true, Floatable: true}, false, 0.70)
	s2 := s1.SplitPane("term", dock.SplitVertical, dock.PaneSpec{ID: "logs", Title: "Logs", Closable: true, Floatable: true}, true, 0.30)
	s3 := s2.AddTab("", dock.PaneSpec{ID: "out", Title: "Output", Closable: true, Floatable: true}, true)
	if err := s3.Validate(); err != nil {
		t.Fatalf("s3 Validate: %v", err)
	}
	if s3.ActivePaneID != "out" {
		t.Fatalf("expected ActivePaneID 'out', got %q", s3.ActivePaneID)
	}

	// Ensure base was never mutated!
	afterBaseJSON, _ := dock.EncodeLayout(base)
	if string(origJSON) != string(afterBaseJSON) {
		t.Fatalf("base layout was mutated!\nwant: %s\ngot:  %s", origJSON, afterBaseJSON)
	}

	// SelectTab, SelectTabInGroup, NextTab, PrevTab.
	g1ID := s3.Root.First.ID
	sel := s3.SelectTab("ed")
	if sel.ActivePaneID != "ed" {
		t.Fatalf("expected ActivePaneID 'ed', got %q", sel.ActivePaneID)
	}
	nt := sel.NextTab()
	if nt.ActivePaneID != "doc" {
		t.Fatalf("expected NextTab -> 'doc', got %q", nt.ActivePaneID)
	}
	pt := nt.PrevTab()
	if pt.ActivePaneID != "ed" {
		t.Fatalf("expected PrevTab -> 'ed', got %q", pt.ActivePaneID)
	}
	sg := pt.SelectTabInGroup(g1ID, 1)
	if sg.ActivePaneID != "doc" {
		t.Fatalf("expected SelectTabInGroup(1) -> 'doc', got %q", sg.ActivePaneID)
	}

	// MoveTab across groups (Center, Left, Right, Top, Bottom) and self-split.
	secondGrpID := sg.Root.Second.First.ID
	for _, z := range []dock.DropZone{dock.ZoneCenter, dock.ZoneLeft, dock.ZoneRight, dock.ZoneTop, dock.ZoneBottom} {
		moved := sg.MoveTab("doc", secondGrpID, z)
		if err := moved.Validate(); err != nil {
			t.Fatalf("MoveTab(%v) Validate: %v", z, err)
		}
		if moved.ActivePaneID != "doc" {
			t.Fatalf("MoveTab(%v) expected ActivePaneID 'doc', got %q", z, moved.ActivePaneID)
		}
	}
	// Self-split on multi-tab group g1ID:
	selfSplit := sg.MoveTab("doc", g1ID, dock.ZoneBottom)
	if err := selfSplit.Validate(); err != nil {
		t.Fatalf("selfSplit Validate: %v", err)
	}

	// UndockToFloat, MoveFloating, ResizeFloating, FocusFloating (monotonic without mutating others), Minimize, Restore, DockFloating.
	f1 := sg.UndockToFloat("doc", term.Rect{X: 4, Y: 2, W: 28, H: 10})
	f2 := f1.UndockToFloat("logs", term.Rect{X: 12, Y: 4, W: 26, H: 9})
	if len(f2.Floating) != 2 {
		t.Fatalf("expected 2 floating windows, got %d", len(f2.Floating))
	}
	z0 := f2.Floating[0].ZIndex
	z1 := f2.Floating[1].ZIndex
	if z1 <= z0 {
		t.Fatalf("expected monotonic z-index: z0=%d z1=%d", z0, z1)
	}

	// FocusFloating on window 0 should raise window 0 without changing window 1!
	focused := f2.FocusFloating(f2.Floating[0].ID)
	if focused.Floating[0].ZIndex <= z1 {
		t.Fatalf("expected window 0 ZIndex > %d, got %d", z1, focused.Floating[0].ZIndex)
	}
	if focused.Floating[1].ZIndex != z1 {
		t.Fatalf("expected window 1 ZIndex unchanged (%d), got %d", z1, focused.Floating[1].ZIndex)
	}
	// Focusing already-top window 0 again should NOT unnecessarily mutate ZIndex or NextZIndex!
	focusedAgain := focused.FocusFloating(focused.Floating[0].ID)
	if focusedAgain.Floating[0].ZIndex != focused.Floating[0].ZIndex || focusedAgain.NextZIndex != focused.NextZIndex {
		t.Fatalf("expected idempotent FocusFloating on top window, got %+v vs %+v", focusedAgain, focused)
	}

	movedFloat := focused.MoveFloating(focused.Floating[0].ID, 18, 7).ResizeFloating(focused.Floating[0].ID, 36, 12)
	if movedFloat.Floating[0].Rect != (term.Rect{X: 18, Y: 7, W: 36, H: 12}) {
		t.Fatalf("unexpected moved/resized rect: %+v", movedFloat.Floating[0].Rect)
	}

	// Minimize & Restore.
	minL := movedFloat.MinimizeFloating(movedFloat.Floating[0].ID)
	if !minL.Floating[0].Minimized {
		t.Fatal("expected floating[0] minimized")
	}
	if minL.ActivePaneID == minL.Floating[0].PaneID {
		t.Fatal("expected ActivePaneID moved off minimized floating pane")
	}
	restL := minL.RestoreFloating(minL.Floating[0].ID)
	if restL.Floating[0].Minimized || restL.ActivePaneID != restL.Floating[0].PaneID {
		t.Fatalf("expected restored floating window active, got %+v", restL)
	}

	// CyclePane across tiled and floating windows (forward and backward).
	cycled := restL.CyclePane(1)
	if cycled.ActivePaneID == restL.ActivePaneID {
		t.Fatalf("expected CyclePane(1) to move focus from %q", restL.ActivePaneID)
	}
	back := cycled.CyclePane(-1)
	if back.ActivePaneID != restL.ActivePaneID {
		t.Fatalf("expected CyclePane(-1) to return to %q, got %q", restL.ActivePaneID, back.ActivePaneID)
	}

	// MaximizePane, ToggleMaximize, RestoreMaximize.
	mx := back.ToggleMaximize("ed")
	if mx.MaximizedPaneID != "ed" || mx.ActivePaneID != "ed" {
		t.Fatalf("unexpected maximized state: %+v", mx)
	}
	unmx := mx.ToggleMaximize("")
	if unmx.MaximizedPaneID != "" {
		t.Fatalf("expected ToggleMaximize(\"\") to restore, got %q", unmx.MaximizedPaneID)
	}

	// DockFloating back into tiled tree.
	docked := restL.DockFloating(restL.Floating[0].ID, "", dock.ZoneRight)
	if len(docked.Floating) != 1 {
		t.Fatalf("expected 1 remaining floating window, got %d", len(docked.Floating))
	}
	if err := docked.Validate(); err != nil {
		t.Fatalf("docked Validate: %v", err)
	}

	// ClosePane (both tiled and floating).
	closedFloat := docked.ClosePane(docked.Floating[0].PaneID)
	if len(closedFloat.Floating) != 0 {
		t.Fatal("expected floating pane closed")
	}
	closedAll := closedFloat.ClosePane("ed").ClosePane("term").ClosePane("out").ClosePane("doc")
	if err := closedAll.Validate(); err != nil {
		t.Fatalf("closedAll Validate: %v", err)
	}
	if closedAll.Root != nil || len(closedAll.Panes) != 0 || closedAll.ActivePaneID != "" {
		t.Fatalf("expected completely empty layout after closing all panes, got %+v", closedAll)
	}

	// Edge cases: auto-generated IDs, duplicate IDs, empty layout SplitPane/AddTab/DockFloating,
	// floating-only ActivePaneID fallback, and MaximizePane on minimized floating window.
	autoL := dock.NewLayout(
		dock.PaneSpec{Title: "First"},
		dock.PaneSpec{ID: "dup", Title: "Dup1"},
		dock.PaneSpec{ID: "dup", Title: "Dup2"},
	)
	if len(autoL.Root.Tabs) != 2 || autoL.ActivePaneID != "pane-1" {
		t.Fatalf("unexpected autoL: %+v", autoL)
	}
	fromEmptySplit := dock.Layout{}.SplitPane("", dock.SplitDir(99), dock.PaneSpec{Title: "S"}, false, 0)
	fromEmptyAdd := dock.Layout{}.AddTab("", dock.PaneSpec{Title: "A"}, true)
	if fromEmptySplit.Root == nil || fromEmptyAdd.Root == nil {
		t.Fatal("expected SplitPane/AddTab on empty Layout to create root group")
	}
	// Duplicate pane ID and invalid target no-ops:
	if same := autoL.SplitPane("pane-1", dock.SplitHorizontal, dock.PaneSpec{ID: "dup"}, false, 0.5); len(same.Panes) != len(autoL.Panes) {
		t.Fatal("expected duplicate pane ID SplitPane to be no-op")
	}
	if same := autoL.AddTab("missing-grp", dock.PaneSpec{ID: "new"}, true); len(same.Panes) != len(autoL.Panes) {
		t.Fatal("expected missing group AddTab to be no-op")
	}
	if same := autoL.AddTab("", dock.PaneSpec{ID: "dup"}, true); len(same.Panes) != len(autoL.Panes) {
		t.Fatal("expected duplicate pane ID AddTab to be no-op")
	}
	// Undock all tiled panes -> ActivePaneID falls back to highest non-minimized floating window.
	onlyFloat := autoL.UndockToFloat("pane-1", term.Rect{X: 1, Y: 1, W: 20, H: 8}).
		UndockToFloat("dup", term.Rect{X: 5, Y: 3, W: 20, H: 8})
	if onlyFloat.Root != nil || onlyFloat.ActivePaneID != "dup" {
		t.Fatalf("expected floating fallback ActivePaneID 'dup', got %+v", onlyFloat)
	}
	// Re-undocking already floating pane updates rect; SelectTab focuses floating pane.
	movedU := onlyFloat.UndockToFloat("pane-1", term.Rect{X: 12, Y: 4, W: 22, H: 9})
	if movedU.Floating[0].Rect.X != 12 || movedU.ActivePaneID != "pane-1" {
		t.Fatalf("unexpected re-undock result: %+v", movedU)
	}
	if selF := movedU.SelectTab("dup"); selF.ActivePaneID != "dup" {
		t.Fatalf("expected SelectTab on floating pane to focus it, got %q", selF.ActivePaneID)
	}
	// Minimize then MaximizePane unminimizes & maximizes.
	minThenMax := movedU.MinimizeFloating(movedU.Floating[0].ID).MaximizePane("pane-1")
	if minThenMax.MaximizedPaneID != "pane-1" || minThenMax.Floating[0].Minimized {
		t.Fatalf("expected MaximizePane to unminimize floating pane, got %+v", minThenMax)
	}
	// DockFloating when Root == nil creates new root group.
	reDocked := movedU.DockFloating(movedU.Floating[0].ID, "", dock.ZoneCenter)
	if reDocked.Root == nil || len(reDocked.Floating) != 1 {
		t.Fatalf("expected DockFloating onto empty Root to create group, got %+v", reDocked)
	}
	// MoveTab of floating pane delegates to DockFloating.
	movedF := reDocked.MoveTab("dup", reDocked.Root.ID, dock.ZoneRight)
	if len(movedF.Floating) != 0 || movedF.Root.Kind != dock.KindSplit {
		t.Fatalf("expected MoveTab of floating pane to dock split, got %+v", movedF)
	}
}

func TestJSONRoundTrip(t *testing.T) {
	l := dock.NewLayout(
		dock.PaneSpec{ID: "ed", Title: "main.go", Icon: "✎", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "cfg", Title: "config.json", Closable: true, Floatable: true},
	).SplitPane("ed", dock.SplitHorizontal, dock.PaneSpec{
		ID: "term", Title: "Terminal", Closable: true, Floatable: true, MinW: 20, MinH: 6,
	}, false, 0.65).UndockToFloat("cfg", term.Rect{X: 10, Y: 3, W: 30, H: 11})

	raw, err := dock.EncodeLayout(l)
	if err != nil {
		t.Fatalf("EncodeLayout: %v", err)
	}
	decoded, err := dock.DecodeLayout(raw)
	if err != nil {
		t.Fatalf("DecodeLayout: %v", err)
	}
	if !reflect.DeepEqual(l, decoded) {
		t.Fatalf("JSON round-trip mismatch:\nwant: %+v\ngot:  %+v", l, decoded)
	}

	if _, err := dock.DecodeLayout([]byte("{not-json")); err == nil {
		t.Fatal("expected DecodeLayout to fail on malformed JSON")
	}
	if _, err := dock.DecodeLayout([]byte(`{"root":{"id":"s1","kind":"split","ratio":0.5}}`)); err == nil {
		t.Fatal("expected DecodeLayout to fail validation on broken split")
	}
}

func TestDropRegistryGeometry(t *testing.T) {
	reg := dock.NewDropRegistry()
	reg.RegisterGroup("g1", term.Rect{X: 0, Y: 0, W: 40, H: 20})
	reg.RegisterGroup("g2", term.Rect{X: 41, Y: 0, W: 39, H: 20})

	if r, ok := reg.GroupRect("g1"); !ok || r.W != 40 {
		t.Fatalf("unexpected GroupRect(g1): %+v ok=%v", r, ok)
	}
	if len(reg.Groups()) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(reg.Groups()))
	}

	cases := []struct {
		name    string
		x, y    int
		exclude string
		wantG   string
		wantZ   dock.DropZone
		wantR   term.Rect
	}{
		{"left-25%", 2, 10, "", "g1", dock.ZoneLeft, term.Rect{X: 0, Y: 0, W: 20, H: 20}},
		{"right-25%", 37, 10, "", "g1", dock.ZoneRight, term.Rect{X: 20, Y: 0, W: 20, H: 20}},
		{"top-25%", 20, 1, "", "g1", dock.ZoneTop, term.Rect{X: 0, Y: 0, W: 40, H: 10}},
		{"bottom-25%", 20, 18, "", "g1", dock.ZoneBottom, term.Rect{X: 0, Y: 10, W: 40, H: 10}},
		{"center-50%", 20, 10, "", "g1", dock.ZoneCenter, term.Rect{X: 0, Y: 0, W: 40, H: 20}},
		{"excluded-g1", 20, 10, "g1", "", dock.ZoneNone, term.Rect{}},
		{"g2-center", 60, 10, "g1", "g2", dock.ZoneCenter, term.Rect{X: 41, Y: 0, W: 39, H: 20}},
		{"splitter-gap", 40, 10, "", "", dock.ZoneNone, term.Rect{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := reg.ComputeDropTarget(tc.x, tc.y, tc.exclude)
			if got.TargetGroupID != tc.wantG || got.Zone != tc.wantZ || got.Rect != tc.wantR {
				t.Fatalf("ComputeDropTarget(%d,%d,%q) = %+v, want group=%q zone=%v rect=%+v",
					tc.x, tc.y, tc.exclude, got, tc.wantG, tc.wantZ, tc.wantR)
			}
		})
	}

	// Snap perimeter check.
	if s := reg.ComputeSnapDropTarget(0, 10); s.Zone != dock.ZoneLeft || s.TargetGroupID != "g1" {
		t.Fatalf("expected ZoneLeft snap at x=0, got %+v", s)
	}
	if s := reg.ComputeSnapDropTarget(79, 10); s.Zone != dock.ZoneRight || s.TargetGroupID != "g2" {
		t.Fatalf("expected ZoneRight snap at x=79, got %+v", s)
	}
	if s := reg.ComputeSnapDropTarget(20, 0); s.Zone != dock.ZoneTop {
		t.Fatalf("expected ZoneTop snap at y=0, got %+v", s)
	}
	if s := reg.ComputeSnapDropTarget(20, 19); s.Zone != dock.ZoneBottom {
		t.Fatalf("expected ZoneBottom snap at y=19, got %+v", s)
	}
	if s := reg.ComputeSnapDropTarget(20, 10); s.Zone != dock.ZoneNone {
		t.Fatalf("expected ZoneNone in interior, got %+v", s)
	}

	reg.RetainGroups(map[string]bool{"g2": true})
	if _, ok := reg.GroupRect("g1"); ok {
		t.Fatal("expected g1 pruned by RetainGroups")
	}
	reg.UnregisterGroup("g2")
	if len(reg.Groups()) != 0 {
		t.Fatal("expected all groups removed")
	}
}

func TestDockFloatingEmptyWorkspaceWithZoneNone(t *testing.T) {
	solo := dock.NewLayout(dock.PaneSpec{ID: "p1", Title: "Solo", Closable: true, Floatable: true}).
		UndockToFloat("p1", term.Rect{X: 4, Y: 2, W: 30, H: 10})
	if solo.Root != nil || len(solo.Floating) != 1 {
		t.Fatalf("expected empty Root with 1 floating window, got root=%+v floating=%+v", solo.Root, solo.Floating)
	}

	// Docking with ZoneNone when Root == nil must create the root tab group.
	docked := solo.DockFloating(solo.Floating[0].ID, "", dock.ZoneNone)
	if err := docked.Validate(); err != nil {
		t.Fatalf("DockFloating on empty workspace Validate: %v", err)
	}
	if docked.Root == nil || len(docked.Floating) != 0 || docked.ActivePaneID != "p1" {
		t.Fatalf("expected p1 docked as root pane, got root=%+v floating=%+v active=%q",
			docked.Root, docked.Floating, docked.ActivePaneID)
	}

	// When Root != nil, ZoneNone remains a safe no-op.
	stillFloats := docked.SplitPane("p1", dock.SplitHorizontal, dock.PaneSpec{ID: "p2", Title: "Two", Floatable: true}, false, 0.5).
		UndockToFloat("p2", term.Rect{X: 6, Y: 3, W: 24, H: 8})
	fid := stillFloats.Floating[0].ID
	noop := stillFloats.DockFloating(fid, "", dock.ZoneNone)
	if len(noop.Floating) != 1 {
		t.Fatalf("expected ZoneNone on non-empty Root to be no-op, got floating=%+v", noop.Floating)
	}
}

// An empty target pane means "next to the active pane"; when the active pane is a floating
// window there is no such group and the new pane goes next to the first tiled group instead of
// being dropped.
func TestSplitPaneWithoutTargetBesideFloatingFocusKeepsNewPane(t *testing.T) {
	l := dock.NewLayout(
		dock.PaneSpec{ID: "a", Title: "A"},
		dock.PaneSpec{ID: "f", Title: "F", Floatable: true},
	).UndockToFloat("f", term.Rect{X: 2, Y: 2, W: 20, H: 8})
	if l.ActivePaneID != "f" {
		t.Fatalf("precondition: floating f active, got %q", l.ActivePaneID)
	}
	got := l.SplitPane("", dock.SplitHorizontal, dock.PaneSpec{ID: "n", Title: "N"}, false, 0.5)
	if _, ok := got.Panes["n"]; !ok {
		t.Fatalf("SplitPane(\"\") with floating focus dropped the new pane: %s", mustEncode(got))
	}
	if got.Root == nil || got.Root.Kind != dock.KindSplit || got.Root.Second.Tabs[0] != "n" || got.ActivePaneID != "n" {
		t.Fatalf("expected n split beside the first group and active: %s", mustEncode(got))
	}
	// An explicit target that is not tiled is still a no-op.
	if same := l.SplitPane("f", dock.SplitHorizontal, dock.PaneSpec{ID: "m", Title: "M"}, false, 0.5); len(same.Panes) != len(l.Panes) {
		t.Fatalf("SplitPane on floating target f added a pane: %s", mustEncode(same))
	}
}

// deepLayoutJSON returns a valid layout whose root is a chain of depth splits, each with a
// one-tab group on its second side.
func deepLayoutJSON(depth int) []byte {
	var b strings.Builder
	b.WriteString(`{"root":`)
	for i := 0; i < depth; i++ {
		fmt.Fprintf(&b, `{"id":"s%d","kind":"split","ratio":0.5,"first":`, i)
	}
	b.WriteString(`{"id":"g","kind":"tabs","tabs":["a"]}`)
	for i := depth - 1; i >= 0; i-- {
		fmt.Fprintf(&b, `,"second":{"id":"x%d","kind":"tabs","tabs":["p%d"]}}`, i, i)
	}
	b.WriteString(`,"panes":{"a":{"id":"a"}`)
	for i := 0; i < depth; i++ {
		fmt.Fprintf(&b, `,"p%d":{"id":"p%d"}`, i, i)
	}
	b.WriteString(`},"active_pane_id":"a"}`)
	return []byte(b.String())
}

// Decoding a persisted layout costs memory in proportion to its size, however deeply its splits
// nest: a ~1 MB file of nested splits must not make validation allocate hundreds of megabytes.
func TestDecodeDeeplyNestedLayoutAllocatesLinearly(t *testing.T) {
	data := deepLayoutJSON(9000)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	l, err := dock.DecodeLayout(data)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("DecodeLayout: %v", err)
	}
	if len(l.Panes) != 9001 {
		t.Fatalf("decoded %d panes, want 9001", len(l.Panes))
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
		t.Fatalf("decoding a %d KB layout allocated %d MB", len(data)>>10, got>>20)
	}
}

// Raising a window must put it on top even when a loaded layout carries z-order values at the
// top of the int range: the next ZIndex must not overflow.
func TestFocusFloatingRaisesWindowWhenZIndexNearIntMax(t *testing.T) {
	const maxInt = int(^uint(0) >> 1)
	js := fmt.Sprintf(`{"root":{"id":"g","kind":"tabs","tabs":["a"]},`+
		`"floating":[{"id":"f1","pane_id":"b","rect":{"X":1,"Y":1,"W":20,"H":8},"min_w":14,"min_h":5,"z_index":%d},`+
		`{"id":"f2","pane_id":"c","rect":{"X":3,"Y":3,"W":20,"H":8},"min_w":14,"min_h":5,"z_index":300}],`+
		`"panes":{"a":{"id":"a"},"b":{"id":"b"},"c":{"id":"c"}},"active_pane_id":"a","next_z_index":%d}`, maxInt-1, maxInt)
	l, err := dock.DecodeLayout([]byte(js))
	if err != nil {
		t.Fatalf("DecodeLayout: %v", err)
	}
	if l.Floating[0].ZIndex <= l.Floating[1].ZIndex {
		t.Fatalf("decoding changed the stacking order: %+v", l.Floating)
	}
	for i, id := range []string{"f2", "f1", "f2"} {
		l = l.FocusFloating(id)
		if err := l.Validate(); err != nil {
			t.Fatalf("FocusFloating #%d (%s): %v", i, id, err)
		}
		top := l.Floating[0]
		if l.Floating[1].ZIndex > top.ZIndex {
			top = l.Floating[1]
		}
		if top.ID != id {
			t.Fatalf("FocusFloating #%d (%s) left %s on top: %+v", i, id, top.ID, l.Floating)
		}
	}
	// Floating a new window stays valid too.
	l = l.SplitPane("a", dock.SplitHorizontal, dock.PaneSpec{ID: "d", Title: "D"}, false, 0.5).
		UndockToFloat("d", term.Rect{X: 5, Y: 5, W: 20, H: 8})
	if err := l.Validate(); err != nil {
		t.Fatalf("UndockToFloat after near-max z-order: %v", err)
	}
}
