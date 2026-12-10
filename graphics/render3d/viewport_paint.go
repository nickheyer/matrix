package render3d

import (
	"math"
	"sync"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/term"
)

const (
	restSampleBudget = 2 << 20
	cellSamples      = 2
	asciiSamples     = 2
	movingSamples    = 1
)

var rendererPool = sync.Pool{
	New: func() any { return &Renderer{} },
}

// frameSpec is everything a viewport paint needs, captured at render time.
type frameSpec struct {
	mesh    *Mesh
	cam     Camera
	opts    Options
	method  Method
	moving  bool
	samples int
	budget  int
	sixel   int
	dark    bool
	id      uint32
	onStats func(ViewportStats)
}

// paintKey identifies a rendered frame; a paint with the same key shows the cached frame.
type paintKey struct {
	mesh   *Mesh
	cam    Camera
	opts   Options
	method Method
	cols   int
	rows   int
	w, h   int
	moving bool
	dark   bool
}

// paintCache keeps the last frame so repaints without a change cost no rendering. A native
// frame at rest is a buffer of its own that is never written again once placed; frames while
// moving and cell frames reuse one working buffer, and a native one is placed from a pooled
// copy.
type paintCache struct {
	mu    sync.Mutex
	key   paintKey
	frame *graphics.PixelBuffer
	work  *graphics.PixelBuffer
	mask  []bool
	hash  uint64
	stats ViewportStats
}

func (pc *paintCache) draw(buf *term.Buffer, rect term.Rect, spec frameSpec) {
	if spec.mesh == nil || rect.Empty() {
		return
	}
	method := spec.method.Resolve(buf.Caps)
	key, opts := frameKey(buf.Caps, rect, spec, method)
	pc.mu.Lock()
	fresh := key != pc.key || pc.frame == nil
	if fresh {
		pc.render(key, spec, opts)
	}
	stats := pc.stats
	pc.show(buf, rect, method, spec)
	pc.mu.Unlock()
	if fresh && spec.onStats != nil {
		spec.onStats(stats)
	}
}

// frameKey sizes the frame: cell methods at their natural sub-cell resolution, native
// methods at full resolution at rest and within the pixel budget while moving.
func frameKey(caps term.Capabilities, rect term.Rect, spec frameSpec, method Method) (paintKey, Options) {
	sx, sy := method.Subcells(caps)
	w, h := rect.W*sx, rect.H*sy
	opts := spec.opts
	opts.PixelAspect = method.PixelAspect(caps)
	opts.Samples = cellSamples
	moving := false
	switch {
	case method == MethodASCII:
		opts.Samples = asciiSamples
	case method.Native() && spec.moving:
		budget := spec.budget
		if method == MethodSixel {
			budget = spec.sixel
		}
		if w*h > budget {
			k := math.Sqrt(float64(budget) / float64(w*h))
			w, h = max(1, int(float64(w)*k)), max(1, int(float64(h)*k))
		}
		opts.Samples, moving = movingSamples, true
	case method.Native():
		opts.Samples = spec.samples
		if opts.Samples <= 0 {
			opts.Samples = min(max(int(math.Sqrt(restSampleBudget/float64(w*h))), 1), 2)
		}
	}
	key := paintKey{
		mesh: spec.mesh, cam: spec.cam, opts: opts, method: method,
		cols: rect.W, rows: rect.H, w: w, h: h, moving: moving, dark: spec.dark,
	}
	return key, opts
}

func (pc *paintCache) render(key paintKey, spec frameSpec, opts Options) {
	var pb *graphics.PixelBuffer
	if key.method.Native() && !key.moving {
		pb = graphics.NewPixelBuffer(key.w, key.h)
	} else {
		if pc.work == nil {
			pc.work = graphics.NewPixelBuffer(0, 0)
		}
		pc.work.Resize(key.w, key.h)
		pb = pc.work
	}
	r := rendererPool.Get().(*Renderer)
	rs := r.Render(pb, spec.mesh, spec.cam, opts)
	rendererPool.Put(r)
	if key.method == MethodBraille {
		pc.mask = dither(pb, opts.Shading == Solid || opts.Shading == SolidWire, spec.dark, pc.mask)
	}
	if key.method.Native() {
		pc.hash = pb.ContentHash()
	}
	pc.key, pc.frame = key, pb
	pc.stats = ViewportStats{Method: key.method, Moving: key.moving, RenderStats: rs}
}

func (pc *paintCache) show(buf *term.Buffer, rect term.Rect, method Method, spec frameSpec) {
	switch {
	case method == MethodASCII:
		drawASCII(buf, rect, pc.frame, spec.dark)
	case method.Native() && pc.frame == pc.work:
		pb := buf.AcquirePixels(pc.frame.Width, pc.frame.Height)
		copy(pb.Pix, pc.frame.Pix)
		buf.DrawImagePrehashed(spec.id, rect, pb, pc.hash, method.mode())
		buf.ReleasePixels(pb)
	case method.Native():
		buf.DrawImagePrehashed(spec.id, rect, pc.frame, pc.hash, method.mode())
	default:
		buf.DrawImageWithID(spec.id, rect, pc.frame, method.mode())
	}
}
