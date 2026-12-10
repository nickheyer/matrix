// Package render3d renders triangle meshes in Matrix terminal applications.
//
// A [Mesh] is an indexed triangle mesh. [Decode] and [LoadFile] read Wavefront OBJ (with MTL
// material colors), STL, PLY, OFF and glTF 2.0 files into one under resource [Limits], and
// [Encode] writes one as PLY. A [Renderer] rasterizes a mesh into a graphics.PixelBuffer with
// per-pixel lighting, supersampled anti-aliasing and hidden-line wireframes, in parallel and
// without allocating per frame. [Viewport] is the widget: it shows a mesh through Kitty or
// Sixel graphics or one of the cell-glyph [Method]s, and orbits and zooms with the mouse and
// keyboard. A [Store] keeps a library of imported models next to the built-in shapes.
//
// Importers name the package explicitly, since its directory is not a Go identifier:
//
//	import "github.com/nickheyer/matrix/graphics/render3d"
package render3d
