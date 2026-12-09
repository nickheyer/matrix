package neo

import (
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
	"unsafe"

	"github.com/nickheyer/matrix/term"
)

func resetWidgetPixelCache() {
	widgetPixelCacheMu.Lock()
	widgetPixelCache.reset()
	widgetPixelCacheMu.Unlock()
}

func widgetPixelCacheSize() (entries, bytes int) {
	widgetPixelCacheMu.RLock()
	defer widgetPixelCacheMu.RUnlock()
	return len(widgetPixelCache.m), widgetPixelCache.bytes
}

// A NaN progress value must not mint a cache entry per frame: a key holding a NaN is never
// equal to itself, so such an entry could be neither found again nor evicted.
func TestPixelCachesStayBoundedForNaNKeys(t *testing.T) {
	pal := DefaultLightPalette()
	buf := term.NewBuffer(40, 3)
	buf.Caps = fidelityKittyCaps(8, 15)
	resetWidgetPixelCache()
	defer resetWidgetPixelCache()
	for i := 0; i < maxWidgetPixelCacheEntries+100; i++ {
		paintMorphProgress(buf, term.Rect{X: 1, Y: 1, W: 3, H: 1}, math.NaN(), 0, false, 0, ProgressRight, pal.Primary, pal.BG, &pal, SourceTopLeft, RenderPixels)
	}
	if n, _ := widgetPixelCacheSize(); n > maxWidgetPixelCacheEntries {
		t.Fatalf("NaN progress frames grew the widget cache to %d entries (bound %d)", n, maxWidgetPixelCacheEntries)
	}

	// The same holds for surface strips painted with a palette built from a NaN color.
	resetStripCaches()
	defer resetStripCaches()
	bad := pal
	bad.BG.L = math.NaN()
	for i := 0; i < 3; i++ {
		paintFidelity(12, 3, SurfaceVisual{Elevation: 2}, bad, SourceTopLeft, fidelityKittyCaps(8, 15))
	}
	surfaceStripCacheMu.RLock()
	n := len(surfaceStripCache.m)
	surfaceStripCacheMu.RUnlock()
	if n != 0 {
		t.Fatalf("strips keyed by a NaN palette were cached (%d entries)", n)
	}
}

// Widget strips are keyed by value, so an animated wide progress bar mints a full-width strip
// per frame (a 300-cell bar at 16x32 px cells is 600 KiB); the cache holding them is bounded
// in bytes, not only in entries.
func TestWidgetPixelCacheIsBoundedInBytes(t *testing.T) {
	resetWidgetPixelCache()
	defer resetWidgetPixelCache()
	strip := newCachedPixelStrip(term.NewPixelBuffer(4800, 32))
	for i := 0; i < 2*maxWidgetPixelCacheBytes/strip.byteSize(); i++ {
		putCachedWidgetStrip(widgetPixelCacheKey{tag: 0x5053, w: 300, h: 1, f0: float64(i) / 1000}, strip)
		if _, bytes := widgetPixelCacheSize(); bytes > maxWidgetPixelCacheBytes {
			t.Fatalf("after %d strips the widget cache holds %d MiB (bound %d MiB)", i+1, bytes>>20, maxWidgetPixelCacheBytes>>20)
		}
	}
	if n, bytes := widgetPixelCacheSize(); n == 0 || bytes != n*strip.byteSize() {
		t.Fatalf("the cache must still hold recent strips and count their bytes, has %d entries / %d bytes", n, bytes)
	}

	// A repeated value is served from the cache.
	pal := DefaultLightPalette()
	buf := term.NewBuffer(40, 3)
	buf.Caps = fidelityKittyCaps(8, 15)
	rect := term.Rect{X: 1, Y: 1, W: 30, H: 1}
	paintMorphProgress(buf, rect, 0.4, 0, false, 0, ProgressRight, pal.Primary, pal.BG, &pal, SourceTopLeft, RenderPixels)
	before, _ := widgetPixelCacheSize()
	paintMorphProgress(buf, rect, 0.4, 0, false, 0, ProgressRight, pal.Primary, pal.BG, &pal, SourceTopLeft, RenderPixels)
	if after, _ := widgetPixelCacheSize(); after != before {
		t.Fatalf("repainting the same value added an entry (%d -> %d)", before, after)
	}
}

// paletteComponent is one scalar component of a Palette, found by reflection.
type paletteComponent struct {
	path string
	// at returns the component inside p, settable.
	at func(p *Palette) reflect.Value
}

