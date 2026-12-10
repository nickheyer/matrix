package render3d

import (
	"math"
	"runtime"
	"time"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
)

// Shading selects how a mesh is drawn.
type Shading uint8

const (
	// Solid shades the surface with per-pixel lighting.
	Solid Shading = iota
	// Wireframe draws the visible wire edges, hiding those behind the surface.
	Wireframe
	// SolidWire draws the shaded surface with its visible wire edges on top.
	SolidWire
	// Points draws the visible vertices as round dots.
	Points
)

// String returns the name of the shading.
func (s Shading) String() string {
	switch s {
	case Wireframe:
		return "Wireframe"
	case SolidWire:
		return "Solid + wire"
	case Points:
		return "Points"
	default:
		return "Solid"
	}
}

// Shadings returns every shading in display order.
func Shadings() []Shading { return []Shading{Solid, Wireframe, SolidWire, Points} }

// MaxSamples is the largest supersampling factor [Options.Samples] accepts.
const MaxSamples = 4

// Options configures one [Renderer.Render] call. The zero value draws a solid, lit, aliased
// image on a transparent background with square pixels.
type Options struct {
	Shading     Shading
	Samples     int     // Supersampling per axis (N gives NxN samples per pixel), 1 to MaxSamples; 0 means 1
	PixelAspect float64 // Width of an output pixel divided by its height; 0 means 1
	Up          UpAxis
	Cull        bool        // Skip back faces instead of lighting them from behind
	Base        style.Color // Surface color of meshes without vertex colors; unset means a light gray
	Background  style.Color // Unset leaves the background transparent
	Near        style.Color // Wire and point color nearest the camera; unset means white
	Far         style.Color // Wire and point color farthest from the camera; unset means a dim gray
	LineWidth   float64     // Wire width in pixels; 0 scales with the image size
	PointSize   float64     // Point diameter in pixels; 0 scales with the image size
	Workers     int         // Goroutines to render with; 0 means GOMAXPROCS
}

// RenderStats describes one rendered frame.
type RenderStats struct {
	Width, Height int // Output pixels
	Samples       int // Supersampling per axis
	Triangles     int // Triangles rasterized after culling and clipping
	Lines         int // Wire segments drawn
	Points        int // Points drawn
	Duration      time.Duration
}

// Renderer draws meshes into pixel buffers. It owns its scratch memory, which it reuses so
// that rendering the same mesh at the same size again allocates nothing. The zero value is
// ready to use. A Renderer is not safe for concurrent use; meshes must not be modified while
// they are drawn.
type Renderer struct {
	st *renderState
}

// Render draws m as seen by cam into dst, replacing its contents. dst holds straight-alpha
// sRGB; pixels the mesh does not cover are transparent unless opts.Background is set.
func (r *Renderer) Render(dst *graphics.PixelBuffer, m *Mesh, cam Camera, opts Options) RenderStats {
	start := time.Now()
	if dst == nil || dst.Width <= 0 || dst.Height <= 0 {
		return RenderStats{}
	}
	if r.st == nil {
		r.st = &renderState{}
	}
	st := r.st
	stats := RenderStats{Width: dst.Width, Height: dst.Height, Samples: clampSamples(opts.Samples)}
	st.begin(dst, m, cam, opts, stats.Samples, r.workerCount(opts.Workers))
	if !st.empty() {
		r.frame(st)
		stats.Triangles, stats.Lines, stats.Points = st.counts()
	} else {
		st.clearOutput()
	}
	st.end()
	stats.Duration = time.Since(start)
	return stats
}

func (r *Renderer) frame(st *renderState) {
	r.run(st, phaseVertices, st.vertexJobs())
	r.run(st, phaseTriangles, len(st.chunks))
	if st.overlay() {
		r.run(st, phaseSegments, len(st.segChunks))
	}
	r.run(st, phaseRaster, st.bands)
	if st.opts.Shading == Points {
		r.run(st, phasePointVisibility, len(st.segChunks))
	}
	if st.overlay() {
		r.run(st, phaseOverlay, st.bands)
	}
}

func clampSamples(n int) int {
	return min(max(n, 1), MaxSamples)
}

func (r *Renderer) workerCount(n int) int {
	if n <= 0 {
		n = runtime.GOMAXPROCS(0)
	}
	return max(1, n)
}

// autoLineWidth and autoPointSize keep wires and points in proportion to the image.
func autoLineWidth(w, h int) float64 { return max(1, float64(min(w, h))/320) }

func autoPointSize(w, h int) float64 { return max(1.6, float64(min(w, h))/90) }

func colorOr(c, fallback style.Color) style.Color {
	if c.IsSet() {
		return c
	}
	return fallback
}

func finiteOr(v, fallback float64) float64 {
	if v > 0 && !math.IsInf(v, 0) {
		return v
	}
	return fallback
}
