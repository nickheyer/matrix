package matrix_test

import (
	"math"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestEffectRerunsOnlyWhenADependencyDiffers(t *testing.T) {
	forEachEqualPair(t, func(t *testing.T, tc equalCase, a, b any) {
		runs := 0
		probe := ui.Component(func(c *ui.Ctx, dep any) ui.Node {
			ui.UseEffect(c, func() ui.Cleanup { runs++; return nil }, dep)
			return ui.Text("probe")
		})
		h := utils.Render(t, probe(a))
		h.ReRender(probe(b))
		if reran := runs == 2; reran == tc.equal {
			t.Fatalf("effect re-ran = %v when its dependency went from %#v to %#v, want %v", reran, a, b, !tc.equal)
		}
	})
}

func TestUseMemoRecomputesOnlyWhenADependencyDiffers(t *testing.T) {
	forEachEqualPair(t, func(t *testing.T, tc equalCase, a, b any) {
		computes := 0
		probe := ui.Component(func(c *ui.Ctx, dep any) ui.Node {
			ui.UseMemo(c, func() int { computes++; return computes }, dep)
			return ui.Text("probe")
		})
		h := utils.Render(t, probe(a))
		h.ReRender(probe(b))
		if recomputed := computes == 2; recomputed == tc.equal {
			t.Fatalf("UseMemo recomputed = %v when its dependency went from %#v to %#v, want %v", recomputed, a, b, !tc.equal)
		}
	})
}

func TestMemoRerendersOnlyWhenItsPropsDiffer(t *testing.T) {
	forEachEqualPair(t, func(t *testing.T, tc equalCase, a, b any) {
		renders := 0
		probe := ui.Memo(func(_ *ui.Ctx, _ any) ui.Node {
			renders++
			return ui.Text("probe")
		})
		h := utils.Render(t, probe(a))
		h.ReRender(probe(b))
		if rerendered := renders == 2; rerendered == tc.equal {
			t.Fatalf("Memo re-rendered = %v when its props went from %#v to %#v, want %v", rerendered, a, b, !tc.equal)
		}
	})
}

func TestContextConsumerRerendersOnlyWhenTheProviderValueDiffers(t *testing.T) {
	forEachEqualPair(t, func(t *testing.T, tc equalCase, a, b any) {
		value := ui.CreateContext[any](nil)
		renders := 0
		consumer := ui.Memo0(func(c *ui.Ctx) ui.Node {
			renders++
			ui.UseContext(c, value)
			return ui.Text("consumer")
		})
		h := utils.Render(t, value.Provider(a, consumer()))
		h.ReRender(value.Provider(b, consumer()))
		if rerendered := renders == 2; rerendered == tc.equal {
			t.Fatalf("memoized consumer re-rendered = %v when the Provider value went from %#v to %#v, want %v", rerendered, a, b, !tc.equal)
		}
	})
}

func TestSettingStateToAnIdenticalValueSkipsTheRender(t *testing.T) {
	forEachEqualPair(t, func(t *testing.T, tc equalCase, a, b any) {
		renders := 0
		var set func(any)
		probe := ui.Component0(func(c *ui.Ctx) ui.Node {
			renders++
			_, set = ui.UseState(c, a)
			return ui.Text("probe")
		})
		h := utils.Render(t, probe())
		set(b)
		h.Flush()
		if rerendered := renders == 2; rerendered == tc.identical {
			t.Fatalf("setting state from %#v to %#v re-rendered = %v, want %v", a, b, rerendered, !tc.identical)
		}
	})
}

func TestStateBatchEndingOnAnIdenticalValueLeavesChildrenAlone(t *testing.T) {
	forEachEqualPair(t, func(t *testing.T, tc equalCase, a, b any) {
		childRenders := 0
		child := ui.Component0(func(*ui.Ctx) ui.Node {
			childRenders++
			return ui.Text("child")
		})
		var set func(any)
		probe := ui.Component0(func(c *ui.Ctx) ui.Node {
			_, set = ui.UseState(c, a)
			return child()
		})
		h := utils.Render(t, probe())
		// The detour makes the batch render instead of being dropped when dispatched, so the
		// comparison under test is the one made while rendering.
		detour := new(int)
		h.Root().FlushSync(func() {
			set(detour)
			set(b)
		})
		if rerendered := childRenders == 2; rerendered == tc.identical {
			t.Fatalf("a batch taking state from %#v to %#v re-rendered children = %v, want %v", a, b, rerendered, !tc.identical)
		}
	})
}

// equalCase is a pair of values and how the framework compares them: equal says whether hook
// dependencies, Memo props and Context values treat the pair as unchanged; identical says whether
// setting state from one to the other is a no-op. Only plain values (no pointers, funcs, slices,
// maps or interfaces inside) can be identical.
type equalCase struct {
	name             string
	a, b             any
	equal, identical bool
}

type equalSwatch struct {
	Tag     uint8
	L, C, H float64
	Stops   [3]float32
}

type equalLabeledFloat struct {
	Label string
	Val   float64
}

type equalTaggedFloat struct {
	Tag uint8
	X   float64
}

type equalZeroFloatWrap struct {
	Empty [0]float64
}

type equalHolder struct{ V any }

type equalCallback struct{ Fn func() int }

type equalUnexportedCallback struct{ fn func() int }

// equalNested returns 1 wrapped in depth single-element slices.
func equalNested(depth int) any {
	var v any = 1
	for range depth {
		v = []any{v}
	}
	return v
}

func equalCases() []equalCase {
	nan1 := math.NaN()
	nan2 := math.Float64frombits(math.Float64bits(nan1) ^ 1)
	nan32 := float32(math.NaN())
	negZero := math.Copysign(0, -1)
	base := equalSwatch{Tag: 1, L: 0.5, C: 0.25, H: 120, Stops: [3]float32{0, 0.5, 1}}
	var boxed any = base
	s1 := "alpha-label"
	s2 := strings.Clone(s1)
	closure := func(i int) func() int { return func() int { return i } }
	sameClosure := closure(3)
	shared, list := map[string]int{"a": 1}, []int{1, 2}
	x, y := 1, 1
	return []equalCase{
		{"a struct copy", base, base, true, true},
		{"a struct with another field", base, equalSwatch{Tag: 1, L: 0.5, C: 0.25, H: 121, Stops: [3]float32{0, 0.5, 1}}, false, false},
		{"a struct with another array element", base, equalSwatch{Tag: 1, L: 0.5, C: 0.25, H: 120, Stops: [3]float32{0, 0.5, 0.9}}, false, false},
		{"zero and negative zero in a struct", equalSwatch{L: 0}, equalSwatch{L: negZero}, false, false},
		{"negative zero twice in a struct", equalSwatch{L: negZero}, equalSwatch{L: negZero}, true, true},
		{"the same NaN in a struct", equalSwatch{C: nan1}, equalSwatch{C: nan1}, true, true},
		{"two different NaNs in a struct", equalSwatch{C: nan1}, equalSwatch{C: nan2}, true, true},
		{"a NaN and a number in a struct", equalSwatch{C: nan1}, equalSwatch{C: 1}, false, false},
		{"bare float32s", float32(1.5), float32(1.5), true, true},
		{"bare float32 NaNs with different payloads", nan32, math.Float32frombits(math.Float32bits(nan32) ^ 1), true, true},
		{"bare float64 NaNs with different payloads", nan1, nan2, true, true},
		{"bare float64 zero and negative zero", 0.0, negZero, false, false},
		{"bare complex numbers", complex(1, 2), complex(1, 2), true, true},
		{"bare complex numbers that differ", complex(1, 2), complex(1, 3), false, false},
		{"arrays of floats", [2]float64{1, 2}, [2]float64{1, 2}, true, true},
		{"arrays of floats differing in the sign of zero", [2]float64{1, 0}, [2]float64{1, negZero}, false, false},
		{"different types", equalSwatch{}, [2]float64{}, false, false},
		{"the same boxed value", boxed, boxed, true, true},
		{"strings with distinct backing arrays", s1, s2, true, true},
		{"string and float with identical backing", equalLabeledFloat{Label: s1, Val: 1.5}, equalLabeledFloat{Label: s1, Val: 1.5}, true, true},
		{"string and float with distinct backing", equalLabeledFloat{Label: s1, Val: 1.5}, equalLabeledFloat{Label: s2, Val: 1.5}, true, true},
		{"string and float with distinct backing and different NaNs", equalLabeledFloat{Label: s1, Val: nan1}, equalLabeledFloat{Label: s2, Val: nan2}, true, true},
		{"string and float with different strings", equalLabeledFloat{Label: s1, Val: 1.5}, equalLabeledFloat{Label: "beta-label", Val: 1.5}, false, false},
		{"string and float with zero and negative zero", equalLabeledFloat{Label: s1, Val: 0}, equalLabeledFloat{Label: s1, Val: negZero}, false, false},
		{"zero-length float arrays", [0]float64{}, [0]float64{}, true, true},
		{"structs wrapping a zero-length float array", equalZeroFloatWrap{}, equalZeroFloatWrap{}, true, true},
		{"tagged floats that are equal", equalTaggedFloat{Tag: 2, X: 3.25}, equalTaggedFloat{Tag: 2, X: 3.25}, true, true},
		{"tagged floats with different NaNs", equalTaggedFloat{Tag: 2, X: nan1}, equalTaggedFloat{Tag: 2, X: nan2}, true, true},
		{"tagged floats with zero and negative zero", equalTaggedFloat{Tag: 2, X: 0}, equalTaggedFloat{Tag: 2, X: negZero}, false, false},
		{"equal slices in an any field", equalHolder{V: []int{1, 2}}, equalHolder{V: []int{1, 2}}, true, false},
		{"different slices in an any field", equalHolder{V: []int{1, 2}}, equalHolder{V: []int{1, 3}}, false, false},
		{"equal maps in an any field", equalHolder{V: map[string]int{"a": 1}}, equalHolder{V: map[string]int{"a": 1}}, true, false},
		{"different maps in an any field", equalHolder{V: map[string]int{"a": 1}}, equalHolder{V: map[string]int{"a": 2}}, false, false},
		{"equal bare slices", []int{1, 2}, []int{1, 2}, true, false},
		{"distinct closures", closure(1), closure(2), false, false},
		{"the same closure", sameClosure, sameClosure, true, false},
		{"the same pointer", &x, &x, true, false},
		{"pointers to equal values", &x, &y, false, false},
		{"the same map", shared, shared, true, false},
		{"a nil map and an empty one", equalHolder{V: map[string]int(nil)}, equalHolder{V: map[string]int{}}, false, false},
		{"maps of different sizes", map[string]int{"a": 1}, map[string]int{"a": 1, "b": 2}, false, false},
		{"maps with different keys", map[string]int{"a": 1}, map[string]int{"b": 1}, false, false},
		{"the same slice", list, list, true, false},
		{"a nil slice and an empty one", equalHolder{V: []int(nil)}, equalHolder{V: []int{}}, false, false},
		{"slices of different lengths", []int{1, 2}, []int{1, 2, 3}, false, false},
		{"structs holding the same closure", equalCallback{Fn: sameClosure}, equalCallback{Fn: sameClosure}, true, false},
		{"structs holding distinct closures", equalCallback{Fn: closure(1)}, equalCallback{Fn: closure(2)}, false, false},
		{"structs holding no function", equalCallback{}, equalCallback{}, true, false},
		{"structs with and without a function", equalCallback{Fn: sameClosure}, equalCallback{}, false, false},
		{"structs with unexported same closure", equalUnexportedCallback{fn: sameClosure}, equalUnexportedCallback{fn: sameClosure}, true, false},
		{"structs with unexported distinct closures", equalUnexportedCallback{fn: closure(1)}, equalUnexportedCallback{fn: closure(2)}, false, false},
		{"int64 equal", int64(42), int64(42), true, true},
		{"int64 differ", int64(42), int64(43), false, false},
		{"uint64 equal", uint64(42), uint64(42), true, true},
		{"uint equal", uint(7), uint(7), true, true},
		{"empty struct", struct{}{}, struct{}{}, true, true},
		{"slices holding the same closure", []func() int{sameClosure}, []func() int{sameClosure}, true, false},
		{"slices holding distinct closures", []func() int{closure(1)}, []func() int{closure(2)}, false, false},
		{"empty any fields", equalHolder{}, equalHolder{}, true, false},
		{"an empty any field and a value", equalHolder{}, equalHolder{V: 0}, false, false},
		{"any fields holding different types", equalHolder{V: 1}, equalHolder{V: "1"}, false, false},
		{"values nested deeper than is compared", equalNested(70), equalNested(70), false, false},
		{"values nested as deep as is compared", equalNested(30), equalNested(30), true, false},
		{"nil twice", nil, nil, true, true},
		{"nil and zero", nil, 0, false, false},
	}
}

// forEachEqualPair runs check as a subtest for every case, once in each order.
func forEachEqualPair(t *testing.T, check func(t *testing.T, tc equalCase, a, b any)) {
	for _, tc := range equalCases() {
		t.Run(tc.name, func(t *testing.T) { check(t, tc, tc.a, tc.b) })
		t.Run(tc.name+" swapped", func(t *testing.T) { check(t, tc, tc.b, tc.a) })
	}
}
