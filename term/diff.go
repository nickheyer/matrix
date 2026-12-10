package term

import (
	"io"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/graphics/sixel"
	"github.com/nickheyer/matrix/style"
)

// CursorShape controls the hardware terminal cursor appearance.
type CursorShape uint8

// CursorShape constants select the hardware terminal cursor glyph shape.
const (
	CursorBlock CursorShape = iota
	CursorBar
	CursorUnderline
)

// CursorState describes the desired hardware cursor position & visibility.
type CursorState struct {
	X, Y    int
	Visible bool
	Shape   CursorShape
}

// DiffStats captures telemetry for each flushed terminal frame (displayed in DevTools).
type DiffStats struct {
	CellsChanged int
	TotalCells   int
	BytesWritten int
	DiffDuration time.Duration
	FullRedraw   bool
	// RowsScrolled is the number of rows the terminal was told to move instead of having them
	// written again (see [DiffRenderer.NoScrollRegions]).
	RowsScrolled int
}

// prevSixelState remembers one Sixel image painted by the previous frame. Sixel pixels live in
// the cell grid itself, so they must be re-emitted whenever their cells are rewritten.
type prevSixelState struct {
	ID   uint32
	Rect Rect
	Hash uint64
	Src  graphics.PixelRect
}

// dirtyRun is a horizontal span of cells rewritten during the current frame.
type dirtyRun struct {
	x0, x1 int // [x0, x1)
}

// DiffRenderer performs double-buffered, zero-allocation ANSI cell diffing with DEC 2026 sync output
// and diffed native Kitty/Sixel graphics placements.
//
// Kitty graphics are driven through a content-addressed terminal image store: every unique pixel
// buffer is uploaded once and then displayed with tiny placement commands, placements that
// survive a frame are replaced atomically (never deleted and re-created), and a forced full cell
// redraw never re-uploads images.
type DiffRenderer struct {
	Front      *Buffer
	Back       *Buffer
	Profile    style.ColorProfile
	SyncOutput bool
	// SyncHold keeps the terminal's synchronized update open BETWEEN frames: a frame is written
	// as [frame][end][begin] instead of [begin][frame][end]. It is for terminals that repaint as
	// soon as an update begins, from live image state ([Capabilities.SyncHold], Konsole): there
	// the usual bracketing guarantees one paint of a half-applied frame whenever the frame
	// spans more than one PTY read, while a frame arriving inside an already open update is
	// painted exactly once, when it ends. Only honoured together with SyncOutput; the open
	// update is closed by [DiffRenderer.ClearGraphics] and by the terminal backend on restore.
	SyncHold bool
	Cursor   CursorState

	// Inline draws the frame as a block of rows in the terminal's normal screen, starting on
	// the line the cursor is on when the first frame is written, instead of addressing the whole
	// screen: everything above the block (the shell prompt, earlier output, the scrollback)
	// stays untouched, and the block is left on screen when the program exits. The block is as
	// tall as the renderer's buffers ([DiffRenderer.SetInlineHeight]). Because the block's
	// position on the screen is not known - and moves whenever the screen scrolls - an inline
	// renderer never uses absolute cursor addressing: every move is relative to the block row
	// the cursor is known to be on.
	Inline bool

	// NoScrollRegions turns off scrolling with the terminal. By default, when rows of the last
	// frame reappear a few lines further up or down (a list, a log or an editor scrolled), a
	// full-screen renderer has the terminal move them (scroll margins with delete / insert
	// line) and writes only what scrolled into view. Inline frames and frames with native
	// images on screen are always written in full. Setting MATRIX_SCROLL=off in the environment
	// turns it off for every renderer.
	NoScrollRegions bool

	// KittyStoreBudget caps the raw RGBA bytes kept stored in a Kitty terminal (placed plus
	// cached-for-reuse images). Values <= 0 select DefaultKittyStoreBudget; values above
	// MaxKittyStoreBudget are clamped to it.
	KittyStoreBudget int

	// Now is the clock used for image-store bookkeeping (upload times, the quarantine of freed
	// ids, the window in which an error reply counts as the terminal refusing an image). Nil
	// selects time.Now; the runtime engine installs its own clock so tests stay deterministic.
	Now func() time.Time

	out       []byte
	hasRender bool
	syncHeld  bool // A synchronized update was left open by the previous frame
	// Hardware cursor state the terminal shows after the last frame that was handed out, so a
	// frame whose only change is the cursor (hidden, moved, reshaped) is still written and an
	// unchanged one is not.
	cursorShown  bool
	cursorAt     CursorState
	cursorStyled bool // A DECSCUSR shape was sent; ClearGraphics resets it on exit
	kitty        kitty.Store
	prevSixel    []prevSixelState
	sixelStale   bool // Re-emit every Sixel image on the next frame

	// Inline block state: the rows currently reserved on the terminal (0 before the first
	// frame), the block row the terminal cursor is on, and whether everything from the block's
	// first row down must be erased before the next frame (the terminal was resized, which
	// reflows whatever was on screen).
	inlineRows  int
	inlineRow   int
	inlineErase bool

	// Per-frame record of rewritten cell spans, grouped by row (only tracked while native
	// pixel graphics are on screen).
	runs     []dirtyRun
	rowStart []int

	// Scratch for finding rows the terminal can scroll (scroll.go).
	scrollVotes []uint8
	scrollCost  []int32

	inlineMove func(buf []byte, row, col int) []byte // d.appendMove, bound once
}

