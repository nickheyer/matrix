// Package term provides terminal backend abstractions, double-buffered cell
// grids, zero-allocation ANSI frame diffing, escape sequence parsing, startup
// capability probing, and unified pixel/sub-cell graphics.
//
// Applications run against [UnixTerminal], [WindowsTerminal], or headless
// [MemoryTerminal] via [Terminal] and optional extension interfaces
// ([CapabilityProvider], [CapabilityApplier], [AltScreenController],
// [ClipboardReader]). Frame updates are rasterized into [Buffer] and flushed
// incrementally by [DiffRenderer], while [PixelBuffer] supports Kitty Graphics,
// DEC Sixel, and Unicode sub-cell blitters.
//
// Kitty graphics are emitted through a content-addressed terminal image store:
// each unique pixel buffer is uploaded once (zlib-compressed) under a recycled
// image id and then shown with placement commands, so [ImagePlacement] values
// that share pixels share one upload, clipped or overlay-occluded images only
// narrow [ImagePlacement.Src], and a placement that survives a frame is replaced
// atomically instead of being deleted and re-created. Within a frame every upload
// is written before the first placement change.
//
// Frames are bracketed as DEC 2026 synchronized updates. Konsole repaints as soon
// as such an update begins, drawing its live image placements over the previous
// frame's text, so for it ([Capabilities.SyncHold]) the update is instead kept
// open between frames ([DiffRenderer.SyncHold]) and each frame is painted once,
// when it ends.
//
// A terminal can drop stored images on its own (kitty frees them when the
// alternate screen is re-entered after a suspend, Konsole when its scrollback is
// cleared). [DiffRenderer.Resize] therefore forgets the store, and placements are
// sent with q=1 so a failed one comes back as a [KittyGraphicsEvent]: pass its id
// to [DiffRenderer.ReportGraphicsError] and call [DiffRenderer.InvalidateGraphics]
// to have the next frame upload everything again (the runtime engine does this).
package term
