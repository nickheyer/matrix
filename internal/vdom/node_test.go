package vdom

import (
	"errors"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
)

func sampleComponent(ctx any, props any) Node {
	return nil
}

func TestHostConstructorsAndFlattenChildren(t *testing.T) {
	var typedNil *Element
	var nilNode Node

	b := Box(HostProps{FocusID: "box-1", TestID: "tbox"},
		nilNode,
		typedNil,
		Text("hello", HostProps{TestID: "ttext"}),
		nil,
	)
	if b.Kind != KindHostBox || b.TypeID != "box" || b.Name != "Box" {
		t.Fatalf("unexpected Box metadata: %+v", b)
	}
	b.isVNode()
	// Leading nil children (plain and typed) stay as holes so later siblings keep their
	// position; the trailing nil is dropped.
	if len(b.Children) != 3 || b.Children[0] != nil || b.Children[1] != nil {
		t.Fatalf("expected [hole hole text], got %d children: %+v", len(b.Children), b.Children)
	}
	txt, ok := b.Children[2].(*Element)
	if !ok || txt.Kind != KindHostText || txt.TypeID != "text" || txt.Name != "Text" {
		t.Fatalf("unexpected Text child: %+v", b.Children[2])
	}
	if txt.Props.(HostProps).Text != "hello" {
		t.Fatalf("expected Text prop 'hello', got %q", txt.Props.(HostProps).Text)
	}

	called := false
	c := Canvas(func(buf *term.Buffer, rect term.Rect) {
		called = true
	}, HostProps{TestID: "tcanvas"})
	if c.Kind != KindHostCanvas || c.TypeID != "canvas" || c.Name != "Canvas" {
		t.Fatalf("unexpected Canvas metadata: %+v", c)
	}
	c.Props.(HostProps).CanvasDraw(nil, term.Rect{})
	if !called {
		t.Fatal("expected CanvasDraw callback to be wired")
	}

	emptyBox := Box(HostProps{})
	if emptyBox.Children != nil {
		t.Fatalf("expected nil children when none passed, got %v", emptyBox.Children)
	}
}

func TestWithKey(t *testing.T) {
	var nilEl *Element
	if got := nilEl.WithKey("k"); got != nil {
		t.Fatalf("expected nil.WithKey to return nil, got %+v", got)
	}
	el := Text("x", HostProps{}).WithKey("row-1")
	if el.Key != "row-1" {
		t.Fatalf("expected Key=row-1, got %q", el.Key)
	}
}

func TestContainerAndBoundaryConstructors(t *testing.T) {
	child := Text("child", HostProps{})
	// A nil child keeps its slot (so the siblings after it keep their identity), a typed nil
	// *Element is the same hole, and trailing holes are dropped.
	var typedNil *Element
	frag := Fragment(nil, typedNil, child, nil)
	if frag.Kind != KindFragment || frag.TypeID != "fragment" || frag.Name != "Fragment" ||
		len(frag.Children) != 3 || frag.Children[0] != nil || frag.Children[1] != nil || frag.Children[2] != Node(child) {
		t.Fatalf("unexpected Fragment: %+v", frag)
	}
	if empty := Fragment(nil, typedNil); empty.Children != nil {
		t.Fatalf("children made only of holes must be empty, got %+v", empty.Children)
	}

	ctxKey := NewContext("theme", "dark")
	ctxKey2 := NewContext("count", 42)
	if ctxKey.ID() == 0 || ctxKey2.ID() <= ctxKey.ID() {
		t.Fatalf("expected monotonically increasing non-zero context IDs: %d, %d", ctxKey.ID(), ctxKey2.ID())
	}
	if ctxKey.Name() != "theme" || ctxKey.DefaultValue() != "dark" {
		t.Fatalf("unexpected context key metadata: id=%d name=%q def=%q", ctxKey.ID(), ctxKey.Name(), ctxKey.DefaultValue())
	}

	prov := Provider(ctxKey, "light", child)
	if prov.Kind != KindContextProvider || prov.TypeID != ctxKey.ID() || prov.Name != "Provider(theme)" {
		t.Fatalf("unexpected Provider: %+v", prov)
	}
	pprops := prov.Props.(ContextProviderProps)
	if pprops.ContextID != ctxKey.ID() || pprops.Name != "theme" || pprops.Value != "light" {
		t.Fatalf("unexpected ContextProviderProps: %+v", pprops)
	}

	pDefault := Portal(PortalProps{FocusTrap: true}, child)
	if pDefault.Kind != KindPortal || pDefault.TypeID != "portal" || pDefault.Name != "Portal" {
		t.Fatalf("unexpected Portal: %+v", pDefault)
	}
	if pDefault.Props.(PortalProps).ZIndex != 100 || !pDefault.Props.(PortalProps).FocusTrap {
		t.Fatalf("expected default Portal ZIndex=100 and FocusTrap=true, got %+v", pDefault.Props)
	}

	pExplicit := Portal(PortalProps{ZIndex: 250}, child)
	if pExplicit.Props.(PortalProps).ZIndex != 250 {
		t.Fatalf("expected explicit Portal ZIndex=250, got %+v", pExplicit.Props)
	}

	errCalled := false
	eb := ErrorBoundary(ErrorBoundaryProps{
		Fallback: func(err error, stack string, reset func()) Node {
			return Text(err.Error(), HostProps{})
		},
		OnError: func(err error, stack string) {
			errCalled = true
		},
	}, child)
	if eb.Kind != KindErrorBoundary || eb.TypeID != "error-boundary" || eb.Name != "ErrorBoundary" {
		t.Fatalf("unexpected ErrorBoundary: %+v", eb)
	}
	ebProps := eb.Props.(ErrorBoundaryProps)
	ebProps.OnError(errors.New("boom"), "stack")
	if !errCalled {
		t.Fatal("expected OnError to run")
	}
	fbNode := ebProps.Fallback(errors.New("boom"), "stack", func() {})
	if fbNode.(*Element).Props.(HostProps).Text != "boom" {
		t.Fatalf("unexpected fallback node: %+v", fbNode)
	}

	fallback := Text("loading", HostProps{})
	susp := Suspense(fallback, child)
	if susp.Kind != KindSuspense || susp.TypeID != "suspense" || susp.Name != "Suspense" {
		t.Fatalf("unexpected Suspense: %+v", susp)
	}
	if susp.Props.(SuspenseProps).Fallback != fallback || len(susp.Children) != 1 {
		t.Fatalf("unexpected Suspense props/children: %+v", susp)
	}

	actVis := Activity(ActivityVisible, child)
	if actVis.Kind != KindOffscreen || actVis.TypeID != "activity" || actVis.Name != "Activity" {
		t.Fatalf("unexpected Activity: %+v", actVis)
	}
	if actVis.Props.(ActivityProps).Mode != ActivityVisible {
		t.Fatalf("expected ActivityVisible, got %v", actVis.Props.(ActivityProps).Mode)
	}

	off := Offscreen(ActivityHidden, child)
	if off.Kind != KindOffscreen || off.Props.(ActivityProps).Mode != ActivityHidden || len(off.Children) != 1 {
		t.Fatalf("unexpected Offscreen: %+v", off)
	}

	strict := StrictMode(child)
	if strict.Kind != KindStrictMode || strict.TypeID != "strict-mode" || strict.Name != "StrictMode" || len(strict.Children) != 1 {
		t.Fatalf("unexpected StrictMode: %+v", strict)
	}
}