// NewDiffRenderer creates a double-buffered renderer of size w x h.
func NewDiffRenderer(w, h int, profile style.ColorProfile) *DiffRenderer {
	return &DiffRenderer{
		Front:      NewBuffer(w, h),
		Back:       NewBuffer(w, h),
		Profile:    profile,
		SyncOutput: true,
		out:        make([]byte, 0, 64*1024),
	}
}

// Resize resizes both front and back buffers and forces a clean full redraw on next flush.
func (d *DiffRenderer) Resize(w, h int) {
	d.Front.Resize(w, h)
	d.Back.Resize(w, h)
	d.hasRender = false
	d.inlineErase = d.Inline && d.inlineRows > 0
	// Nothing the terminal held before can be trusted any more. A resize may have moved or
	// clipped live placements, and the same event is delivered after a suspend/resume, where
	// re-entering the alternate screen makes kitty free every stored image.
	d.InvalidateGraphics()
}

// SetInlineHeight changes the number of rows of an [DiffRenderer.Inline] block. The next frame
// reserves the additional rows below the block (scrolling the screen if it has to) or erases
// the rows it gave up, and repaints the block.
func (d *DiffRenderer) SetInlineHeight(h int) {
	if h < 1 {
		h = 1
	}
	if h == d.Back.Height {
		return
	}
	w := d.Back.Width
	d.Front.Resize(w, h)
	d.Back.Resize(w, h)
	d.hasRender = false
}

// ResetInline makes the next frame start a new inline block at the terminal's current cursor
// position and forget the previous one, which stays where it is. It is for the moment the
// program gets the terminal back after a suspend: the shell has written below the old block
// and the cursor is wherever the shell left it.
func (d *DiffRenderer) ResetInline() {
	d.inlineRows, d.inlineRow, d.inlineErase = 0, 0, false
	d.hasRender = false
}

// appendMove appends a cursor move to the 1-based cell (row, col) of the frame.
func (d *DiffRenderer) appendMove(buf []byte, row, col int) []byte {
	if !d.Inline {
		return appendCursorPos(buf, row, col)
	}
	if dy := (row - 1) - d.inlineRow; dy > 0 {
		// Down with line feeds, not CUD: where a cursor-down stops at the bottom of the screen,
		// a line feed scrolls, so the cursor keeps its place in the block even when the block's
		// last rows are gone (a window made shorter before the program has heard of it).
		for ; dy > 0; dy-- {
			buf = append(buf, '\n')
		}
	} else if dy < 0 {
		buf = append(buf, '\x1b', '[')
		buf = strconv.AppendInt(buf, int64(-dy), 10)
		buf = append(buf, 'A')
	}
	d.inlineRow = row - 1
	if col <= 1 {
		return append(buf, '\r')
	}
	buf = append(buf, '\x1b', '[')
	buf = strconv.AppendInt(buf, int64(col), 10)
	return append(buf, 'G')
}

// appendInlineLayout makes the rows reserved on the terminal match an inline block of height
// rows. The first frame claims the line the cursor is on and the lines below it; line feeds
// reserve them, scrolling the screen when the block does not fit below the cursor. A block that
// grows reserves the extra rows the same way, from its last row; one that shrinks erases the
// rows it gives up.
func (d *DiffRenderer) appendInlineLayout(buf []byte, height int) []byte {
	if d.inlineErase {
		// After a resize nothing below the block's first row can be trusted: the terminal may
		// have cut the rows below the cursor when the window got shorter (Konsole, xterm with
		// NorthWest gravity), so the block's rows are erased and reserved again from its first
		// row like a new block's, scrolling the screen if they no longer fit below it.
		buf = append(buf, SeqResetSGR...)
		buf = d.appendMove(buf, 1, 1)
		buf = append(buf, "\x1b[J"...)
		for i := 1; i < height; i++ {
			buf = append(buf, '\n')
		}
		d.inlineRow, d.inlineRows, d.inlineErase = height-1, height, false
		return buf
	}
	switch {
	case d.inlineRows == 0:
		buf = append(buf, '\r')
		for i := 1; i < height; i++ {
			buf = append(buf, '\n')
		}
		d.inlineRow = height - 1
	case height > d.inlineRows:
		buf = d.appendMove(buf, d.inlineRows, 1)
		for i := d.inlineRows; i < height; i++ {
			buf = append(buf, '\n')
		}
		d.inlineRow = height - 1
	case height < d.inlineRows:
		buf = append(buf, SeqResetSGR...)
		for row := height; row < d.inlineRows; row++ {
			buf = d.appendMove(buf, row+1, 1)
			buf = append(buf, "\x1b[2K"...)
		}
	}
	d.inlineRows = height
	return buf
}

// InvalidateGraphics forgets which images the terminal is believed to store. Call it whenever
// the terminal may have lost them without the renderer issuing the commands itself: re-entering
// the alternate screen (kitty frees every stored image), a terminal-side "clear scrollback"
// (Konsole empties its image map), or an error reply to a placement.
//
// The next frame uploads every image it places again under ids that are not in use, puts every
// placement, and only then deletes-and-frees everything stored before, so the byte stream never
// passes through a state with a surface missing; if the terminal had already dropped the old
// images those frees are harmless no-ops. Sixel images are re-emitted as well.
func (d *DiffRenderer) InvalidateGraphics() {
	d.kitty.Invalidate()
	d.sixelStale = true
}

// ReportGraphicsError records an error reply ([KittyGraphicsEvent] with OK == false) for the
// terminal image id the renderer allocated. It returns true when the reply concerns an image
// the renderer still believes stored, in which case [DiffRenderer.GraphicsLossPending] turns
// true and the caller should invalidate and redraw; replies about images that were already
// forgotten are ignored. An image the terminal refuses again right after a fresh upload is
// drawn with the HalfBlock text fallback for a while instead of being retried forever.
func (d *DiffRenderer) ReportGraphicsError(imageID uint32) bool {
	return d.kitty.ReportError(imageID, d.clock())
}

