package neo

import (
	"hash/maphash"
	"math"
	"sync"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

const (
	// Pixel caches are bounded by entry count and by pixel bytes; when either limit is hit
	// half of the entries are dropped (repeatedly, until the new entry fits).
	maxSurfaceStripCacheEntries = 512
	maxSurfaceStripCacheBytes   = 64 << 20
	maxWidgetPixelCacheEntries  = 512
	// Widget strips are keyed by their value (a progress bar's fill, a slider's position), so
	// an animated wide control mints a new full-width strip per frame.
	maxWidgetPixelCacheBytes = 32 << 20
	// Strips rasterized over a varied backdrop (Sixel only: it has no alpha) are keyed by the
	// backdrop cells they sample. Those keys churn whenever the page behind an overlay
	// changes, so that cache is kept smaller.
	maxVariedStripCacheEntries = 128
	maxVariedStripCacheBytes   = 24 << 20
)

type cachedPixelStrip struct {
	pb   *term.PixelBuffer
	hash uint64
}

type surfaceStripSet struct {
	strips [4]cachedPixelStrip
}

type surfaceVisualKey struct {
	elevation    int
	pressed      bool
	convex       bool
	glass        bool
	filled       bool
	opaque       bool
	tinted       bool
	borderless   bool
	rounded      Radius
	color        ColorRole
	skeleton     bool
	shadow       bool
	hovered      bool
	focused      bool
	active       bool
	hasCustomBG  bool
	customBG     OKLCHColor
	pulsePhase   float64
	wave         float64
	waveCoalesce bool
	waveElev     int
	// A running state transition: progress and the state being left.
	tweenT float64
	from   surfaceStateKey
}

// surfaceStateKey is the interaction state of a surface, the part of its visual that a
// transition interpolates.
type surfaceStateKey struct {
	elevation                         int
	pressed, hovered, focused, active bool
}

func makeSurfaceVisualKey(cfg SurfaceVisual) surfaceVisualKey {
	k := surfaceVisualKey{
		elevation:  cfg.Elevation,
		pressed:    cfg.Pressed,
		convex:     cfg.Convex,
		glass:      cfg.Glass,
		filled:     cfg.Filled,
		opaque:     cfg.Opaque,
		tinted:     cfg.Tinted,
		borderless: cfg.Borderless,
		rounded:    cfg.Rounded,
		color:      cfg.Color,
		skeleton:   cfg.Skeleton,
		shadow:     cfg.Shadow,
		hovered:    cfg.Hovered,
		focused:    cfg.Focused,
		active:     cfg.Active,
	}
	if cfg.CustomBG != nil {
		k.hasCustomBG = true
		k.customBG = *cfg.CustomBG
	}
	if cfg.Skeleton {
		k.pulsePhase = cfg.PulsePhase
	}
	if cfg.Wave > 0 && !cfg.Skeleton {
		// The quantized phase is what the shader evaluates, so equal keys mean equal pixels.
		k.wave = quantizeWave(cfg.Wave)
		k.waveCoalesce = cfg.WaveCoalesce
		k.waveElev = cfg.waveElev
	}
	if f := cfg.tweenFrom; f != nil {
		k.tweenT = cfg.tweenT
		k.from = surfaceStateKey{elevation: f.Elevation, pressed: f.Pressed, hovered: f.Hovered, focused: f.Focused, active: f.Active}
	}
	return k
}

type surfaceStripCacheKey struct {
	rectW, rectH   int
	bodyW, bodyH   int
	halo           int
	vis            surfaceVisualKey
	pal            paletteKey
	src            LightSource
	proto          term.GraphicsMode
	bufCW, bufCH   int
	physCW, physCH int
	// uniform reports that every perimeter cell shares bgRGB; otherwise bgHash identifies the
	// exact per-cell background colors the strips sampled.
	uniform bool
	bgRGB   [3]uint8
	bgHash  uint64
}

type widgetPixelCacheKey struct {
	tag            uint32
	w, h           int
	i0, i1         int
	f0, f1         float64
	b0, b1, b2, b3 bool
	c0, c1         OKLCHColor
	pal            paletteKey
	src            LightSource
	proto          term.GraphicsMode
	bufCW, bufCH   int
	physCW, physCH int
}

// paletteKey is what a [Palette] contributes to a pixel cache key: two independent 64-bit
// maphash digests of its canonical field encoding (both signed zeros written as +0), so equal
// NaN-free palettes always produce the same key.
type paletteKey struct {
	h1, h2 uint64
	// nan is NaN for a palette with a NaN component. Such a palette is not equal to itself,
	// and neither is a cache key holding nan: pixelCache.put drops it and no lookup finds it.
	nan float64
}

// cacheable reports whether k can identify cache entries (its palette has no NaN component).
func (k paletteKey) cacheable() bool {
	return k.nan == 0
}

var (
	paletteHashSeed1 = maphash.MakeSeed()
	paletteHashSeed2 = maphash.MakeSeed()
)

// recentPaletteKeys remembers the keys of the last few palettes keyed. Every surface and
// widget of a frame keys the same one or two palettes (the theme's, and its disabled-border
// variant), and telling a palette apart with == costs a fraction of encoding and hashing it.
// Palettes that are == always have the same key: the encoding writes -0 as +0 (the one
// difference == does not see), and a palette holding a NaN is == to nothing, nor is it kept.
var recentPaletteKeys struct {
	mu   sync.RWMutex
	pals [4]Palette
	keys [4]paletteKey
	used int // slots filled
	next int // slot the next palette keyed takes
}

// paletteKeyOf returns the cache identity of *p, depending only on its field values at the
// time of the call (with -0 normalized to +0 and any NaN component marked uncacheable).
func paletteKeyOf(p *Palette) paletteKey {
	r := &recentPaletteKeys
	r.mu.RLock()
	for i := 0; i < r.used; i++ {
		if r.pals[i] == *p {
			k := r.keys[i]
			r.mu.RUnlock()
			return k
		}
	}
	r.mu.RUnlock()
	k := encodePaletteKey(p)
	if k.cacheable() {
		r.mu.Lock()
		r.pals[r.next], r.keys[r.next] = *p, k
		r.next = (r.next + 1) % len(r.pals)
		r.used = min(r.used+1, len(r.pals))
		r.mu.Unlock()
	}
	return k
}

// encodePaletteKey hashes the canonical encoding of *p's fields: one word per scalar, a
// float as its IEEE bits with -0 written as +0.
func encodePaletteKey(p *Palette) paletteKey {
	colors := [...]*OKLCHColor{
		&p.BG, &p.BGHover, &p.BGTinted, &p.BGTintedHover, &p.BGSecondary, &p.BGSecondaryHover, &p.BGInset, &p.Backdrop, &p.BackdropFilled,
		&p.ShadowLight, &p.ShadowDark,
		&p.FG, &p.FGInverse, &p.FGHighlight, &p.FGSecondary, &p.FGHover, &p.FGDisabled, &p.FGHighlightBG,
		&p.FGHighlightStrong, &p.FGActive, &p.FGHoverActive, &p.FGSecondaryHover, &p.FGSecondaryHighlight,
		&p.Border, &p.BorderFocused, &p.BorderHighlight, &p.BorderDisabled,
		&p.GlassBG, &p.GlassBGHover, &p.GlassBGTinted, &p.GlassBGTintedHover, &p.GlassShadowLight, &p.GlassShadowDark, &p.GlassBorder, &p.GlassBorderFlat, &p.GlassBorderFlatHighlight, &p.FilledBorder,
		&p.Primary, &p.Primary50, &p.Secondary, &p.Error, &p.Error50, &p.Warning, &p.Success, &p.Success50, &p.Default, &p.Error75, &p.ErrorHighlight, &p.SuccessHighlight,
		&p.Close, &p.CloseHover, &p.CloseFocused, &p.CloseBGHover, &p.CloseBGFocused,
		&p.Skeleton, &p.GlassSkeleton, &p.Scrollbar,
	}
	var w [2 + 4*len(colors)]uint64
	w[0] = uint64(p.Mode)
	w[1] = math.Float64bits(p.ShadowIntensity)
	for i, c := range colors {
		w[2+4*i] = math.Float64bits(c.L)
		w[3+4*i] = math.Float64bits(c.C)
		w[4+4*i] = math.Float64bits(c.H)
		w[5+4*i] = math.Float64bits(c.A)
	}
	const signBit, expBits, fracBits = 1 << 63, 0x7FF << 52, 1<<52 - 1
	for i := 1; i < len(w); i++ {
		switch b := w[i]; {
		case b == signBit:
			w[i] = 0
		case b&expBits == expBits && b&fracBits != 0:
			return paletteKey{nan: math.NaN()}
		}
	}
	return paletteKey{
		h1: maphash.Comparable(paletteHashSeed1, w),
		h2: maphash.Comparable(paletteHashSeed2, w),
	}
}

// pixelCache is a map of rasterized pixels (or other derived values) bounded by entry count
// and by the bytes its values hold.
type pixelCache[K comparable, V interface{ byteSize() int }] struct {
	m          map[K]V
	bytes      int
	maxEntries int
	maxBytes   int
}

func (c *pixelCache[K, V]) put(k K, v V) {
	if k != k {
		// A key holding a NaN (a NaN progress value, a palette built from a NaN color) is not
		// equal to itself: it could never be found again, nor deleted by eviction.
		return
	}
	size := v.byteSize()
	if size > c.maxBytes/4 {
		return
	}
	if old, ok := c.m[k]; ok {
		c.bytes -= old.byteSize()
		delete(c.m, k)
	}
	for len(c.m) > 0 && (len(c.m) >= c.maxEntries || c.bytes+size > c.maxBytes) {
		n := 0
		for key, old := range c.m {
			if n&1 == 0 {
				c.bytes -= old.byteSize()
				delete(c.m, key)
			}
			n++
		}
	}
	c.m[k] = v
	c.bytes += size
}

func (c *pixelCache[K, V]) reset() {
	clear(c.m)
	c.bytes = 0
}

// stripCache is a bounded map of rasterized surface strip sets.
type stripCache = pixelCache[surfaceStripCacheKey, surfaceStripSet]

var (
	surfaceStripCacheMu sync.RWMutex
	// surfaceStripCache holds strips that do not depend on what is behind the surface, or sit
	// on a uniform background; variedStripCache holds those keyed by a background hash.
	surfaceStripCache = stripCache{m: make(map[surfaceStripCacheKey]surfaceStripSet, 128), maxEntries: maxSurfaceStripCacheEntries, maxBytes: maxSurfaceStripCacheBytes}
	variedStripCache  = stripCache{m: make(map[surfaceStripCacheKey]surfaceStripSet, 32), maxEntries: maxVariedStripCacheEntries, maxBytes: maxVariedStripCacheBytes}

	widgetPixelCacheMu sync.RWMutex
	widgetPixelCache   = pixelCache[widgetPixelCacheKey, cachedPixelStrip]{m: make(map[widgetPixelCacheKey]cachedPixelStrip, 128), maxEntries: maxWidgetPixelCacheEntries, maxBytes: maxWidgetPixelCacheBytes}
)

func surfaceStripCacheFor(k surfaceStripCacheKey) *stripCache {
	if k.uniform {
		return &surfaceStripCache
	}
	return &variedStripCache
}

func getCachedSurfaceStrips(k surfaceStripCacheKey) (surfaceStripSet, bool) {
	surfaceStripCacheMu.RLock()
	v, ok := surfaceStripCacheFor(k).m[k]
	surfaceStripCacheMu.RUnlock()
	return v, ok
}

func putCachedSurfaceStrips(k surfaceStripCacheKey, v surfaceStripSet) {
	surfaceStripCacheMu.Lock()
	surfaceStripCacheFor(k).put(k, v)
	surfaceStripCacheMu.Unlock()
}

func (s surfaceStripSet) byteSize() int {
	n := 0
	for _, st := range s.strips {
		if st.pb != nil {
			n += len(st.pb.Pix)
		}
	}
	return n
}

// bgSnapshot holds the terminal background colors sampled from the perimeter cells a
// surface's border or Sixel strips depend on, avoiding full-rect snapshots when the
// active render path reads only end-caps, a 1-cell border ring, or nothing at all.
type bgSnapshot struct {
	inlineN int
	inlineX [3]int
	inlineY [3]int
	inlineC [3]style.Color
	rect    term.Rect
	ring    int
	full    bool
	cells   []style.Color
}

func (s *bgSnapshot) addInline(x, y int, c style.Color) {
	if !c.IsSet() || s.inlineN >= len(s.inlineC) {
		return
	}
	s.inlineX[s.inlineN] = x
	s.inlineY[s.inlineN] = y
	s.inlineC[s.inlineN] = c
	s.inlineN++
}

func sampleRingSnapshot(buf *term.Buffer, r term.Rect, ring int, clip *term.Rect) bgSnapshot {
	if buf == nil || r.Empty() || ring <= 0 {
		return bgSnapshot{}
	}
	if clip != nil {
		if r.Intersect(*clip).Empty() {
			return bgSnapshot{}
		}
		if 2*ring < r.W && 2*ring < r.H &&
			clip.X >= r.X+ring && clip.X+clip.W <= r.X+r.W-ring &&
			clip.Y >= r.Y+ring && clip.Y+clip.H <= r.Y+r.H-ring {
			return bgSnapshot{}
		}
	}
	read := func(x, y int) style.Color {
		if clip != nil && !clip.Contains(x, y) {
			return style.NoColor
		}
		return buf.At(x, y).BG
	}
	w, h := r.W, r.H
	full := 2*ring >= w || 2*ring >= h
	if full {
		cells := make([]style.Color, w*h)
		for dy := 0; dy < h; dy++ {
			for dx := 0; dx < w; dx++ {
				cells[dy*w+dx] = read(r.X+dx, r.Y+dy)
			}
		}
		return bgSnapshot{rect: r, ring: ring, full: true, cells: cells}
	}
	k := ring
	cells := make([]style.Color, 2*k*w+(h-2*k)*(2*k))
	for dy := 0; dy < k; dy++ {
		for dx := 0; dx < w; dx++ {
			cells[dy*w+dx] = read(r.X+dx, r.Y+dy)
			cells[k*w+dy*w+dx] = read(r.X+dx, r.Y+h-k+dy)
		}
	}
	midBase := 2 * k * w
	for y := r.Y + k; y < r.Y+h-k; y++ {
		rowBase := midBase + (y-(r.Y+k))*(2*k)
		for dx := 0; dx < k; dx++ {
			cells[rowBase+dx] = read(r.X+dx, y)
			cells[rowBase+k+dx] = read(r.X+w-k+dx, y)
		}
	}
	return bgSnapshot{rect: r, ring: k, cells: cells}
}

func (s *bgSnapshot) ringIndex(cx, cy int) int {
	rx := cx - s.rect.X
	ry := cy - s.rect.Y
	w, h := s.rect.W, s.rect.H
	if rx < 0 || rx >= w || ry < 0 || ry >= h {
		return -1
	}
	if s.full {
		return ry*w + rx
	}
	k := s.ring
	if ry < k {
		return ry*w + rx
	}
	if ry >= h-k {
		return k*w + (ry-(h-k))*w + rx
	}
	base := 2*k*w + (ry-k)*(2*k)
	if rx < k {
		return base + rx
	}
	if rx >= w-k {
		return base + k + (rx - (w - k))
	}
	return -1
}

func (s *bgSnapshot) at(cx, cy int) style.Color {
	if s == nil {
		return style.NoColor
	}
	for i := 0; i < s.inlineN; i++ {
		if s.inlineX[i] == cx && s.inlineY[i] == cy {
			return s.inlineC[i]
		}
	}
	if len(s.cells) == 0 {
		return style.NoColor
	}
	if idx := s.ringIndex(cx, cy); idx >= 0 && idx < len(s.cells) {
		return s.cells[idx]
	}
	return style.NoColor
}

// hashPerimeterBG hashes (FNV-1a 64) the background color of every cell the perimeter strips
// of rect sample, in strip order, so two surfaces over identical backdrops share one raster.
func hashPerimeterBG(rect, body term.Rect, snapshotBG *bgSnapshot, fallback OKLCHColor) uint64 {
	fb := fallbackRGBBytes(fallback)
	h := uint64(14695981039346656037)
	add := func(x, y int) {
		c := resolveSnapshotRGBBytes(snapshotBG, x, y, fb)
		for _, v := range c {
			h ^= uint64(v)
			h *= 1099511628211
		}
	}
	if body.H == 1 {
		add(body.X, body.Y)
		add(body.X+body.W-1, body.Y)
		return h
	}
	halo := body.X - rect.X
	rows := halo + 1
	cols := halo + 1
	for dy := 0; dy < rows; dy++ {
		for x := rect.X; x < rect.X+rect.W; x++ {
			add(x, rect.Y+dy)
		}
	}
	for dy := 0; dy < rows; dy++ {
		for x := rect.X; x < rect.X+rect.W; x++ {
			add(x, rect.Y+rect.H-rows+dy)
		}
	}
	for y := rect.Y + rows; y < rect.Y+rect.H-rows; y++ {
		for dx := 0; dx < cols; dx++ {
			add(rect.X+dx, y)
		}
		for dx := 0; dx < cols; dx++ {
			add(rect.X+rect.W-cols+dx, y)
		}
	}
	return h
}

func getCachedWidgetStrip(k widgetPixelCacheKey) (cachedPixelStrip, bool) {
	widgetPixelCacheMu.RLock()
	v, ok := widgetPixelCache.m[k]
	widgetPixelCacheMu.RUnlock()
	return v, ok
}

func putCachedWidgetStrip(k widgetPixelCacheKey, v cachedPixelStrip) {
	widgetPixelCacheMu.Lock()
	widgetPixelCache.put(k, v)
	widgetPixelCacheMu.Unlock()
}

func (s cachedPixelStrip) byteSize() int {
	if s.pb == nil {
		return 0
	}
	return len(s.pb.Pix)
}

func newCachedPixelStrip(pb *term.PixelBuffer) cachedPixelStrip {
	if pb == nil {
		return cachedPixelStrip{}
	}
	return cachedPixelStrip{
		pb:   pb,
		hash: pb.ContentHash(),
	}
}

func resolveSnapshotRGBBytes(snapshotBG *bgSnapshot, cx, cy int, fb [3]uint8) [3]uint8 {
	if c := snapshotBG.at(cx, cy); c.IsSet() {
		r, g, b := c.ResolveRGB()
		return [3]uint8{r, g, b}
	}
	return fb
}

func fallbackRGBBytes(fallback OKLCHColor) [3]uint8 {
	r, g, b, _ := fallback.ToSRGB()
	return [3]uint8{srgbFloatToByte(r), srgbFloatToByte(g), srgbFloatToByte(b)}
}

// isUniformPerimeterBG reports whether every perimeter cell touched by native pixel strips
// shares the exact same background RGB color, allowing O(1) strip cache lookup & symmetry reuse.
func isUniformPerimeterBG(rect, body term.Rect, cfg SurfaceVisual, snapshotBG *bgSnapshot, fallback OKLCHColor) ([3]uint8, [3]float64, bool) {
	fb := fallbackRGBBytes(fallback)
	if body.H == 1 {
		if body.W < 2 {
			return fb, [3]float64{}, false
		}
		first := resolveSnapshotRGBBytes(snapshotBG, body.X, body.Y, fb)
		right := resolveSnapshotRGBBytes(snapshotBG, body.X+body.W-1, body.Y, fb)
		if first != right {
			return fb, [3]float64{}, false
		}
		if cfg.Glass {
			mid := resolveSnapshotRGBBytes(snapshotBG, body.X+1, body.Y, fb)
			if mid != first {
				return fb, [3]float64{}, false
			}
		}
		return first, [3]float64{float64(first[0]) / 255.0, float64(first[1]) / 255.0, float64(first[2]) / 255.0}, true
	}

	halo := body.X - rect.X
	rows := halo + 1
	cols := halo + 1
	if rows*2 > rect.H || cols*2 > rect.W {
		return fb, [3]float64{}, false
	}

	first := resolveSnapshotRGBBytes(snapshotBG, rect.X, rect.Y, fb)
	// Check top and bottom strip rows.
	for dy := 0; dy < rows; dy++ {
		ty := rect.Y + dy
		by := rect.Y + rect.H - rows + dy
		for x := rect.X; x < rect.X+rect.W; x++ {
			if resolveSnapshotRGBBytes(snapshotBG, x, ty, fb) != first ||
				resolveSnapshotRGBBytes(snapshotBG, x, by, fb) != first {
				return fb, [3]float64{}, false
			}
		}
	}
	// Check middle left and right strip columns.
	for y := rect.Y + rows; y < rect.Y+rect.H-rows; y++ {
		for dx := 0; dx < cols; dx++ {
			lx := rect.X + dx
			rx := rect.X + rect.W - cols + dx
			if resolveSnapshotRGBBytes(snapshotBG, lx, y, fb) != first ||
				resolveSnapshotRGBBytes(snapshotBG, rx, y, fb) != first {
				return fb, [3]float64{}, false
			}
		}
	}
	return first, [3]float64{float64(first[0]) / 255.0, float64(first[1]) / 255.0, float64(first[2]) / 255.0}, true
}