// paletteComponents walks Palette by reflection down to its scalar components. A component
// of a kind it cannot vary fails the test: paletteKeyOf might not encode it either.
func paletteComponents(t *testing.T) []paletteComponent {
	t.Helper()
	var out []paletteComponent
	var walk func(typ reflect.Type, path string, at func(*Palette) reflect.Value)
	walk = func(typ reflect.Type, path string, at func(*Palette) reflect.Value) {
		switch typ.Kind() {
		case reflect.Struct:
			for i := range typ.NumField() {
				if f := typ.Field(i); f.Name != "_" {
					walk(f.Type, path+"."+f.Name, func(p *Palette) reflect.Value { return settableValue(at(p).Field(i)) })
				}
			}
		case reflect.Array:
			for i := range typ.Len() {
				walk(typ.Elem(), fmt.Sprintf("%s[%d]", path, i), func(p *Palette) reflect.Value { return at(p).Index(i) })
			}
		case reflect.Float64, reflect.Bool,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			out = append(out, paletteComponent{path: path, at: at})
		default:
			t.Fatalf("%s is a %s: paletteLayout has no cache-key encoding for it", path, typ.Kind())
		}
	}
	walk(reflect.TypeFor[Palette](), "Palette", func(p *Palette) reflect.Value { return reflect.ValueOf(p).Elem() })
	return out
}