// GraphicsLossPending reports whether the terminal has reported losing a stored image since
// the last [DiffRenderer.InvalidateGraphics].
func (d *DiffRenderer) GraphicsLossPending() bool {
	return d.kitty.LossPending()
}

func (d *DiffRenderer) clock() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// demoteRejectedImages rasterizes Kitty placements of images the terminal keeps refusing into
// HalfBlock cells and drops their native placement, so they stay visible instead of being
// re-uploaded and re-rejected forever.
func (d *DiffRenderer) demoteRejectedImages(now time.Time) {
	kept := d.Back.Images[:0]
	for i := range d.Back.Images {
		img := d.Back.Images[i]
		pb := img.Pixels
		validKitty := img.Protocol == graphics.ModeKitty && pb != nil && pb.Width > 0 && pb.Height > 0 &&
			len(pb.Pix) >= pb.Width*pb.Height*4 && !img.Rect.Empty()
		if validKitty && d.kitty.Rejected(kitty.PlanUpload(&img).Key, now) {
			d.Back.blitPlacementCells(img, img.Rect)
			continue
		}
		kept = append(kept, img)
	}
	clear(d.Back.Images[len(kept):])
	d.Back.Images = kept
	d.Back.images.n = -1
}

// keepSixelOffLastRow takes the frame's last row away from every Sixel image that reaches it:
// that row of the image is drawn with half-block cells instead, and the native image ends one
// row higher. A Sixel image that touches the bottom row of the screen makes the terminal scroll
// the whole screen up by a line (xterm does, whatever the image's pixel height and with or
// without the cursor-placement mode 8452), which shifts everything the renderer believes to be
// on screen.
func (d *DiffRenderer) keepSixelOffLastRow() {
	last := d.Back.Height - 1
	if last < 0 {
		return
	}
	for i := range d.Back.Images {
		if img := &d.Back.Images[i]; img.Protocol == graphics.ModeSixel && img.Rect.Y+img.Rect.H > last {
			d.Back.OccludeProtocolImagesInRect(Rect{X: 0, Y: last, W: d.Back.Width, H: 1}, graphics.ModeSixel)
			return
		}
	}
}

// ClearGraphics deletes every Kitty placement this renderer created and frees every image it
// stored in the terminal (useful on exit). Images owned by other programs are left untouched.
// Terminal state the renderer changed on its own (a held synchronized update, the cursor shape
// requested through [CursorState.Shape]) is restored to the terminal's defaults as well.
func (d *DiffRenderer) ClearGraphics(w io.Writer) error {
	d.prevSixel = d.prevSixel[:0]
	buf := d.out[:0]
	if d.syncHeld {
		// Close the synchronized update a held frame left open.
		buf = append(buf, SeqEndSyncOutput...)
		d.syncHeld = false
	}
	if d.cursorStyled && w != nil {
		// DECSCUSR 0: back to the user's configured cursor shape.
		buf = append(buf, "\x1b[0 q"...)
		d.cursorStyled = false
	}
	if !d.kitty.Active() || w == nil {
		d.kitty.Reset()
	} else {
		buf = d.kitty.Free(buf)
	}
	if d.Inline && d.inlineRows > 0 && w != nil {
		// Leave the block on screen and hand the terminal back with the cursor on the line
		// below it, where the shell prints its next prompt.
		buf = append(buf, SeqResetSGR...)
		buf = d.appendMove(buf, d.inlineRows, 1)
		buf = append(buf, "\r\n"...)
		// The block is forgotten: a later frame starts a new one there and draws all of it.
		d.inlineRows, d.inlineRow = 0, 0
		d.hasRender = false
	}
	d.out = buf
	if len(buf) == 0 || w == nil {
		return nil
	}
	_, err := w.Write(buf)
	return err
}

// DiffAndFlush diffs Back against Front, encodes minimal ANSI sequences, writes once to w,
// and updates Front to match Back.
func (d *DiffRenderer) DiffAndFlush(w io.Writer, forceFull bool) (DiffStats, error) {
	start := time.Now()
	out, stats := d.DiffEncode(forceFull)
	var err error
	if len(out) > 0 && w != nil {
		_, err = w.Write(out)
		stats.DiffDuration = time.Since(start)
	}
	return stats, err
}

