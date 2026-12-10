package matrixtest

import (
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// The flag that asks for golden files to be rewritten is -matrix.update: a name of this
// package's own. (-update, the name such flags usually have, is left to the test binary this
// package is linked into: a flag can be defined only once, and a package that also defined
// -update - the application's own golden tests, another snapshot library - would panic while
// initializing, before any test ran.)
var updateSnapshots = flag.Bool("matrix.update", false, "update Matrix golden snapshot files")

// shouldUpdateSnapshots reports whether golden snapshots should be written/overwritten: with
// -matrix.update, with MATRIX_UPDATE_SNAPSHOTS=1 (or "true"), or with an -update flag that the
// test binary itself defines and that is set - whoever asks for golden files to be updated
// that way means these too.
func shouldUpdateSnapshots() bool {
	if updateSnapshots != nil && *updateSnapshots {
		return true
	}
	if f := flag.Lookup("update"); f != nil {
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			if on, err := strconv.ParseBool(f.Value.String()); err == nil && on {
				return true
			}
		}
	}
	v := strings.TrimSpace(os.Getenv("MATRIX_UPDATE_SNAPSHOTS"))
	return v == "1" || strings.EqualFold(v, "true")
}

// SnapshotString serializes the current ScreenBuffer into a deterministic, human-readable
// golden snapshot containing both exact plain text and run-length-encoded cell styles
// (FG, BG, underline color, text attributes, and OSC 8 hyperlinks).
func (h *Harness) SnapshotString() string {
	return FormatBufferSnapshot(h.engine.ScreenBuffer(), true)
}

// PlainSnapshotString serializes the current ScreenBuffer as plain text only (no style section).
func (h *Harness) PlainSnapshotString() string {
	return FormatBufferSnapshot(h.engine.ScreenBuffer(), false)
}

// AssertSnapshot compares the current rendered screen (text + cell styles) against the golden file
// at testdata/snapshots/<name>.snap. Pass `-matrix.update` to `go test` (or set
// MATRIX_UPDATE_SNAPSHOTS=1) to create or update the golden file; an `-update` flag of the test
// binary's own does it too.
func (h *Harness) AssertSnapshot(t testing.TB, name string) {
	t.Helper()
	assertGolden(t, name, h.SnapshotString())
}

// AssertPlainSnapshot compares only the rendered plain text (ignoring theme colors/attributes)
// against testdata/snapshots/<name>.txt.
func (h *Harness) AssertPlainSnapshot(t testing.TB, name string) {
	t.Helper()
	assertGoldenExt(t, name, ".txt", h.PlainSnapshotString())
}

func assertGolden(t testing.TB, name, got string) {
	t.Helper()
	assertGoldenExt(t, name, ".snap", got)
}

func assertGoldenExt(t testing.TB, name, ext, got string) {
	t.Helper()
	rel, err := sanitizeSnapshotName(name)
	if err != nil {
		t.Fatalf("matrixtest.AssertSnapshot: %v", err)
	}
	snapPath := filepath.Join("testdata", "snapshots", filepath.FromSlash(rel)+ext)

	if shouldUpdateSnapshots() {
		if err := os.MkdirAll(filepath.Dir(snapPath), 0o755); err != nil {
			t.Fatalf("matrixtest.AssertSnapshot: mkdir %s: %v", filepath.Dir(snapPath), err)
		}
		if err := os.WriteFile(snapPath, []byte(got), 0o644); err != nil {
			t.Fatalf("matrixtest.AssertSnapshot: write %s: %v", snapPath, err)
		}
		return
	}

	raw, err := os.ReadFile(snapPath)
	if err != nil {
		if os.IsNotExist(err) {
			t.Fatalf("snapshot %s does not exist (run `MATRIX_UPDATE_SNAPSHOTS=1 go test ./...` or `go test <pkg> -matrix.update` to create it)\n\nActual snapshot:\n%s", snapPath, got)
		}
		t.Fatalf("matrixtest.AssertSnapshot: read %s: %v", snapPath, err)
	}

	want := normalizeNewlines(string(raw))
	gotNorm := normalizeNewlines(got)
	if want != gotNorm {
		t.Fatalf("snapshot mismatch for %s (run `MATRIX_UPDATE_SNAPSHOTS=1 go test ./...` or `go test <pkg> -matrix.update` if this change is intentional):\n%s",
			snapPath, formatLineDiff(want, gotNorm))
	}
}

func sanitizeSnapshotName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return "", fmt.Errorf("snapshot name must not be empty")
	}
	if filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" {
		return "", fmt.Errorf("invalid snapshot name %q", name)
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = path.Clean(clean)
	if path.IsAbs(clean) || filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("invalid snapshot name %q", name)
	}
	var b strings.Builder
	for _, r := range clean {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == '/':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String(), nil
}

