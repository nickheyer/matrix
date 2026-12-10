package layout

import (
	"slices"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func tags(nodes []*Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Tag
	}
	return out
}

// Inserting a node before itself is not a move.
func TestInsertBeforeItselfIsANoOp(t *testing.T) {
	parent := NewNode(KindBox, "parent")
	a, b, c := NewNode(KindBox, "a"), NewNode(KindBox, "b"), NewNode(KindBox, "c")
	parent.AppendChild(a)
	parent.AppendChild(b)
	parent.AppendChild(c)
	parent.Dirty = false

	parent.InsertBefore(a, a)
	parent.InsertBefore(b, b)
	if got := tags(parent.Children); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("children after inserting nodes before themselves: %v", got)
	}
	if a.Parent != parent || b.Parent != parent {
		t.Fatalf("a node inserted before itself lost its parent")
	}
	if parent.Dirty {
		t.Fatalf("a no-op insertion invalidated the parent's layout")
	}

	// A node of another parent, "inserted before itself" here, stays where it is.
	other := NewNode(KindBox, "other")
	x := NewNode(KindBox, "x")
	other.AppendChild(x)
	parent.InsertBefore(x, x)
	if x.Parent != other || len(other.Children) != 1 || len(parent.Children) != 3 {
		t.Fatalf("inserting a foreign node before itself moved it")
	}

	// Real insertions still work.
	parent.InsertBefore(c, a)
	if got := tags(parent.Children); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Fatalf("children after moving c before a: %v", got)
	}
}

// SetChildren skips nil entries instead of dereferencing them, and a list that differs from
// the current one only by holes is no change.
func TestSetChildrenSkipsNilEntries(t *testing.T) {
	parent := NewNode(KindBox, "parent")
	parent.Style = style.Style{Width: style.Cells(10), Height: style.Cells(4)}
	a, b := NewNode(KindText, "a"), NewNode(KindText, "b")
	a.Text, b.Text = "a", "b"

	if !parent.SetChildren([]*Node{nil, a, nil, b, nil}) {
		t.Fatalf("SetChildren reported no change for a new list")
	}
	if got := tags(parent.Children); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("children: %v, want [a b]", got)
	}
	if a.Parent != parent || b.Parent != parent {
		t.Fatalf("children were not adopted")
	}
	if parent.SetChildren([]*Node{a, nil, b}) {
		t.Fatalf("the same children with a hole between them counted as a change")
	}
	if !parent.SetChildren([]*Node{nil}) || len(parent.Children) != 0 || a.Parent != nil {
		t.Fatalf("a list of nothing but holes did not empty the node")
	}

	// The tree lays out and paints.
	parent.SetChildren([]*Node{nil, b, a})
	ComputeLayout(parent, 10, 4)
	buf := term.NewBuffer(10, 4)
	Paint(parent, nil, buf, style.Default, nil)
	if buf.At(0, 0).Rune != 'b' || buf.At(0, 1).Rune != 'a' {
		t.Fatalf("painted:\n%s", buf.PlainText())
	}
}