// DiffEncode diffs Back against Front, encodes minimal ANSI sequences into the renderer's reusable
// internal slice, and updates Front to match Back without performing I/O. The returned slice is
// valid until the next DiffEncode/DiffAndFlush/ClearGraphics call; nil is returned when nothing
// needs to be written to the terminal.
func (d *DiffRenderer) DiffEncode(forceFull bool) ([]byte, DiffStats) {
	start := time.Now()
	if !d.hasRender {
		forceFull = true
	}

	d.syncFrontLinks()

	buf := d.out[:0]
	width := d.Back.Width
	height := d.Back.Height
	total := width * height
	changed := 0

	hold := d.SyncOutput && d.SyncHold
	if d.SyncOutput && !hold {
		buf = append(buf, SeqBeginSyncOutput...)
	}
	// Hide cursor during frame paint to avoid visual cursor jumping.
	buf = append(buf, "\x1b[?25l"...)

	// A frame that turns out to have nothing to write is discarded, and with it every cursor
	// move it encoded: the tracked inline cursor row must then stay what the terminal has.
	inlineRowBefore, inlineRowsBefore, inlineEraseBefore := d.inlineRow, d.inlineRows, d.inlineErase
	fullRedraw := forceFull
	if d.Inline {
		buf = d.appendInlineLayout(buf, height)
		if forceFull {
			// A full inline repaint erases the block's rows and then draws only what is on
			// them: the frame is diffed against blank rows instead of being written cell by
			// cell. Unlike a full-screen frame, an inline block never pads its rows with
			// spaces up to the right edge, which a terminal would re-wrap into extra lines
			// when the window is made narrower later.
			buf = append(buf, SeqResetSGR...)
			blank := Cell{Rune: ' ', Width: 1, FG: style.Default, BG: style.Default}
			for y := 0; y < height; y++ {
				buf = d.appendMove(buf, y+1, 1)
				buf = append(buf, "\x1b[2K"...)
				row := d.Front.Cells[y*width : (y+1)*width]
				for i := range row {
					row[i] = blank
				}
				d.Back.DirtyRows[y] = true
			}
			if len(d.prevSixel) > 0 {
				d.sixelStale = true
			}
			forceFull = false
		}
	} else if forceFull {
		buf = append(buf, "\x1b[0m\x1b[H"...)
	}

	now := start
	if d.Now != nil {
		now = d.Now()
	}
	if d.kitty.RejectCount() > 0 && len(d.Back.Images) > 0 {
		d.demoteRejectedImages(now)
	}
	d.keepSixelOffLastRow()

	hasGraphics := len(d.Back.Images) > 0 || d.kitty.Pending() || len(d.prevSixel) > 0
	graphicsEmitted := false
	if hasGraphics {
		// Sixel pixels occupy the cell grid: a removed, moved, or modified Sixel image must have
		// its vacated cells rewritten. (Kitty placements float above the grid and need nothing.)
		if !forceFull {
			for _, old := range d.prevSixel {
				cur, found := findSixelPlacement(d.Back.Images, old.ID)
				if !found || cur.Rect != old.Rect || cur.Hash != old.Hash || graphics.NormalizeSourceRect(cur.Pixels, cur.Src) != old.Src {
					d.invalidateFrontRect(old.Rect)
				}
			}
		}
		if cap(d.rowStart) < height+1 {
			d.rowStart = make([]int, height+1)
		}
		d.rowStart = d.rowStart[:height+1]
		d.runs = d.runs[:0]
	}

	// Rows that only moved are moved by the terminal; the loop below then finds them in place.
	rowsScrolled := 0
	if !forceFull && !d.Inline && !hasGraphics && !d.NoScrollRegions && !scrollRegionsOff {
		buf, rowsScrolled = d.appendScrolls(buf)
	}

	termX, termY := -1, -1
	var curFG, curBG, curUL style.Color
	var curAttrs style.TextAttr
	var curLink uint32
	sgrKnown := false

	for y := 0; y < height; y++ {
		if hasGraphics {
			d.rowStart[y] = len(d.runs)
		}
		if !forceFull && !d.Back.DirtyRows[y] {
			continue
		}
		rowBase := y * width
		back := d.Back.Cells[rowBase : rowBase+width]
		front := d.Front.Cells[rowBase : rowBase+width]
		for x := 0; x < width; x++ {
			idx := rowBase + x
			nc := &back[x]
			if !forceFull && sameCell(nc, &front[x]) {
				continue
			}
			// Continuation cell of a wide char: its leading cell at x-1 already advanced the cursor by 2.
			if nc.Width == 0 {
				front[x] = *nc
				continue
			}

			changed++
			if termX != x || termY != y {
				if termY == y && termX >= 0 && termX < x {
					// The cursor is on this row, left of the cell: step over the unchanged
					// cells in between instead of addressing the cell absolutely.
					gap := back[termX:x]
					if sgrKnown && !hasGraphics && len(gap) <= maxBridgedGap &&
						bridgeable(gap, curAttrs, curFG, curBG, curUL, curLink) {
						buf = appendBridge(buf, gap)
					} else {
						buf = appendCursorForward(buf, len(gap))
					}
				} else {
					buf = d.appendMove(buf, y+1, x+1)
				}
				termX, termY = x, y
			}

			// Handle OSC 8 hyperlink transitions.
			if nc.LinkID != curLink {
				if nc.LinkID == 0 {
					buf = append(buf, "\x1b]8;;\x1b\\"...)
				} else {
					buf = append(buf, "\x1b]8;;"...)
					buf = appendOSC8URI(buf, d.Back.LinkURL(nc.LinkID))
					buf = append(buf, "\x1b\\"...)
				}
				curLink = nc.LinkID
			}

			// Emit minimal SGR deltas.
			emitRune := nc.Rune
			emitFG := nc.FG
			emitBG := nc.BG
			if sgrKnown && nc.Grapheme == "" {
				// 1. Plain space FG elision: terminal never draws foreground on spaces without
				// underline, strikethrough, or reverse, so keep curFG warm and skip 38;2;R;G;B.
				if (emitRune == ' ' || emitRune == 0) &&
					nc.Attrs&(style.AttrUnderline|style.AttrCurlyUnderline|style.AttrDottedUnderline|style.AttrDashedUnderline|style.AttrStrikethrough|style.AttrReverse) == 0 {
					emitFG = curFG
				} else if emitRune == '▀' && nc.Attrs&^style.AttrReverse == 0 && nc.Attrs == curAttrs &&
					nc.UnderlineColor == curUL && d.Profile != style.ProfileNone &&
					isPaletteOrRGB(emitFG) && isPaletteOrRGB(emitBG) &&
					emitFG != curFG && emitBG != curBG && (emitFG == curBG || emitBG == curFG) {
					// 2. HalfBlock FG/BG flip: U+2580 (top=FG, bot=BG) is bit-identical to U+2584
					// (top=BG, bot=FG), reusing active SGR color and saving 17-34 bytes per match.
					// Only concrete colours are interchangeable between the two slots: the
					// terminal's default foreground and default background differ, and dim,
					// bold, blink, underline, and strikethrough only affect the foreground.
					emitRune = '▄'
					emitFG, emitBG = emitBG, emitFG
				}
			}
			if !sgrKnown || nc.Attrs != curAttrs || emitFG != curFG || emitBG != curBG || nc.UnderlineColor != curUL {
				buf = d.appendSGRDiff(buf, sgrKnown, curAttrs, curFG, curBG, curUL, nc.Attrs, emitFG, emitBG, nc.UnderlineColor)
				curAttrs = nc.Attrs
				curFG = emitFG
				curBG = emitBG
				curUL = nc.UnderlineColor
				sgrKnown = true
			}

			// Write glyph bytes directly without allocations. A cell only ever holds a printable
			// glyph: C0/C1 control characters and DEL (text drawn straight from untrusted
			// documents) are shown as U+FFFD so they can never act as terminal control functions.
			substituted := false
			switch {
			case nc.Grapheme != "":
				if graphemePrintable(nc.Grapheme) {
					buf = append(buf, nc.Grapheme...)
				} else {
					buf = append(buf, "\uFFFD"...)
					substituted = true
				}
			case emitRune == 0:
				buf = append(buf, ' ')
			case emitRune >= 0x20 && emitRune < 0x7f:
				buf = append(buf, byte(emitRune))
			case emitRune < 0xa0 || !utf8.ValidRune(emitRune):
				buf = append(buf, "\uFFFD"...)
				substituted = true
			default:
				buf = utf8.AppendRune(buf, emitRune)
			}

			adv := int(nc.Width)
			if adv < 1 {
				adv = 1
			}
			// Re-anchor terminal cursor after ambiguous emoji / wide glyphs so emulator width
			// quirks (e.g. U+1F5A5 without FE0F) can never shift subsequent columns on the row.
			if substituted || nc.Width == 2 || nc.Grapheme != "" || nc.Rune >= 0x1F000 || (nc.Rune >= 0x2600 && nc.Rune <= 0x27BF) {
				termX = -1
			} else {
				termX += adv
			}
			d.Front.Cells[idx] = *nc
			if hasGraphics {
				// Record the rewritten span so native placements over it can be refreshed.
				if n := len(d.runs); n > d.rowStart[y] && d.runs[n-1].x1 == x {
					d.runs[n-1].x1 = x + adv
				} else {
					d.runs = append(d.runs, dirtyRun{x0: x, x1: x + adv})
				}
			}
		}
		d.Back.DirtyRows[y] = false
	}

	if curLink != 0 {
		buf = append(buf, "\x1b]8;;\x1b\\"...)
	}

	// Emit native pixel graphics (Kitty / Sixel) after cell updates.
	if hasGraphics {
		d.rowStart[height] = len(d.runs)

		// Kitty: upload unseen pixels, (re)place changed slots, then delete what was replaced.
		var kittyEmitted bool
		d.kitty.Move = nil
		if d.Inline {
			if d.inlineMove == nil {
				d.inlineMove = d.appendMove
			}
			d.kitty.Move = d.inlineMove
		}
		buf, kittyEmitted = d.kitty.Encode(buf, d.Back.Images, d.KittyStoreBudget, now, d.cellsTouched)
		graphicsEmitted = graphicsEmitted || kittyEmitted

		// Sixel: re-emit new/changed images and images whose cells were rewritten.
		prevSixel := d.prevSixel
		var nextSixel []prevSixelState
		for i := range d.Back.Images {
			img := &d.Back.Images[i]
			if img.Protocol != graphics.ModeSixel {
				continue
			}
			src := graphics.NormalizeSourceRect(img.Pixels, img.Src)
			state := prevSixelState{ID: img.ID, Rect: img.Rect, Hash: img.Hash, Src: src}
			nextSixel = append(nextSixel, state)
			if !forceFull && !d.sixelStale && slices.Contains(prevSixel, state) && !d.cellsTouched(img.Rect) {
				continue
			}
			// DEC Sixel renders at literal 1:1 terminal pixels (no cell scaling like Kitty), so
			// resolve the crop and scale to the exact cell-fitted pixel size at emission time.
			cw, ch := graphics.SubcellDimensions(graphics.ModeSixel, d.Back.Caps.GraphicsCaps())
			px := img.ResolvePixels(img.Rect.W*cw, img.Rect.H*ch)
			if px == nil || px.Width <= 0 || px.Height <= 0 {
				continue
			}
			buf = d.appendMove(buf, img.Rect.Y+1, img.Rect.X+1)
			if d.Inline {
				// Where a Sixel image leaves the cursor differs between terminals; an inline
				// frame has to know, so the cursor is put back where the image started.
				buf = append(buf, SeqSaveCursor...)
				buf = sixel.AppendImage(buf, px)
				buf = append(buf, SeqRestoreCursor...)
			} else {
				buf = sixel.AppendImage(buf, px)
			}
			graphicsEmitted = true
		}
		d.prevSixel = append(d.prevSixel[:0], nextSixel...)
		d.sixelStale = false

		// Front mirrors what the terminal now shows, including its native placements.
		clear(d.Front.Images)
		d.Front.Images = append(d.Front.Images[:0], d.Back.Images...)
		for i := range d.Front.Images {
			notePixelHolder(d.Front.Images[i].Pixels, d.Front)
		}
	}

	// Restore hardware cursor if requested (e.g. focused TextInput).
	wantCursor := d.Cursor.Visible && d.Cursor.X >= 0 && d.Cursor.Y >= 0 && d.Cursor.X < width && d.Cursor.Y < height
	if d.Inline && d.inlineRows > 0 {
		// Between frames an inline block leaves the cursor on its last row, or - when the frame
		// shows the cursor somewhere inside the block - at least remembers that row in the
		// terminal's saved-cursor slot (DECSC). Whatever writes to the terminal next without
		// this renderer knowing then starts below the block instead of in the middle of it:
		// a crash message, another process, or the shell when the program is suspended (the
		// terminal backend restores the saved position first, see [SeqRestoreCursor]).
		buf = d.appendMove(buf, d.inlineRows, 1)
		buf = append(buf, SeqSaveCursor...)
	}
	if wantCursor {
		switch d.Cursor.Shape {
		case CursorBar:
			buf = append(buf, "\x1b[6 q"...)
		case CursorUnderline:
			buf = append(buf, "\x1b[4 q"...)
		default:
			buf = append(buf, "\x1b[2 q"...)
		}
		buf = d.appendMove(buf, d.Cursor.Y+1, d.Cursor.X+1)
		buf = append(buf, "\x1b[?25h"...)
	}
	// The frame hides the cursor while it paints, so hiding, moving, or reshaping the cursor is
	// a change that must reach the terminal even when no cell changed.
	cursorChanged := wantCursor != d.cursorShown ||
		(wantCursor && (d.Cursor.X != d.cursorAt.X || d.Cursor.Y != d.cursorAt.Y || d.Cursor.Shape != d.cursorAt.Shape))

	if d.SyncOutput {
		// Ending the update is what makes the terminal paint this frame. A held update is
		// reopened at once so the next frame also arrives inside one.
		buf = append(buf, SeqEndSyncOutput...)
		if hold {
			buf = append(buf, SeqBeginSyncOutput...)
		}
	} else if d.syncHeld {
		// Synchronized output was switched off while an update was held open.
		buf = append(buf, SeqEndSyncOutput...)
	}

	d.out = buf
	d.hasRender = true

	var out []byte
	if len(buf) > 0 && (changed > 0 || rowsScrolled > 0 || fullRedraw || cursorChanged || graphicsEmitted || d.syncHeld != hold) {
		out = buf
		d.syncHeld = hold
		d.cursorShown = wantCursor
		d.cursorAt = d.Cursor
		if wantCursor {
			d.cursorStyled = true
		}
	} else {
		d.inlineRow, d.inlineRows, d.inlineErase = inlineRowBefore, inlineRowsBefore, inlineEraseBefore
	}

	stats := DiffStats{
		CellsChanged: changed,
		TotalCells:   total,
		// What is handed to the terminal, not what was encoded: a frame with nothing to say is
		// discarded together with the cursor-hide and sync brackets it started with.
		BytesWritten: len(out),
		DiffDuration: time.Since(start),
		FullRedraw:   fullRedraw,
		RowsScrolled: rowsScrolled,
	}
	return out, stats
}