// FormatBufferSnapshot renders a term.Buffer into a canonical snapshot string.
func FormatBufferSnapshot(buf *term.Buffer, includeStyles bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# matrix-snapshot v1 %dx%d\n", buf.Width, buf.Height)
	sb.WriteString("--- text ---\n")
	for y := 0; y < buf.Height; y++ {
		var line strings.Builder
		for x := 0; x < buf.Width; x++ {
			c := buf.At(x, y)
			if c.Width == 0 {
				continue
			}
			if c.Grapheme != "" {
				line.WriteString(c.Grapheme)
			} else if c.Rune == 0 {
				line.WriteByte(' ')
			} else {
				line.WriteRune(c.Rune)
			}
		}
		sb.WriteString(strings.TrimRight(line.String(), " "))
		sb.WriteByte('\n')
	}

	if !includeStyles {
		return sb.String()
	}

	sb.WriteString("--- style ---\n")
	for y := 0; y < buf.Height; y++ {
		fmt.Fprintf(&sb, "%02d:", y)
		x := 0
		for x < buf.Width {
			base := cellStyleKey(buf, buf.At(x, y))
			start := x
			x++
			for x < buf.Width && cellStyleKey(buf, buf.At(x, y)) == base {
				x++
			}
			fmt.Fprintf(&sb, " [%d..%d %s]", start, x-1, base)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func cellStyleKey(buf *term.Buffer, c term.Cell) string {
	var parts []string
	parts = append(parts, "fg="+formatColor(c.FG))
	parts = append(parts, "bg="+formatColor(c.BG))
	if c.UnderlineColor.IsSet() {
		parts = append(parts, "ul="+formatColor(c.UnderlineColor))
	}
	if attrs := formatAttrs(c.Attrs); attrs != "" {
		parts = append(parts, attrs)
	}
	if c.LinkID != 0 {
		if url := buf.LinkURL(c.LinkID); url != "" {
			parts = append(parts, "link="+url)
		}
	}
	return strings.Join(parts, " ")
}

func formatColor(c style.Color) string {
	switch c.Kind {
	case style.ColorNone:
		return "none"
	case style.ColorDefault:
		return "default"
	case style.ColorRGB:
		if c.A == 255 {
			return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
		}
		return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
	case style.ColorANSI256:
		return fmt.Sprintf("ansi256(%d)", c.Index)
	case style.ColorANSI16:
		return fmt.Sprintf("ansi16(%d)", c.Index)
	default:
		return "none"
	}
}

func formatAttrs(a style.TextAttr) string {
	if a == style.AttrNone {
		return ""
	}
	var names []string
	if a&style.AttrBold != 0 {
		names = append(names, "bold")
	}
	if a&style.AttrDim != 0 {
		names = append(names, "dim")
	}
	if a&style.AttrItalic != 0 {
		names = append(names, "italic")
	}
	if a&style.AttrUnderline != 0 {
		names = append(names, "underline")
	}
	if a&style.AttrCurlyUnderline != 0 {
		names = append(names, "curly-ul")
	}
	if a&style.AttrDottedUnderline != 0 {
		names = append(names, "dotted-ul")
	}
	if a&style.AttrDashedUnderline != 0 {
		names = append(names, "dashed-ul")
	}
	if a&style.AttrBlink != 0 {
		names = append(names, "blink")
	}
	if a&style.AttrReverse != 0 {
		names = append(names, "reverse")
	}
	if a&style.AttrStrikethrough != 0 {
		names = append(names, "strike")
	}
	return strings.Join(names, ",")
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func formatLineDiff(want, got string) string {
	wl := strings.Split(want, "\n")
	gl := strings.Split(got, "\n")
	maxLen := max(len(wl), len(gl))

	var sb strings.Builder
	diffs := 0
	const maxShown = 30
	for i := 0; i < maxLen; i++ {
		var w, g string
		wOK := i < len(wl)
		gOK := i < len(gl)
		if wOK {
			w = wl[i]
		}
		if gOK {
			g = gl[i]
		}
		if wOK && gOK && w == g {
			continue
		}
		diffs++
		if diffs > maxShown {
			fmt.Fprintf(&sb, "... (%d+ differing lines truncated)\n", maxLen-i)
			break
		}
		if wOK {
			fmt.Fprintf(&sb, "L%03d - %s\n", i+1, w)
		}
		if gOK {
			fmt.Fprintf(&sb, "L%03d + %s\n", i+1, g)
		}
	}
	return sb.String()
}
