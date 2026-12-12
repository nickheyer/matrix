package matrix

import (
	"bytes"
	"math"
	"reflect"
	"sync"
	"unsafe"
)

func cloneDeps(deps []any) []any {
	if len(deps) == 0 {
		return nil
	}
	cp := make([]any, len(deps))
	copy(cp, deps)
	return cp
}

func depsEqual(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !valuesEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

// valuesEqual is the structural equality used for Hook dependencies, Memo props, and Context values.
// Scalars compare by value (floats bit-for-bit except NaN == NaN), pointers and channels by identity,
// functions by closure identity, and structs, arrays, slices, maps, and interfaces element-by-element.
func valuesEqual(a, b any) bool {
	switch av := a.(type) {
	case nil:
		return b == nil
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case int:
		bv, ok := b.(int)
		return ok && av == bv
	case int64:
		bv, ok := b.(int64)
		return ok && av == bv
	case uint64:
		bv, ok := b.(uint64)
		return ok && av == bv
	case uint:
		bv, ok := b.(uint)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && floatsIdentical(av, bv)
	case float32:
		bv, ok := b.(float32)
		return ok && float32sIdentical(av, bv)
	case struct{}:
		_, ok := b.(struct{})
		return ok
	case []Node:
		bv, ok := b.([]Node)
		if !ok || (av == nil) != (bv == nil) || len(av) != len(bv) {
			return false
		}
		if len(av) == 0 {
			return true
		}
		if &av[0] == &bv[0] {
			return true
		}
		for i := range av {
			if !valuesEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	}
	if b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	t := va.Type()
	if t != vb.Type() {
		return false
	}
	switch plainKindOf(t) {
	case plainExact:
		return a == b
	case plainWithFloats:
		if sameBits(a, b, t.Size()) {
			return true
		}
		return reflectEqual(va, vb, 0)
	}
	switch va.Kind() {
	case reflect.Func:
		return funcIdentity(a) == funcIdentity(b)
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return va.Pointer() == vb.Pointer()
	case reflect.Struct, reflect.Array:
		if needsAddressableCompare(t) {
			pa, pb := reflect.New(t).Elem(), reflect.New(t).Elem()
			pa.Set(va)
			pb.Set(vb)
			va, vb = pa, pb
		}
	}
	return reflectEqual(va, vb, 0)
}

func efaceData(v any) unsafe.Pointer {
	return (*[2]unsafe.Pointer)(unsafe.Pointer(&v))[1]
}

func funcIdentity(fn any) unsafe.Pointer {
	return efaceData(fn)
}

func sameBits(a, b any, size uintptr) bool {
	if size == 0 {
		return true
	}
	pa, pb := efaceData(a), efaceData(b)
	if pa == pb {
		return true
	}
	return bytes.Equal(unsafe.Slice((*byte)(pa), size), unsafe.Slice((*byte)(pb), size))
}

const maxEqualDepth = 64

func reflectEqual(a, b reflect.Value, depth int) bool {
	if depth > maxEqualDepth {
		return false
	}
	switch a.Kind() {
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		return floatsIdentical(a.Float(), b.Float())
	case reflect.Complex64, reflect.Complex128:
		x, y := a.Complex(), b.Complex()
		return floatsIdentical(real(x), real(y)) && floatsIdentical(imag(x), imag(y))
	case reflect.String:
		return a.String() == b.String()
	case reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return a.Pointer() == b.Pointer()
	case reflect.Func:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		if a.CanAddr() && b.CanAddr() {
			return *(*unsafe.Pointer)(a.Addr().UnsafePointer()) == *(*unsafe.Pointer)(b.Addr().UnsafePointer())
		}
		if a.CanInterface() && b.CanInterface() {
			return funcIdentity(a.Interface()) == funcIdentity(b.Interface())
		}
		return false
	case reflect.Map:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		if a.Pointer() == b.Pointer() {
			return true
		}
		iter := a.MapRange()
		for iter.Next() {
			bv := b.MapIndex(iter.Key())
			if !bv.IsValid() || !reflectEqual(iter.Value(), bv, depth+1) {
				return false
			}
		}
		return true
	case reflect.Slice:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		if a.Pointer() == b.Pointer() {
			return true
		}
		for i := 0; i < a.Len(); i++ {
			if !reflectEqual(a.Index(i), b.Index(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Array:
		for i := 0; i < a.Len(); i++ {
			if !reflectEqual(a.Index(i), b.Index(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !reflectEqual(a.Field(i), b.Field(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		ae, be := a.Elem(), b.Elem()
		if ae.Type() != be.Type() {
			return false
		}
		return reflectEqual(ae, be, depth+1)
	}
	return false
}

var addressableCompareCache sync.Map

func needsAddressableCompare(t reflect.Type) bool {
	if v, ok := addressableCompareCache.Load(t); ok {
		return v.(bool)
	}
	var walk func(t reflect.Type, unexported bool, depth int) bool
	walk = func(t reflect.Type, unexported bool, depth int) bool {
		if depth > maxEqualDepth {
			return false
		}
		switch t.Kind() {
		case reflect.Func:
			return unexported
		case reflect.Array:
			return t.Len() > 0 && walk(t.Elem(), unexported, depth+1)
		case reflect.Struct:
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if walk(f.Type, unexported || !f.IsExported(), depth+1) {
					return true
				}
			}
		}
		return false
	}
	res := walk(t, false, 0)
	addressableCompareCache.Store(t, res)
	return res
}

// identicalState reports whether a state update left the state provably untouched (allowing the
// dispatch to skip scheduling a render). Only plain immutable values qualify.
func identicalState(a, b any) bool {
	switch av := a.(type) {
	case nil:
		return b == nil
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case int:
		bv, ok := b.(int)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && floatsIdentical(av, bv)
	}
	if b == nil {
		return false
	}
	t := reflect.TypeOf(a)
	if t != reflect.TypeOf(b) {
		return false
	}
	switch plainKindOf(t) {
	case plainExact:
		return a == b
	case plainWithFloats:
		if sameBits(a, b, t.Size()) {
			return true
		}
		return reflectEqual(reflect.ValueOf(a), reflect.ValueOf(b), 0)
	}
	return false
}

func floatsIdentical(x, y float64) bool {
	return math.Float64bits(x) == math.Float64bits(y) || (x != x && y != y)
}

func float32sIdentical(x, y float32) bool {
	return math.Float32bits(x) == math.Float32bits(y) || (x != x && y != y)
}

func nodesEqual(a, b []Node) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	if &a[0] == &b[0] {
		return true
	}
	for i := range a {
		if !valuesEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

type plainKind uint8

const (
	notPlain plainKind = iota
	plainExact
	plainWithFloats
)

var plainValueTypeCache sync.Map

func plainKindOf(t reflect.Type) plainKind {
	if v, ok := plainValueTypeCache.Load(t); ok {
		return v.(plainKind)
	}
	var walk func(t reflect.Type, depth int) plainKind
	walk = func(t reflect.Type, depth int) plainKind {
		if depth > maxEqualDepth {
			return notPlain
		}
		switch t.Kind() {
		case reflect.Bool,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
			reflect.String:
			return plainExact
		case reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
			return plainWithFloats
		case reflect.Array:
			return walk(t.Elem(), depth+1)
		case reflect.Struct:
			res := plainExact
			for i := 0; i < t.NumField(); i++ {
				switch walk(t.Field(i).Type, depth+1) {
				case notPlain:
					return notPlain
				case plainWithFloats:
					res = plainWithFloats
				}
			}
			return res
		}
		return notPlain
	}
	res := walk(t, 0)
	plainValueTypeCache.Store(t, res)
	return res
}