// isPaletteOrRGB reports whether c names a concrete colour (as opposed to "unset" or the
// terminal's default foreground/background).
func isPaletteOrRGB(c style.Color) bool {
	return c.Kind == style.ColorRGB || c.Kind == style.ColorANSI256 || c.Kind == style.ColorANSI16
}

// graphemePrintable reports whether a grapheme cluster contains no C0/C1 control character or DEL.
func graphemePrintable(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || (c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f) {
			return false
		}
	}
	return true
}

// appendOSC8URI appends uri as an OSC 8 hyperlink target. The target may only contain bytes
// 0x21-0x7E, so everything else (controls that could end the sequence early and inject others,
// spaces, non-ASCII UTF-8) is percent-encoded.
func appendOSC8URI(buf []byte, uri string) []byte {
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(uri); i++ {
		c := uri[i]
		if c > 0x20 && c < 0x7f {
			buf = append(buf, c)
		} else {
			buf = append(buf, '%', hex[c>>4], hex[c&0x0f])
		}
	}
	return buf
}

// staleLinkID marks a front cell whose hyperlink target does not exist in the frame being
// diffed. No Buffer ever hands this id out, so the cell differs from whatever replaces it.
const staleLinkID = ^uint32(0)

// syncFrontLinks makes the link ids of the front buffer's cells mean what they mean in the
// frame about to be diffed, and gives Front that frame's hyperlink table.
//
// A LinkID is an index into the table of the Buffer that interned it, and Buffer.Clear starts
// that table over: the next frame numbers its links in the order it happens to draw them. The
// ids Front's cells carry were copied from an earlier Back frame, so comparing them with the
// new frame's ids as numbers would both miss a cell whose target changed while its id did not
// (the terminal would keep the old target) and rewrite cells whose target is the same under
// another id. While the table only grew (a frame painted in place appends to it) the ids are
// still valid; otherwise every front cell is renumbered to the new frame's id for its target.
// After this the cell comparisons of the diff and of the scroll detection compare targets.
func (d *DiffRenderer) syncFrontLinks() {
	back, front := d.Back.links, d.Front.links
	if len(front) == len(back) && slices.Equal(front, back) {
		return
	}
	if len(front) > len(back) || !slices.Equal(front, back[:len(front)]) {
		for i := range d.Front.Cells {
			c := &d.Front.Cells[i]
			if c.LinkID == 0 {
				continue
			}
			id, ok := uint32(0), false
			if int(c.LinkID) <= len(front) {
				id, ok = d.Back.linkMap[front[c.LinkID-1]]
			}
			if !ok {
				id = staleLinkID
			}
			c.LinkID = id
		}
	}
	d.Front.links = append(d.Front.links[:0], back...)
	if d.Front.linkMap == nil {
		d.Front.linkMap = make(map[string]uint32, len(back))
	}
	clear(d.Front.linkMap)
	for i, url := range back {
		d.Front.linkMap[url] = uint32(i + 1)
	}
}