// settableValue makes an unexported field settable too.
func settableValue(v reflect.Value) reflect.Value {
	if v.CanSet() {
		return v
	}
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

// varyComponent changes v to another value of its kind.
func varyComponent(v reflect.Value) {
	switch {
	case v.CanFloat():
		v.SetFloat(v.Float() + 0.125)
	case v.Kind() == reflect.Bool:
		v.SetBool(!v.Bool())
	case v.CanInt():
		v.SetInt(v.Int() ^ 1)
	default:
		v.SetUint(v.Uint() ^ 1)
	}
}

// negateFirstZero returns p with its first zero float component written as -0, which ==
// still finds equal to p.
func negateFirstZero(t *testing.T, comps []paletteComponent, p Palette) Palette {
	t.Helper()
	for _, c := range comps {
		if v := c.at(&p); v.CanFloat() && v.Float() == 0 {
			v.SetFloat(math.Copysign(0, -1))
			return p
		}
	}
	t.Fatal("the palette has no zero component")
	return p
}

// The cache identity of a palette follows ==: equal values get one key however they were
// built (signed zeros included), and changing any single component, located by reflection
// so that a field added to Palette is checked as well, gives another key. A NaN component
// makes the palette uncacheable.
func TestPaletteCacheKeysAreEqualExactlyWhenPalettesAre(t *testing.T) {
	comps := paletteComponents(t)
	teal := OKLCH(0.30, 0.05, 200)
	lightBase := DefaultLightPalette()
	bases := []Palette{
		DefaultLightPalette(),
		DefaultDarkPalette(),
		BuildPalette(PaletteOptions{Mode: ModeDark, Background: &teal, ShadowIntensity: 0.1}),
		*disabledBorderPalette(&lightBase),
	}
	seen := map[paletteKey]int{}
	for bi, base := range bases {
		k := paletteKeyOf(&base)
		if !k.cacheable() || k != paletteKeyOf(&base) {
			t.Fatalf("palette %d: key %v, recomputed %v", bi, k, paletteKeyOf(&base))
		}
		if prev, ok := seen[k]; ok {
			t.Fatalf("palettes %d and %d differ but share a key", prev, bi)
		}
		seen[k] = bi

		var byHand Palette
		for _, c := range comps {
			c.at(&byHand).Set(c.at(&base))
		}
		signed := negateFirstZero(t, comps, base)
		for _, eq := range []struct {
			name string
			p    Palette
		}{{"copied", base}, {"built field by field", byHand}, {"with a -0 component", signed}} {
			if eq.p != base {
				t.Fatalf("palette %d %s: not == to the original", bi, eq.name)
			}
			if got := paletteKeyOf(&eq.p); got != k {
				t.Errorf("palette %d %s: key differs from the original's although the palettes are ==", bi, eq.name)
			}
		}

		for _, c := range comps {
			p := base
			varyComponent(c.at(&p))
			if p == base {
				t.Fatalf("varying %s left the palette == to the original", c.path)
			}
			if got := paletteKeyOf(&p); got == k || got != paletteKeyOf(&p) {
				t.Errorf("palette %d with %s changed: same key as the original (%v) or unstable", bi, c.path, got == k)
			}
			if v := c.at(&p); v.CanFloat() {
				p = base
				c.at(&p).SetFloat(math.NaN())
				if paletteKeyOf(&p).cacheable() {
					t.Errorf("palette %d with a NaN %s is cacheable", bi, c.path)
				}
			}
		}
	}
}

// Cache entries are shared by equal palettes built separately and never by palettes that
// differ in any one component, in the surface strip cache and in the widget cache alike.
func TestCachedPixelsAreSharedByEqualPalettesOnly(t *testing.T) {
	resetStripCaches()
	defer resetStripCaches()
	resetWidgetPixelCache()
	defer resetWidgetPixelCache()
	caps := fidelityKittyCaps(8, 15)
	base := DefaultLightPalette()
	// The progress bar colors are passed in fixed, so that only the palette varies its key.
	fill, track := base.Primary, base.BG
	paint := func(p Palette) (strips, widgets int) {
		paintFidelity(12, 3, SurfaceVisual{Elevation: 2}, p, SourceTopLeft, caps)
		buf := term.NewBuffer(5, 3)
		buf.Caps = caps
		paintMorphProgress(buf, term.Rect{X: 1, Y: 1, W: 3, H: 1}, 0.4, 0, false, 0, ProgressRight, fill, track, &p, SourceTopLeft, RenderPixels)
		surfaceStripCacheMu.RLock()
		strips = len(surfaceStripCache.m) + len(variedStripCache.m)
		surfaceStripCacheMu.RUnlock()
		widgets, _ = widgetPixelCacheSize()
		return strips, widgets
	}
	strips, widgets := paint(base)
	if strips != 1 || widgets != 1 {
		t.Fatalf("one surface and one progress bar cached %d strip sets and %d widget strips", strips, widgets)
	}

	comps := paletteComponents(t)
	var byHand Palette
	for _, c := range comps {
		c.at(&byHand).Set(c.at(&base))
	}
	for _, eq := range []struct {
		name string
		p    Palette
	}{
		{"rebuilt", BuildPalette(PaletteOptions{Mode: ModeLight, ShadowIntensity: DefaultShadowIntensity})},
		{"built field by field", byHand},
		{"with a -0 component", negateFirstZero(t, comps, base)},
	} {
		if eq.p != base {
			t.Fatalf("the %s palette is not == to the theme palette", eq.name)
		}
		if s, w := paint(eq.p); s != strips || w != widgets {
			t.Errorf("the %s palette, == to the theme palette, added cache entries (%d -> %d strip sets, %d -> %d widget strips)", eq.name, strips, s, widgets, w)
		}
	}

	if want := len(comps) + 1; want > maxSurfaceStripCacheEntries || want > maxWidgetPixelCacheEntries {
		t.Fatalf("%d palettes would overflow the caches; count entries per component instead", want)
	}
	for _, c := range comps {
		p := base
		varyComponent(c.at(&p))
		s, w := paint(p)
		if s != strips+1 {
			t.Errorf("%s changed: the surface strips were served from another palette's entry", c.path)
		}
		if w != widgets+1 {
			t.Errorf("%s changed: the progress strip was served from another palette's entry", c.path)
		}
		strips, widgets = s, w
	}
}

// A palette edited after it was keyed (as disabledBorderPalette edits a copy) is keyed by
// its new content, and by its old key again once restored.
func TestPaletteKeyFollowsEditsToThePalette(t *testing.T) {
	p := DefaultLightPalette()
	k := paletteKeyOf(&p)
	p.Border = p.BorderDisabled
	edited := paletteKeyOf(&p)
	if edited == k || edited != paletteKeyOf(&p) {
		t.Fatal("editing the border did not change the palette's key")
	}
	light := DefaultLightPalette()
	if paletteKeyOf(disabledBorderPalette(&light)) == k {
		t.Fatal("the disabled-border variant shares the theme palette's key")
	}
	p.Border = DefaultLightPalette().Border
	if paletteKeyOf(&p) != k {
		t.Fatal("restoring the border did not restore the key")
	}
}

// Palettes keyed concurrently from several goroutines each get the same deterministic key.
func TestPaletteKeysAreConsistentAcrossGoroutines(t *testing.T) {
	pals := make([]Palette, 48)
	want := make([]paletteKey, len(pals))
	for i := range pals {
		pals[i] = BuildPalette(PaletteOptions{Mode: Mode(i % 2), ShadowIntensity: 0.01 * float64(i+1)})
		want[i] = paletteKeyOf(&pals[i])
	}
	var wg sync.WaitGroup
	wrong := make(chan int, len(pals))
	for g := range 8 {
		wg.Go(func() {
			for n := range 4 * len(pals) {
				i := (g*5 + n) % len(pals)
				p := pals[i]
				if paletteKeyOf(&p) != want[i] {
					wrong <- i
					return
				}
			}
		})
	}
	wg.Wait()
	close(wrong)
	for i := range wrong {
		t.Errorf("palette %d was given another palette's key", i)
	}
}
