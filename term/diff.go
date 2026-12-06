package term

import (
	"io"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
)

// CursorShape controls the hardware terminal cursor appearance.
type CursorShape uint8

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
}

type prevImageState struct {
	ID       uint32
	Protocol GraphicsMode
	Rect     Rect
	Hash     uint64
}

// DiffRenderer performs double-buffered, zero-allocation ANSI cell diffing with DEC 2026 sync output
// and diffed native Kitty/Sixel graphics placements.
type DiffRenderer struct {
	Front      *Buffer
	Back       *Buffer
	Profile    style.ColorProfile
	SyncOutput bool
	Cursor     CursorState

	out        []byte
	hasRender  bool
	prevImages []prevImageState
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
}

// ClearGraphics deletes any active Kitty graphics placements from the terminal (useful on inline exit).
func (d *DiffRenderer) ClearGraphics(w io.Writer) error {
	if len(d.prevImages) == 0 || w == nil {
		d.prevImages = d.prevImages[:0]
		return nil
	}
	hasKitty := false
	for _, img := range d.prevImages {
		if img.Protocol == GraphicsKitty {
			hasKitty = true
			break
		}
	}
	d.prevImages = d.prevImages[:0]
	if !hasKitty {
		return nil
	}
	buf := AppendKittyDeleteAll(d.out[:0])
	d.out = buf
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

	buf := d.out[:0]
	width := d.Back.Width
	height := d.Back.Height
	total := width * height
	changed := 0

	if d.SyncOutput {
		buf = append(buf, "\x1b[?2026h"...)
	}
	// Hide cursor during frame paint to avoid visual cursor jumping.
	buf = append(buf, "\x1b[?25l"...)

	if forceFull {
		buf = append(buf, "\x1b[0m\x1b[H"...)
	}

	hasGraphics := len(d.Back.Images) > 0 || len(d.prevImages) > 0
	graphicsEmitted := false
	var sixelTouched []bool
	if hasGraphics {
		// Delete removed/moved Kitty placements and invalidate vacated Sixel regions before cell diffing.
		for _, old := range d.prevImages {
			cur, found := findPlacement(d.Back.Images, old.ID, old.Protocol)
			switch old.Protocol {
			case GraphicsKitty:
				if !found || forceFull || cur.Rect != old.Rect {
					buf = AppendKittyDelete(buf, old.ID)
					graphicsEmitted = true
				}
			case GraphicsSixel:
				if !found || cur.Rect != old.Rect || cur.Hash != old.Hash {
					d.invalidateFrontRect(old.Rect)
				}
			}
		}
		if len(d.Back.Images) > 0 {
			sixelTouched = make([]bool, len(d.Back.Images))
		}
	}

	termX, termY := -1, -1
	var curFG, curBG, curUL style.Color
	var curAttrs style.TextAttr
	var curLink uint32
	sgrKnown := false

	for y := 0; y < height; y++ {
		if !forceFull && !d.Back.DirtyRows[y] {
			continue
		}
		rowBase := y * width
		for x := 0; x < width; x++ {
			idx := rowBase + x
			nc := d.Back.Cells[idx]
			if !forceFull && nc.Equal(d.Front.Cells[idx]) {
				continue
			}
			// Continuation cell of a wide char: its leading cell at x-1 already advanced the cursor by 2.
			if nc.Width == 0 {
				d.Front.Cells[idx] = nc
				continue
			}

			changed++
			if termX != x || termY != y {
				buf = appendCursorPos(buf, y+1, x+1)
				termX, termY = x, y
			}

			// Handle OSC 8 hyperlink transitions.
			if nc.LinkID != curLink {
				if nc.LinkID == 0 {
					buf = append(buf, "\x1b]8;;\x1b\\"...)
				} else {
					buf = append(buf, "\x1b]8;;"...)
					buf = append(buf, d.Back.LinkURL(nc.LinkID)...)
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
				} else if emitRune == '▀' && nc.Attrs == curAttrs && nc.UnderlineColor == curUL &&
					emitFG != curFG && emitBG != curBG && (emitFG == curBG || emitBG == curFG) {
					// 2. HalfBlock FG/BG flip: U+2580 (top=FG, bot=BG) is bit-identical to U+2584
					// (top=BG, bot=FG), reusing active SGR color and saving 17-34 bytes per match.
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

			// Write glyph bytes directly without allocations.
			if nc.Grapheme != "" {
				buf = append(buf, nc.Grapheme...)
			} else if emitRune == 0 {
				buf = append(buf, ' ')
			} else if emitRune < utf8.RuneSelf {
				buf = append(buf, byte(emitRune))
			} else {
				buf = utf8.AppendRune(buf, emitRune)
			}

			adv := int(nc.Width)
			if adv < 1 {
				adv = 1
			}
			// Re-anchor terminal cursor after ambiguous emoji / wide glyphs so emulator width
			// quirks (e.g. U+1F5A5 without FE0F) can never shift subsequent columns on the row.
			if nc.Width == 2 || nc.Grapheme != "" || nc.Rune >= 0x1F000 || (nc.Rune >= 0x2600 && nc.Rune <= 0x27BF) {
				termX = -1
			} else {
				termX += adv
			}
			d.Front.Cells[idx] = nc
			if hasGraphics && len(sixelTouched) > 0 {
				for si, img := range d.Back.Images {
					if img.Protocol == GraphicsSixel && !sixelTouched[si] && img.Rect.Contains(x, y) {
						sixelTouched[si] = true
					}
				}
			}
		}
		d.Back.DirtyRows[y] = false
	}

	if curLink != 0 {
		buf = append(buf, "\x1b]8;;\x1b\\"...)
	}

	// Emit new or changed native pixel graphics (Kitty / Sixel) after cell updates.
	if hasGraphics {
		for i, img := range d.Back.Images {
			prev, hadPrev := findPrevImage(d.prevImages, img.ID, img.Protocol)
			unchanged := !forceFull && hadPrev && prev.Rect == img.Rect && prev.Hash == img.Hash
			if img.Protocol == GraphicsSixel && sixelTouched[i] {
				unchanged = false
			}
			if unchanged {
				continue
			}
			buf = appendCursorPos(buf, img.Rect.Y+1, img.Rect.X+1)
			switch img.Protocol {
			case GraphicsKitty:
				buf = AppendKittyImage(buf, img.Pixels, KittyEncodeOptions{
					ID:    img.ID,
					Cols:  img.Rect.W,
					Rows:  img.Rect.H,
					Quiet: 2,
				})
				graphicsEmitted = true
			case GraphicsSixel:
				buf = AppendSixelImage(buf, img.Pixels)
				graphicsEmitted = true
			}
		}
		d.prevImages = d.prevImages[:0]
		for _, img := range d.Back.Images {
			d.prevImages = append(d.prevImages, prevImageState{
				ID:       img.ID,
				Protocol: img.Protocol,
				Rect:     img.Rect,
				Hash:     img.Hash,
			})
		}
	}

	// Restore hardware cursor if requested (e.g. focused TextInput).
	if d.Cursor.Visible && d.Cursor.X >= 0 && d.Cursor.Y >= 0 && d.Cursor.X < width && d.Cursor.Y < height {
		switch d.Cursor.Shape {
		case CursorBar:
			buf = append(buf, "\x1b[6 q"...)
		case CursorUnderline:
			buf = append(buf, "\x1b[4 q"...)
		default:
			buf = append(buf, "\x1b[2 q"...)
		}
		buf = appendCursorPos(buf, d.Cursor.Y+1, d.Cursor.X+1)
		buf = append(buf, "\x1b[?25h"...)
	}

	if d.SyncOutput {
		buf = append(buf, "\x1b[?2026l"...)
	}

	d.out = buf
	d.hasRender = true

	var out []byte
	if len(buf) > 0 && (changed > 0 || forceFull || d.Cursor.Visible || graphicsEmitted) {
		out = buf
	}

	stats := DiffStats{
		CellsChanged: changed,
		TotalCells:   total,
		BytesWritten: len(buf),
		DiffDuration: time.Since(start),
		FullRedraw:   forceFull,
	}
	return out, stats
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
	vis := r.Intersect(Rect{0, 0, d.Front.Width, d.Front.Height})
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

func findPlacement(imgs []ImagePlacement, id uint32, proto GraphicsMode) (ImagePlacement, bool) {
	for _, img := range imgs {
		if img.ID == id && img.Protocol == proto {
			return img, true
		}
	}
	return ImagePlacement{}, false
}

func findPrevImage(imgs []prevImageState, id uint32, proto GraphicsMode) (prevImageState, bool) {
	for _, img := range imgs {
		if img.ID == id && img.Protocol == proto {
			return img, true
		}
	}
	return prevImageState{}, false
}

func (d *DiffRenderer) appendSGRDiff(
	buf []byte,
	known bool,
	oldAttrs style.TextAttr, oldFG, oldBG, oldUL style.Color,
	newAttrs style.TextAttr, newFG, newBG, newUL style.Color,
) []byte {
	// If attributes were removed or unknown, emit a clean reset then re-apply active attributes/colors.
	needReset := !known || (oldAttrs&^newAttrs != 0)
	buf = append(buf, '\x1b', '[')
	wrote := false
	sep := func() {
		if wrote {
			buf = append(buf, ';')
		}
		wrote = true
	}

	if needReset {
		buf = append(buf, '0')
		wrote = true
		oldAttrs = 0
		oldFG = style.Default
		oldBG = style.Default
		oldUL = style.NoColor
	}

	added := newAttrs &^ oldAttrs
	if added.Has(style.AttrBold) {
		sep()
		buf = append(buf, '1')
	}
	if added.Has(style.AttrDim) {
		sep()
		buf = append(buf, '2')
	}
	if added.Has(style.AttrItalic) {
		sep()
		buf = append(buf, '3')
	}
	if added.Has(style.AttrUnderline) {
		sep()
		buf = append(buf, '4')
	}
	if added.Has(style.AttrCurlyUnderline) {
		sep()
		buf = append(buf, "4:3"...)
	}
	if added.Has(style.AttrDottedUnderline) {
		sep()
		buf = append(buf, "4:4"...)
	}
	if added.Has(style.AttrDashedUnderline) {
		sep()
		buf = append(buf, "4:5"...)
	}
	if added.Has(style.AttrBlink) {
		sep()
		buf = append(buf, '5')
	}
	if added.Has(style.AttrReverse) {
		sep()
		buf = append(buf, '7')
	}
	if added.Has(style.AttrStrikethrough) {
		sep()
		buf = append(buf, '9')
	}

	if d.Profile != style.ProfileNone {
		if needReset || newFG != oldFG {
			buf, wrote = d.appendColor(buf, wrote, newFG, false)
		}
		if needReset || newBG != oldBG {
			buf, wrote = d.appendColor(buf, wrote, newBG, true)
		}
		if newUL.IsSet() && (needReset || newUL != oldUL) && d.Profile == style.ProfileTrueColor {
			if wrote {
				buf = append(buf, ';')
			}
			wrote = true
			r, g, b := newUL.ResolveRGB()
			buf = append(buf, "58:2::"...)
			buf = strconv.AppendUint(buf, uint64(r), 10)
			buf = append(buf, ':')
			buf = strconv.AppendUint(buf, uint64(g), 10)
			buf = append(buf, ':')
			buf = strconv.AppendUint(buf, uint64(b), 10)
		}
	}

	if !wrote {
		// Nothing actually changed (e.g., ProfileNone color diff); trim CSI header.
		return buf[:len(buf)-2]
	}
	buf = append(buf, 'm')
	return buf
}

func (d *DiffRenderer) appendColor(buf []byte, wrote bool, c style.Color, isBG bool) ([]byte, bool) {
	if wrote {
		buf = append(buf, ';')
	}
	wrote = true

	if c.Kind == style.ColorNone || c.Kind == style.ColorDefault {
		if isBG {
			buf = append(buf, "49"...)
		} else {
			buf = append(buf, "39"...)
		}
		return buf, wrote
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
			buf = strconv.AppendUint(buf, uint64(c.B), 10)
			return buf, wrote
		}
		fallthrough
	case style.ProfileANSI256:
		idx := c.ToANSI256()
		if isBG {
			buf = append(buf, "48;5;"...)
		} else {
			buf = append(buf, "38;5;"...)
		}
		buf = strconv.AppendUint(buf, uint64(idx), 10)
		return buf, wrote
	case style.ProfileANSI16:
		idx := c.ToANSI16()
		var code uint64
		if idx < 8 {
			if isBG {
				code = uint64(40 + idx)
			} else {
				code = uint64(30 + idx)
			}
		} else {
			if isBG {
				code = uint64(100 + idx - 8)
			} else {
				code = uint64(90 + idx - 8)
			}
		}
		buf = strconv.AppendUint(buf, code, 10)
		return buf, wrote
	default:
		return buf, wrote
	}
}
