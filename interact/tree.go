package interact

import (
	"maps"
)

// TreeNode represents a generic hierarchical item in a tree control.
type TreeNode[T any] struct {
	ID       string
	Data     T
	Children []TreeNode[T]
}

// TreeRow is one flattened visible node produced by [FlattenTree].
type TreeRow[T any] struct {
	Node     TreeNode[T]
	ParentID string
	Depth    int
	HasChild bool
	Expanded bool
}

// TreeState stores expanded node IDs and cursor selection for hierarchical views.
type TreeState struct {
	Expanded   map[string]bool
	SelectedID string
}

// NewTreeState constructs an initialized [TreeState].
func NewTreeState() TreeState {
	return TreeState{Expanded: make(map[string]bool)}
}

// Clone returns a copy of s with an independent Expanded map.
func (s TreeState) Clone() TreeState {
	out := s
	if s.Expanded != nil {
		out.Expanded = maps.Clone(s.Expanded)
	}
	return out
}

// IsExpanded reports whether id is currently expanded.
func (s TreeState) IsExpanded(id string) bool {
	return s.Expanded[id]
}

// SetExpanded sets the expansion state of id, returning the updated [TreeState].
func (s TreeState) SetExpanded(id string, expanded bool) TreeState {
	if id == "" {
		return s
	}
	out := s.Clone()
	if out.Expanded == nil {
		out.Expanded = make(map[string]bool)
	}
	if expanded {
		out.Expanded[id] = true
	} else {
		delete(out.Expanded, id)
	}
	return out
}

// Toggle flips expansion state for id.
func (s TreeState) Toggle(id string) TreeState {
	return s.SetExpanded(id, !s.Expanded[id])
}

// CollapseAll clears all expanded node IDs.
func (s TreeState) CollapseAll() TreeState {
	out := s.Clone()
	out.Expanded = make(map[string]bool)
	return out
}

// ExpandTopLevel marks top-level root branches as expanded.
func ExpandTopLevel[T any](s TreeState, roots []TreeNode[T]) TreeState {
	out := s.Clone()
	if out.Expanded == nil {
		out.Expanded = make(map[string]bool)
	}
	for _, r := range roots {
		if len(r.Children) > 0 {
			out.Expanded[r.ID] = true
		}
	}
	return out
}

// ExpandAll expands every node in roots that has children.
func ExpandAll[T any](s TreeState, roots []TreeNode[T]) TreeState {
	out := s.Clone()
	if out.Expanded == nil {
		out.Expanded = make(map[string]bool)
	}
	var walk func(nodes []TreeNode[T])
	walk = func(nodes []TreeNode[T]) {
		for _, n := range nodes {
			if len(n.Children) > 0 {
				out.Expanded[n.ID] = true
				walk(n.Children)
			}
		}
	}
	walk(roots)
	return out
}

// RevealNode expands all ancestor nodes required to make targetID visible.
func RevealNode[T any](s TreeState, roots []TreeNode[T], targetID string) TreeState {
	if targetID == "" {
		return s
	}
	var path []string
	var find func(nodes []TreeNode[T]) bool
	find = func(nodes []TreeNode[T]) bool {
		for _, n := range nodes {
			if n.ID == targetID {
				return true
			}
			if len(n.Children) > 0 && find(n.Children) {
				path = append(path, n.ID)
				return true
			}
		}
		return false
	}
	if !find(roots) || len(path) == 0 {
		return s
	}
	out := s.Clone()
	if out.Expanded == nil {
		out.Expanded = make(map[string]bool)
	}
	for _, id := range path {
		out.Expanded[id] = true
	}
	return out
}

// FlattenTree produces the visible ordered slice of [TreeRow] elements according to s.Expanded.
func FlattenTree[T any](s TreeState, roots []TreeNode[T]) []TreeRow[T] {
	var rows []TreeRow[T]
	var walk func(nodes []TreeNode[T], parentID string, depth int)
	walk = func(nodes []TreeNode[T], parentID string, depth int) {
		for _, n := range nodes {
			hasCh := len(n.Children) > 0
			exp := s.Expanded[n.ID]
			rows = append(rows, TreeRow[T]{
				Node:     n,
				ParentID: parentID,
				Depth:    depth,
				HasChild: hasCh,
				Expanded: exp,
			})
			if hasCh && exp {
				walk(n.Children, n.ID, depth+1)
			}
		}
	}
	walk(roots, "", 0)
	return rows
}

// RowIndexByID finds the index of id inside rows, or -1 if absent.
func RowIndexByID[T any](rows []TreeRow[T], id string) int {
	for i, r := range rows {
		if r.Node.ID == id {
			return i
		}
	}
	return -1
}

// ParentRowIndex returns the index of the parent of rows[idx], or -1 for root rows.
func ParentRowIndex[T any](rows []TreeRow[T], idx int) int {
	if idx < 0 || idx >= len(rows) {
		return -1
	}
	pid := rows[idx].ParentID
	if pid == "" {
		return -1
	}
	return RowIndexByID(rows, pid)
}