func TestFuncPointerAndNameHelpers(t *testing.T) {
	if got := FuncPointer(nil); got != 0 {
		t.Fatalf("expected FuncPointer(nil)=0, got %d", got)
	}
	if got := FuncPointer("not-a-func"); got != 0 {
		t.Fatalf("expected FuncPointer(string)=0, got %d", got)
	}
	if got := FuncPointer(123); got != 0 {
		t.Fatalf("expected FuncPointer(int)=0, got %d", got)
	}

	pc := FuncPointer(sampleComponent)
	if pc == 0 {
		t.Fatal("expected non-zero FuncPointer for sampleComponent")
	}

	if got := FuncNameFromPC(0); got != "Component" {
		t.Fatalf("expected FuncNameFromPC(0)=Component, got %q", got)
	}
	if got := FuncName(nil); got != "Component" {
		t.Fatalf("expected FuncName(nil)=Component, got %q", got)
	}
	if got := FuncName("not-a-func"); got != "Component" {
		t.Fatalf("expected FuncName(string)=Component, got %q", got)
	}

	// First call populates cache; second call hits cache.
	name1 := FuncName(sampleComponent)
	name2 := FuncNameFromPC(pc)
	if !strings.Contains(name1, "sampleComponent") || name1 != name2 || strings.Contains(name1, "/") {
		t.Fatalf("unexpected FuncName results: %q vs %q", name1, name2)
	}

	// MemoFuncNameFromPC cold and warm cache paths.
	memo1 := MemoFuncNameFromPC(pc)
	memo2 := MemoFuncNameFromPC(pc)
	if memo1 != "Memo("+name1+")" || memo1 != memo2 {
		t.Fatalf("unexpected MemoFuncNameFromPC: %q vs %q", memo1, memo2)
	}
}

// A child list that needs no normalizing is kept as it is, without a copy; one that holds a
// typed nil is copied, never modified in place.
func TestFlattenChildrenCopiesOnlyWhenItMustChangeTheList(t *testing.T) {
	a, b := Text("a", HostProps{}), Text("b", HostProps{})
	var typedNil *Element

	plain := []Node{a, nil, b, nil, nil}
	got := flattenChildren(plain)
	if len(got) != 3 || got[0] != Node(a) || got[1] != nil || got[2] != Node(b) {
		t.Fatalf("plain list: %v", got)
	}
	if &got[0] != &plain[0] {
		t.Fatalf("a list without typed nils was copied")
	}
	if cap(got) != len(got) {
		t.Fatalf("kept list has spare capacity %d: appending to it would write into the caller's slice", cap(got)-len(got))
	}
	if n := testing.AllocsPerRun(100, func() { _ = flattenChildren(plain) }); n != 0 {
		t.Fatalf("flattenChildren allocated %.0f times for a list it did not have to change", n)
	}

	holed := []Node{a, typedNil, b, typedNil}
	got = flattenChildren(holed)
	if len(got) != 3 || got[0] != Node(a) || got[1] != nil || got[2] != Node(b) {
		t.Fatalf("list with typed nils: %v", got)
	}
	if holed[1] == nil {
		t.Fatalf("the caller's slice was modified in place")
	}

	if got := flattenChildren([]Node{nil, typedNil}); got != nil {
		t.Fatalf("a list of nothing but holes: %v, want nil", got)
	}
	if got := flattenChildren(nil); got != nil {
		t.Fatalf("no children: %v, want nil", got)
	}
	leading := flattenChildren([]Node{typedNil, a})
	if len(leading) != 2 || leading[0] != nil || leading[1] != Node(a) {
		t.Fatalf("leading typed nil: %v", leading)
	}
}
