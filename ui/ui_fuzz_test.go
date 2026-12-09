package ui

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
	"github.com/nickheyer/matrix/vdom"
)

// isSubsequence reports whether the characters (code points, compared as encoded) of needle
// occur in hay in order.
func isSubsequence(hay, needle string) bool {
	for needle != "" {
		_, n := utf8.DecodeRuneInString(needle)
		ch := needle[:n]
		needle = needle[n:]
		found := false
		for hay != "" {
			_, m := utf8.DecodeRuneInString(hay)
			cur := hay[:m]
			hay = hay[m:]
			if cur == ch {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func FuzzMarkdownAndFuzzyScore(f *testing.F) {
	f.Add("# Heading\n## Sub\n### H3\n- **Bold** item\n> quote\n---\n```go\nfunc main() {}\n```\n", "main", "go", uint8(80), uint8(24))
	f.Add("```unclosed\nhello **world**\n**a**b**", "bw", "json", uint8(20), uint8(5))
	f.Add("", "", "", uint8(1), uint8(1))
	f.Add("αβγ 世界 **bold** *italic*\r\n```\n\n```", "世界", "unknown", uint8(15), uint8(8))

	f.Fuzz(func(t *testing.T, source, query, lang string, rawW, rawH uint8) {
		w := 1 + int(rawW%100)
		h := 1 + int(rawH%30)

		// 1. fuzzyScore invariants.
		if _, ok := fuzzyScore(source, ""); !ok {
			t.Fatalf("fuzzyScore(%q, \"\") returned false", source)
		}
		if _, ok := fuzzyScore(source, query); ok {
			if !isSubsequence(source, query) {
				t.Fatalf("fuzzyScore(%q, %q) returned true but is not a subsequence", source, query)
			}
		} else if strings.Contains(source, query) {
			t.Fatalf("fuzzyScore(%q, %q) returned false despite substring match", source, query)
		}

		// 2. Markdown & MarkdownWith never panic across arbitrary UTF-8 & terminal sizes.
		mem := term.NewMemoryTerminal(w, h)
		opts := runtime.DefaultOptions()
		opts.Terminal = mem
		opts.Headless = true
		opts.DisableProbe = true

		fenced := source
		if lang != "" && !strings.Contains(lang, "`") && !strings.ContainsAny(lang, "\r\n") {
			fenced = "```" + lang + "\n" + source + "\n```\n"
		}

		eng, err := runtime.NewEngine(func(c *matrix.Ctx) vdom.Node {
			return matrix.Col(
				matrix.HostProps{},
				Markdown(source),
				MarkdownWith(MarkdownProps{
					Source: fenced,
					Highlight: func(l string) editor.Highlighter {
						if l == "go" {
							return editor.GoHighlighter(nil)
						}
						if l == "json" {
							return editor.JSONHighlighter(nil)
						}
						return &fuzzDocHL{}
					},
				}),
			)
		}, opts)
		if err != nil {
			t.Fatalf("NewEngine(%dx%d) failed: %v", w, h, err)
		}
		eng.FlushSync()
		eng.Quit()
		_ = mem.Close()
	})
}

type fuzzDocHL struct {
	lines []string
}

func (d *fuzzDocHL) PrepareDocument(doc *editor.Document) {
	if doc != nil {
		d.lines = strings.Split(doc.Text(), "\n")
	}
}

func (d *fuzzDocHL) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if lineIdx < 0 || lineIdx >= len(d.lines) || lineText == "" {
		return nil
	}
	return []editor.TokenSpan{{Start: 0, End: min(len(lineText), 4)}}
}

func TestUnexportedUIHelpersCoverage(t *testing.T) {
	// All 8 Placement modes + edge clamping + flips + default winW/winH.
	placements := []Placement{
		PlacementBottomStart, PlacementBottomCenter, PlacementBottomEnd,
		PlacementTopStart, PlacementTopCenter, PlacementTopEnd,
		PlacementRight, PlacementLeft,
	}
	for _, pl := range placements {
		x, y := computeAnchoredPosition(term.Rect{X: 35, Y: 10, W: 10, H: 1}, 12, 4, 80, 24, pl, 1)
		if x < 0 || y < 0 || x+12 > 80 || y+4 > 24 {
			t.Fatalf("placement %d out of bounds: (%d,%d)", pl, x, y)
		}
		// Near the bottom-right and top-left corners the popup flips or clamps to stay on screen.
		for _, anchor := range []term.Rect{{X: 75, Y: 22, W: 5, H: 1}, {X: 0, Y: 0, W: 5, H: 1}} {
			if x, y := computeAnchoredPosition(anchor, 12, 4, 80, 24, pl, 1); x < 0 || y < 0 || x+12 > 80 || y+4 > 24 {
				t.Fatalf("placement %d at anchor %+v out of bounds: (%d,%d)", pl, anchor, x, y)
			}
		}
	}
	x0, y0 := computeAnchoredPosition(term.Rect{X: 1, Y: 1, W: 2, H: 1}, 0, 0, 0, 0, PlacementBottomStart, 0)
	if x0 < 0 || y0 < 0 {
		t.Fatalf("default clamp failed: %d, %d", x0, y0)
	}

	// heightTree edge cases.
	var nilHT *heightTree
	if nilHT.totalHeight() != 0 || nilHT.rowHeight(0) != 1 || nilHT.setHeight(0, 3) || nilHT.offsetOf(1) != 0 {
		t.Fatal("nil heightTree invariants failed")
	}
	if idx, off := nilHT.indexAtOffset(10); idx != 0 || off != 0 {
		t.Fatalf("nil heightTree indexAtOffset = (%d,%d)", idx, off)
	}
	ht := newHeightTree(4, 0, nil)
	if ht.setHeight(-1, 2) || !ht.setHeight(1, 3) || ht.setHeight(1, 3) || !ht.setHeight(1, 0) {
		t.Fatal("heightTree.setHeight edge cases failed")
	}
	if ht.offsetOf(0) != 0 || ht.offsetOf(99) != ht.totalHeight() {
		t.Fatal("heightTree.offsetOf bounds failed")
	}
	if idx, _ := ht.indexAtOffset(0); idx != 0 {
		t.Fatalf("indexAtOffset(0) = %d", idx)
	}
	if idx, _ := ht.indexAtOffset(999); idx != 3 {
		t.Fatalf("indexAtOffset(999) = %d", idx)
	}

	// Graphics cropForCover & fitContainCellRect edge cases.
	img := image.NewRGBA(image.Rect(0, 0, 40, 10))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	widePB := term.PixelBufferFromImage(img)
	tallPB := term.NewPixelBuffer(10, 40)
	if croppedW := cropForCover(widePB, 10, 10, 2.0); croppedW.Width >= widePB.Width {
		t.Fatalf("expected widePB cropped horizontally, got width %d", croppedW.Width)
	}
	if croppedH := cropForCover(tallPB, 20, 5, 2.0); croppedH.Height >= tallPB.Height {
		t.Fatalf("expected tallPB cropped vertically, got height %d", croppedH.Height)
	}
	if cropForCover(nil, 10, 10, 2.0) != nil {
		t.Fatal("cropForCover(nil) should return nil")
	}
	// A tall image in a wide box is pillarboxed: full height, centred, narrower than the box.
	if r := fitContainCellRect(term.Rect{X: 0, Y: 0, W: 20, H: 10}, 10, 40, 2.0); r.H != 10 || r.W >= 20 || r.X <= 0 || r.X+r.W > 20 {
		t.Fatalf("fitContainCellRect(tall image) = %+v", r)
	}
	if r := fitContainCellRect(term.Rect{}, 10, 10, 2.0); r != (term.Rect{}) {
		t.Fatalf("fitContainCellRect(empty box) = %+v", r)
	}
}
