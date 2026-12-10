package neo

import (
	"math"
	"testing"

	"github.com/nickheyer/matrix/style"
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

// Sixel has no alpha: strips are composited over the background cells they cover and
// cached by a hash of exactly those cells, in a bounded cache.
func TestFidelityVariedBackgroundStripCache(t *testing.T) {
	pal := DefaultLightPalette()
	rect := term.Rect{X: 2, Y: 1, W: 12, H: 6}
	cfg := SurfaceVisual{Elevation: 3, Shadow: true, RenderMode: RenderPixels}
	paintAt := func(rect term.Rect, cfg SurfaceVisual, mut func(buf *term.Buffer)) *term.Buffer {
		buf := term.NewBuffer(16, 8)
		buf.Caps = fidelitySixelCaps(9, 18)
		for y := 0; y < buf.Height; y++ {
			for x := 0; x < buf.Width; x++ {
				buf.SetCell(x, y, term.Cell{Rune: ' ', Width: 1, BG: style.RGB(uint8(40+x*8), uint8(60+y*10), 120)})
			}
		}
		if mut != nil {
			mut(buf)
		}
		PaintSurface(buf, rect, cfg, pal, SourceTopLeft)
		return buf
	}
	paint := func(mut func(buf *term.Buffer)) *term.Buffer { return paintAt(rect, cfg, mut) }
	entries := func() (int, int) {
		surfaceStripCacheMu.RLock()
		defer surfaceStripCacheMu.RUnlock()
		return len(variedStripCache.m), variedStripCache.bytes
	}

	resetStripCaches()
	b1 := paint(nil)
	if len(b1.Images) != 4 {
		t.Fatalf("expected 4 Sixel strips, got %d", len(b1.Images))
	}
	if n, bytes := entries(); n != 1 || bytes <= 0 {
		t.Fatalf("first paint over a varied backdrop must add one entry, have %d (%d bytes)", n, bytes)
	}
	b2 := paint(nil)
	if n, _ := entries(); n != 1 {
		t.Fatalf("a repeated paint must hit the cache, have %d entries", n)
	}
	for i := range b1.Images {
		if b1.Images[i].Hash != b2.Images[i].Hash || string(b1.Images[i].Pixels.Pix) != string(b2.Images[i].Pixels.Pix) {
			t.Fatalf("strip %d: cached paint differs from the first one", i)
		}
	}
	// A cell the strips do not read is not part of the key...
	paint(func(buf *term.Buffer) {
		buf.SetCell(8, 4, term.Cell{Rune: ' ', Width: 1, BG: style.RGB(1, 2, 3)})
	})
	if n, _ := entries(); n != 1 {
		t.Fatalf("an interior cell must not change the key, have %d entries", n)
	}
	// ...and each one they do read is.
	for i, p := range [][2]int{{2, 1}, {13, 1}, {7, 2}, {2, 4}, {3, 4}, {12, 3}, {13, 6}, {9, 5}} {
		b := paint(func(buf *term.Buffer) {
			buf.SetCell(p[0], p[1], term.Cell{Rune: ' ', Width: 1, BG: style.RGB(250, 250, 0)})
		})
		if n, _ := entries(); n != 2+i {
			t.Fatalf("perimeter cell %v must change the key: have %d entries, want %d", p, n, 2+i)
		}
		same := true
		for k := range b.Images {
			same = same && b.Images[k].Hash == b1.Images[k].Hash
		}
		if same {
			t.Fatalf("perimeter cell %v changed but the strips did not", p)
		}
	}
	// The hash covers the cap cells of a 1-row surface too.
	capSnap := func(l, mid, r style.Color) *bgSnapshot {
		s := &bgSnapshot{}
		s.addInline(0, 0, l)
		s.addInline(2, 0, mid)
		s.addInline(5, 0, r)
		return s
	}
	h1 := hashPerimeterBG(term.Rect{W: 6, H: 1}, term.Rect{W: 6, H: 1}, capSnap(style.RGB(1, 1, 1), style.NoColor, style.RGB(2, 2, 2)), pal.BG)
	h2 := hashPerimeterBG(term.Rect{W: 6, H: 1}, term.Rect{W: 6, H: 1}, capSnap(style.RGB(1, 1, 1), style.NoColor, style.RGB(3, 2, 2)), pal.BG)
	h3 := hashPerimeterBG(term.Rect{W: 6, H: 1}, term.Rect{W: 6, H: 1}, capSnap(style.RGB(1, 1, 1), style.RGB(9, 9, 9), style.RGB(2, 2, 2)), pal.BG)
	if h1 == h2 || h1 != h3 {
		t.Fatal("1-row hash must cover exactly the two cap cells")
	}

	// Bounded by entry count and by bytes. Each backdrop here is a new entry; the smallest
	// surface with strips keeps the churn cheap.
	resetStripCaches()
	small3 := term.Rect{X: 2, Y: 1, W: 3, H: 3}
	for i := 0; i < maxVariedStripCacheEntries*3; i++ {
		b := paintAt(small3, SurfaceVisual{Elevation: 3, RenderMode: RenderPixels}, func(buf *term.Buffer) {
			buf.SetCell(2, 1, term.Cell{Rune: ' ', Width: 1, BG: style.RGB(uint8(i), uint8(i>>8), 7)})
		})
		if len(b.Images) != 4 {
			t.Fatalf("expected 4 Sixel strips on the 3x3 surface, got %d", len(b.Images))
		}
		if n, bytes := entries(); n > maxVariedStripCacheEntries || bytes > maxVariedStripCacheBytes || bytes <= 0 {
			t.Fatalf("after %d backdrops the cache holds %d entries, %d bytes", i+1, n, bytes)
		}
	}
	big := surfaceStripSet{strips: [4]cachedPixelStrip{{pb: term.NewPixelBuffer(2048, 2048)}}}
	before, _ := entries()
	putCachedSurfaceStrips(surfaceStripCacheKey{rectW: 999}, big)
	if after, _ := entries(); after != before {
		t.Fatal("a raster larger than a quarter of the byte budget must not be cached")
	}
	if _, ok := getCachedSurfaceStrips(surfaceStripCacheKey{rectW: 999}); ok {
		t.Fatal("the oversized raster was cached")
	}
	resetStripCaches()
	key := surfaceStripCacheKey{rectW: 998}
	small := surfaceStripSet{strips: [4]cachedPixelStrip{{pb: term.NewPixelBuffer(4, 4)}}}
	_, b0 := entries()
	putCachedSurfaceStrips(key, small)
	putCachedSurfaceStrips(key, small)
	if _, b1 := entries(); b1-b0 != small.byteSize() {
		t.Fatalf("replacing an entry must not double-count its bytes: %d", b1-b0)
	}
	// The main cache is bounded the same way.
	for i := 0; i < maxSurfaceStripCacheEntries+8; i++ {
		putCachedSurfaceStrips(surfaceStripCacheKey{rectW: 5000 + i, uniform: true}, small)
	}
	mid := surfaceStripSet{strips: [4]cachedPixelStrip{{pb: term.NewPixelBuffer(1024, 1024)}}}
	for i := 0; i < 40; i++ {
		putCachedSurfaceStrips(surfaceStripCacheKey{rectW: 9000 + i, uniform: true}, mid)
	}
	surfaceStripCacheMu.RLock()
	n, bytes := len(surfaceStripCache.m), surfaceStripCache.bytes
	surfaceStripCacheMu.RUnlock()
	if n > maxSurfaceStripCacheEntries || bytes > maxSurfaceStripCacheBytes || bytes <= 0 {
		t.Fatalf("main cache grew to %d entries, %d bytes", n, bytes)
	}
	resetStripCaches()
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

// BenchmarkPaletteKeyOf measures keying the palette every surface and widget of a frame
// keys: the theme's.
func BenchmarkPaletteKeyOf(b *testing.B) {
	p := DefaultDarkPalette()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		paletteKeySink = paletteKeyOf(&p)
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
