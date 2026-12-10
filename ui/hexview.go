package ui

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// LooksBinary reports whether data appears to contain binary content (NUL bytes or invalid UTF-8).
func LooksBinary(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return true
	}
	// Trailing bytes of a fixed-size read buffer may split a multi-byte UTF-8 rune; trim up to 3.
	trimmed := data
	for range 3 {
		if utf8.Valid(trimmed) {
			return false
		}
		if len(trimmed) == 0 {
			break
		}
		trimmed = trimmed[:len(trimmed)-1]
	}
	return !utf8.Valid(trimmed)
}

// FormatBytes formats a byte count in human-readable units (B, KB, MB, GB).
func FormatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// FormatHexDump formats data as a classic offset + hex + ASCII gutter dump with bytesPerRow
// bytes on each line (defaults to 16 when bytesPerRow <= 0).
func FormatHexDump(data []byte, bytesPerRow int) string {
	if bytesPerRow <= 0 {
		bytesPerRow = 16
	}
	if len(data) == 0 {
		return ""
	}
	var sb strings.Builder
	for off := 0; off < len(data); off += bytesPerRow {
		if off > 0 {
			sb.WriteByte('\n')
		}
		writeHexRow(&sb, data, off, bytesPerRow)
	}
	return sb.String()
}

func writeHexRow(sb *strings.Builder, data []byte, off, per int) {
	end := min(off+per, len(data))
	fmt.Fprintf(sb, "%08x  ", off)
	for i := range per {
		if i > 0 && i%8 == 0 {
			sb.WriteByte(' ')
		}
		if off+i < end {
			fmt.Fprintf(sb, "%02x ", data[off+i])
		} else {
			sb.WriteString("   ")
		}
	}
	sb.WriteString(" |")
	for i := off; i < end; i++ {
		b := data[i]
		if b >= 0x20 && b < 0x7f {
			sb.WriteByte(b)
		} else {
			sb.WriteByte('.')
		}
	}
	sb.WriteByte('|')
}

// HexViewProps configures a responsive virtualized hex dump viewer.
type HexViewProps struct {
	Data    []byte
	FocusID string
	TestID  string
	Style   style.Style
}

// HexView renders a scrollable hex + ASCII dump that adapts between 4, 8, and 16 bytes per row
// based on the measured viewport width.
func HexView(props HexViewProps) matrix.Node {
	return matrix.FC(hexViewComponent, props)
}

func hexViewComponent(c *matrix.Ctx, p HexViewProps) matrix.Node {
	th := matrix.UseTheme(c)
	onMeasure, box := matrix.UseMeasure(c)

	per := 4
	switch {
	case box.W >= 80:
		per = 16
	case box.W >= 48:
		per = 8
	}

	rows := 0
	if len(p.Data) > 0 {
		rows = (len(p.Data) + per - 1) / per
	}

	return matrix.Box(
		matrix.HostProps{
			OnLayout: onMeasure,
			Style:    style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}.Merge(p.Style),
		},
		VirtualList(VirtualListProps{
			ItemCount:  rows,
			FocusID:    p.FocusID,
			TestID:     p.TestID,
			ShowScroll: true,
			Style:      style.Style{FlexGrow: 1, Width: style.Pct(100), Height: style.Pct(100)},
			RenderRow: func(idx int, selected bool) matrix.Node {
				var sb strings.Builder
				writeHexRow(&sb, p.Data, idx*per, per)
				fg := th.TextPrimary
				bg := style.NoColor
				if selected {
					fg = th.SelectionFG
					bg = th.SelectionBG
				}
				return matrix.Text(sb.String(), style.Style{
					FG:       fg,
					BG:       bg,
					TextWrap: style.WrapNone,
					NoShrink: true,
				})
			},
		}),
	)
}
