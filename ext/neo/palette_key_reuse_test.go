package neo

import (
	"math"
	"sync"
	"testing"

	"github.com/nickheyer/matrix/term"
)

func paletteKeyBases() []Palette {
	teal := OKLCH(0.30, 0.05, 200)
	light := DefaultLightPalette()
	return []Palette{
		DefaultLightPalette(),
		DefaultDarkPalette(),
		BuildPalette(PaletteOptions{Mode: ModeDark, Background: &teal, ShadowIntensity: 0.1}),
		*disabledBorderPalette(&light),
	}
}

// The palette key encoding itself (no remembered keys in front) separates palettes that
// differ in any one component, found by reflection, keys == palettes (signed zeros
// included) alike, and marks a palette holding a NaN uncacheable.
func TestPaletteKeyEncodingSeparatesEveryComponent(t *testing.T) {
	comps := paletteComponents(t)
	for bi, base := range paletteKeyBases() {
		k := encodePaletteKey(&base)
		if !k.cacheable() {
			t.Fatalf("palette %d is not cacheable", bi)
		}
		if signed := negateFirstZero(t, comps, base); encodePaletteKey(&signed) != k {
			t.Errorf("palette %d with a -0 component is keyed apart from the original", bi)
		}
		for _, c := range comps {
			p := base
			varyComponent(c.at(&p))
			if encodePaletteKey(&p) == k {
				t.Errorf("palette %d with %s changed has the original's key", bi, c.path)
			}
			if c.at(&p).CanFloat() {
				p = base
				c.at(&p).SetFloat(math.NaN())
				if encodePaletteKey(&p).cacheable() {
					t.Errorf("palette %d with a NaN %s is cacheable", bi, c.path)
				}
			}
		}
	}
}

// A palette keyed again is answered from the palettes keyed last only when it is == to one
// of them: a palette with any one component changed gets its own encoding's key, never a
// remembered one, and the original is answered with its own key again right after.
func TestRememberedPaletteKeysNeverCrossPalettes(t *testing.T) {
	comps := paletteComponents(t)
	for bi, base := range paletteKeyBases() {
		k := paletteKeyOf(&base)
		if k != encodePaletteKey(&base) {
			t.Fatalf("palette %d: remembered key differs from its encoding", bi)
		}
		if signed := negateFirstZero(t, comps, base); paletteKeyOf(&signed) != k {
			t.Errorf("palette %d with a -0 component, == to the original, got another key", bi)
		}
		for _, c := range comps {
			p := base
			varyComponent(c.at(&p))
			if got := paletteKeyOf(&p); got != encodePaletteKey(&p) || got == k {
				t.Errorf("palette %d with %s changed: key %v, its encoding %v, original %v", bi, c.path, got, encodePaletteKey(&p), k)
			}
			if got := paletteKeyOf(&base); got != k {
				t.Fatalf("palette %d keyed after a variant with %s changed: got the variant's key", bi, c.path)
			}
			if c.at(&p).CanFloat() {
				p = base
				c.at(&p).SetFloat(math.NaN())
				if paletteKeyOf(&p).cacheable() {
					t.Errorf("palette %d with a NaN %s is cacheable", bi, c.path)
				}
			}
		}
	}
}

// lastFieldVariants returns n palettes that differ only in the last component == compares,
// so telling them apart takes a full comparison.
func lastFieldVariants(n int) []Palette {
	pals := make([]Palette, n)
	for i := range pals {
		pals[i] = DefaultLightPalette()
		pals[i].Scrollbar.A = 0.5 + float64(i)/64
	}
	return pals
}

// More palettes than are remembered, differing only in their last component and keyed
// from several goroutines at once in different orders, each always get their own key.
func TestRememberedPaletteKeysUnderConcurrentUse(t *testing.T) {
	pals := lastFieldVariants(len(recentPaletteKeys.pals) * 3)
	want := make([]paletteKey, len(pals))
	seen := map[paletteKey]bool{}
	for i := range pals {
		want[i] = encodePaletteKey(&pals[i])
		if seen[want[i]] {
			t.Fatalf("variant %d shares a key with another variant", i)
		}
		seen[want[i]] = true
	}
	var wg sync.WaitGroup
	wrong := make(chan int, len(pals))
	for g := range 8 {
		wg.Go(func() {
			for n := range 40 * len(pals) {
				i := (g*7 + n*(1+g%3)) % len(pals)
				if i%5 == g%5 {
					i = g % 4 // keep a few palettes hot, so lookups hit as well as miss
				}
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
		t.Errorf("variant %d was given another palette's key", i)
	}
}

var paletteKeySink paletteKey

// BenchmarkPaletteKeyOf measures keying the palette every surface and widget of a frame
// keys: the theme's.
func BenchmarkPaletteKeyOf(b *testing.B) {
	p := DefaultDarkPalette()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		paletteKeySink = paletteKeyOf(&p)
	}
}

// BenchmarkPaletteKeyOfRotating keys more distinct palettes in turn than are remembered,
// so that every lookup encodes and hashes its palette.
func BenchmarkPaletteKeyOfRotating(b *testing.B) {
	pals := make([]Palette, 9)
	for i := range pals {
		pals[i] = BuildPalette(PaletteOptions{Mode: Mode(i % 2), ShadowIntensity: 0.01 * float64(i+1)})
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		paletteKeySink = paletteKeyOf(&pals[i%len(pals)])
	}
}

// BenchmarkPaletteKeyOfRotatingLastField is BenchmarkPaletteKeyOfRotating with palettes
// that differ only in their last component: each lookup compares every remembered palette
// in full before encoding its own.
func BenchmarkPaletteKeyOfRotatingLastField(b *testing.B) {
	pals := lastFieldVariants(9)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		paletteKeySink = paletteKeyOf(&pals[i%len(pals)])
	}
}

// BenchmarkNeoKittyWarmSurfacePaint repaints a set of Kitty surfaces whose strips are all
// cached: the per-surface cost of a frame once nothing needs rasterizing.
func BenchmarkNeoKittyWarmSurfacePaint(b *testing.B) {
	pal := DefaultLightPalette()
	set := textPerimeterBenchSet()
	buf := term.NewBuffer(196, 59)
	buf.Caps = fidelityKittyCaps(8, 15)
	bg := pal.BG.ToStyleColor()
	paint := func() {
		buf.Clear(bg)
		for _, x := range set {
			cfg := x.cfg
			cfg.RenderMode = RenderPixels
			PaintSurface(buf, x.r, cfg, pal, SourceTopLeft)
		}
	}
	resetStripCaches()
	paint()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		paint()
	}
}