// sameCell reports whether two cells are identical. It is Cell.Equal for the diff loop: it
// compares in place, cheapest and most often different fields first.
func sameCell(a, b *Cell) bool {
	return a.Rune == b.Rune &&
		a.FG == b.FG &&
		a.BG == b.BG &&
		a.Width == b.Width &&
		a.Attrs == b.Attrs &&
		a.UnderlineColor == b.UnderlineColor &&
		a.LinkID == b.LinkID &&
		a.Grapheme == b.Grapheme
}

// maxBridgedGap is the longest run of unchanged cells that is written again instead of being
// stepped over: a cursor-forward sequence takes 3 bytes for one cell and 4 for up to nine, so
// re-sending up to three single-byte cells is the shorter way across.
const maxBridgedGap = 3

// fgVisibleOnBlank are the attributes that make a blank cell show its foreground colour.
const fgVisibleOnBlank = underlineAttrs | style.AttrStrikethrough | style.AttrReverse

// bridgeable reports whether the unchanged cells of gap can be written again under the SGR
// state and hyperlink the terminal has active right now: each must be a single-byte glyph that
// looks exactly the same when printed with the current attributes and colours.
func bridgeable(gap []Cell, attrs style.TextAttr, fg, bg, ul style.Color, link uint32) bool {
	for i := range gap {
		c := &gap[i]
		if c.Width != 1 || c.Grapheme != "" || c.Attrs != attrs || c.BG != bg || c.UnderlineColor != ul || c.LinkID != link {
			return false
		}
		switch {
		case c.Rune == ' ' || c.Rune == 0:
			if c.FG != fg && attrs&fgVisibleOnBlank != 0 {
				return false
			}
		case c.Rune > ' ' && c.Rune < 0x7f:
			if c.FG != fg {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// appendBridge writes the cells of a bridgeable gap.
func appendBridge(buf []byte, gap []Cell) []byte {
	for i := range gap {
		if r := gap[i].Rune; r == 0 {
			buf = append(buf, ' ')
		} else {
			buf = append(buf, byte(r))
		}
	}
	return buf
}

// appendCursorForward appends CUF: move the cursor n cells to the right on its row.
func appendCursorForward(buf []byte, n int) []byte {
	buf = append(buf, '\x1b', '[')
	if n > 1 {
		buf = strconv.AppendInt(buf, int64(n), 10)
	}
	return append(buf, 'C')
}

func appendCursorPos(buf []byte, row, col int) []byte {
	buf = append(buf, '\x1b', '[')
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	buf = append(buf, 'H')
	return buf
}

func (d *DiffRenderer) invalidateFrontRect(r Rect) {
	vis := r.Intersect(Rect{W: d.Front.Width, H: d.Front.Height})
	if vis.Empty() {
		return
	}
	for y := vis.Y; y < vis.Y+vis.H; y++ {
		rowBase := y * d.Front.Width
		for x := vis.X; x < vis.X+vis.W; x++ {
			d.Front.Cells[rowBase+x].Rune = -1
		}
		if y < len(d.Back.DirtyRows) {
			d.Back.DirtyRows[y] = true
		}
	}
}

// cellsTouched reports whether any cell inside r was rewritten by the current frame's cell diff.
func (d *DiffRenderer) cellsTouched(r Rect) bool {
	if len(d.runs) == 0 {
		return false
	}
	y0 := max(r.Y, 0)
	y1 := min(r.Y+r.H, len(d.rowStart)-1)
	for y := y0; y < y1; y++ {
		for _, run := range d.runs[d.rowStart[y]:d.rowStart[y+1]] {
			if run.x0 < r.X+r.W && run.x1 > r.X {
				return true
			}
		}
	}
	return false
}

func findSixelPlacement(imgs []graphics.Placement, id uint32) (graphics.Placement, bool) {
	for _, img := range imgs {
		if img.ID == id && img.Protocol == graphics.ModeSixel {
			return img, true
		}
	}
	return graphics.Placement{}, false
}

// underlineAttrs are the mutually exclusive underline styles, which SGR 24 switches off together.
const underlineAttrs = style.AttrUnderline | style.AttrCurlyUnderline | style.AttrDottedUnderline | style.AttrDashedUnderline

// appendSGRDiff appends the SGR sequence that takes the terminal from the old attributes and
// colours to the new ones (nothing at all when they already match). known is false when the
// terminal's state is not known, which forces a reset.
//
// Attributes that go away are switched off individually (SGR 22-29) so the colours can stay as
// they are; a full reset would have to send both colours again, at up to 17 bytes each. Only when
// no colour would have to follow it is the reset the shorter form.
func (d *DiffRenderer) appendSGRDiff(
	buf []byte,
	known bool,
	oldAttrs style.TextAttr, oldFG, oldBG, oldUL style.Color,
	newAttrs style.TextAttr, newFG, newBG, newUL style.Color,
) []byte {
	start := len(buf)
	buf = append(buf, '\x1b', '[')

	colors := d.Profile != style.ProfileNone
	removed := oldAttrs &^ newAttrs
	reset := !known
	if !reset && removed != 0 {
		reset = !colors || (!isPaletteOrRGB(newFG) && !isPaletteOrRGB(newBG) &&
			!(d.Profile == style.ProfileTrueColor && isPaletteOrRGB(newUL)))
	}
	if reset {
		buf = append(buf, '0')
		oldAttrs, removed = 0, 0
		oldFG, oldBG, oldUL = style.Default, style.Default, style.NoColor
	}

	if removed != 0 {
		if removed&(style.AttrBold|style.AttrDim) != 0 {
			// One code ends both intensities; whichever is still wanted is set again below.
			buf = appendSGRParam(buf, start, "22")
			oldAttrs &^= style.AttrBold | style.AttrDim
		}
		if removed&style.AttrItalic != 0 {
			buf = appendSGRParam(buf, start, "23")
		}
		if removed&underlineAttrs != 0 {
			buf = appendSGRParam(buf, start, "24")
			oldAttrs &^= underlineAttrs
		}
		if removed&style.AttrBlink != 0 {
			buf = appendSGRParam(buf, start, "25")
		}
		if removed&style.AttrReverse != 0 {
			buf = appendSGRParam(buf, start, "27")
		}
		if removed&style.AttrStrikethrough != 0 {
			buf = appendSGRParam(buf, start, "29")
		}
		oldAttrs &^= removed
	}

	if added := newAttrs &^ oldAttrs; added != 0 {
		if added.Has(style.AttrBold) {
			buf = appendSGRParam(buf, start, "1")
		}
		if added.Has(style.AttrDim) {
			buf = appendSGRParam(buf, start, "2")
		}
		if added.Has(style.AttrItalic) {
			buf = appendSGRParam(buf, start, "3")
		}
		if added.Has(style.AttrUnderline) {
			buf = appendSGRParam(buf, start, "4")
		}
		if added.Has(style.AttrCurlyUnderline) {
			buf = appendSGRParam(buf, start, "4:3")
		}
		if added.Has(style.AttrDottedUnderline) {
			buf = appendSGRParam(buf, start, "4:4")
		}
		if added.Has(style.AttrDashedUnderline) {
			buf = appendSGRParam(buf, start, "4:5")
		}
		if added.Has(style.AttrBlink) {
			buf = appendSGRParam(buf, start, "5")
		}
		if added.Has(style.AttrReverse) {
			buf = appendSGRParam(buf, start, "7")
		}
		if added.Has(style.AttrStrikethrough) {
			buf = appendSGRParam(buf, start, "9")
		}
	}

	if colors {
		if !sameTerminalColor(newFG, oldFG) {
			buf = d.appendColor(appendSGRParam(buf, start, ""), newFG, false)
		}
		if !sameTerminalColor(newBG, oldBG) {
			buf = d.appendColor(appendSGRParam(buf, start, ""), newBG, true)
		}
		if d.Profile == style.ProfileTrueColor && !sameTerminalColor(newUL, oldUL) {
			if isPaletteOrRGB(newUL) {
				r, g, b := newUL.ResolveRGB()
				buf = appendSGRParam(buf, start, "58:2::")
				buf = strconv.AppendUint(buf, uint64(r), 10)
				buf = append(buf, ':')
				buf = strconv.AppendUint(buf, uint64(g), 10)
				buf = append(buf, ':')
				buf = strconv.AppendUint(buf, uint64(b), 10)
			} else {
				// The underline colour went back to the default (underline drawn in the text
				// colour): SGR 59, or the previous cell's colour would stay active.
				buf = appendSGRParam(buf, start, "59")
			}
		}
	}

	if len(buf) == start+2 {
		// Nothing actually changed (e.g. a colour difference under ProfileNone): drop the CSI.
		return buf[:start]
	}
	return append(buf, 'm')
}

// appendSGRParam appends one parameter to the SGR sequence that starts at buf[start],
// separating it from the parameter before it.
func appendSGRParam(buf []byte, start int, param string) []byte {
	if len(buf) > start+2 {
		buf = append(buf, ';')
	}
	return append(buf, param...)
}

// sameTerminalColor reports whether a and b select the same colour on the terminal: equal
// colours, or two ways of saying "the terminal's default".
func sameTerminalColor(a, b style.Color) bool {
	return a == b || (!isPaletteOrRGB(a) && !isPaletteOrRGB(b))
}

// appendColor appends the SGR parameters selecting c as the foreground or background colour.
func (d *DiffRenderer) appendColor(buf []byte, c style.Color, isBG bool) []byte {
	if c.Kind == style.ColorNone || c.Kind == style.ColorDefault {
		if isBG {
			return append(buf, "49"...)
		}
		return append(buf, "39"...)
	}

	switch d.Profile {
	case style.ProfileTrueColor:
		if c.Kind == style.ColorRGB {
			if isBG {
				buf = append(buf, "48;2;"...)
			} else {
				buf = append(buf, "38;2;"...)
			}
			buf = strconv.AppendUint(buf, uint64(c.R), 10)
			buf = append(buf, ';')
			buf = strconv.AppendUint(buf, uint64(c.G), 10)
			buf = append(buf, ';')
			return strconv.AppendUint(buf, uint64(c.B), 10)
		}
		fallthrough
	case style.ProfileANSI256:
		if isBG {
			buf = append(buf, "48;5;"...)
		} else {
			buf = append(buf, "38;5;"...)
		}
		return strconv.AppendUint(buf, uint64(c.ToANSI256()), 10)
	default: // style.ProfileANSI16
		idx := uint64(c.ToANSI16())
		switch {
		case idx < 8 && isBG:
			idx += 40
		case idx < 8:
			idx += 30
		case isBG:
			idx += 100 - 8
		default:
			idx += 90 - 8
		}
		return strconv.AppendUint(buf, idx, 10)
	}
}
