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

// DiffRenderer performs double-buffered, zero-allocation ANSI cell diffing with DEC 2026 sync output.
type DiffRenderer struct {
	Front      *Buffer
	Back       *Buffer
	Profile    style.ColorProfile
	SyncOutput bool
	Cursor     CursorState

	out       []byte
	hasRender bool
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

// DiffAndFlush diffs Back against Front, encodes minimal ANSI sequences, writes once to w,
// and updates Front to match Back.
func (d *DiffRenderer) DiffAndFlush(w io.Writer, forceFull bool) (DiffStats, error) {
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
			if !sgrKnown || nc.Attrs != curAttrs || nc.FG != curFG || nc.BG != curBG || nc.UnderlineColor != curUL {
				buf = d.appendSGRDiff(buf, sgrKnown, curAttrs, curFG, curBG, curUL, nc.Attrs, nc.FG, nc.BG, nc.UnderlineColor)
				curAttrs = nc.Attrs
				curFG = nc.FG
				curBG = nc.BG
				curUL = nc.UnderlineColor
				sgrKnown = true
			}

			// Write glyph bytes directly without allocations.
			if nc.Grapheme != "" {
				buf = append(buf, nc.Grapheme...)
			} else if nc.Rune == 0 {
				buf = append(buf, ' ')
			} else if nc.Rune < utf8.RuneSelf {
				buf = append(buf, byte(nc.Rune))
			} else {
				buf = utf8.AppendRune(buf, nc.Rune)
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
		}
		d.Back.DirtyRows[y] = false
	}

	if curLink != 0 {
		buf = append(buf, "\x1b]8;;\x1b\\"...)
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

	var err error
	if len(buf) > 0 && w != nil && (changed > 0 || forceFull || d.Cursor.Visible) {
		_, err = w.Write(buf)
	}

	stats := DiffStats{
		CellsChanged: changed,
		TotalCells:   total,
		BytesWritten: len(buf),
		DiffDuration: time.Since(start),
		FullRedraw:   forceFull,
	}
	return stats, err
}

func appendCursorPos(buf []byte, row, col int) []byte {
	buf = append(buf, '\x1b', '[')
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	buf = append(buf, 'H')
	return buf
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
