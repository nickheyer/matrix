package syntax_test

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

func hasColorOnSpan(spans []editor.TokenSpan, wantFG style.Color) bool {
	for _, sp := range spans {
		if sp.FG == wantFG {
			return true
		}
	}
	return false
}

func assertDocHighlightsAllLinesValid(t *testing.T, hl editor.DocumentHighlighter, src string) [][]editor.TokenSpan {
	t.Helper()
	doc := editor.NewDocument(src)
	hl.PrepareDocument(doc)
	out := make([][]editor.TokenSpan, doc.LineCount())
	for i := 0; i < doc.LineCount(); i++ {
		line := doc.Line(i)
		sp := hl.HighlightLine(i, line)
		assertValidSpans(t, len(line), sp)
		out[i] = sp
	}
	return out
}

func assertValidSpans(t *testing.T, lineLen int, spans []editor.TokenSpan) {
	t.Helper()
	prevEnd := 0
	for i, sp := range spans {
		if sp.Start < 0 || sp.End > lineLen || sp.Start >= sp.End {
			t.Fatalf("span %d [%d, %d) invalid for lineLen=%d", i, sp.Start, sp.End, lineLen)
		}
		if sp.Start < prevEnd {
			t.Fatalf("span %d [%d, %d) overlaps or precedes previous end %d", i, sp.Start, sp.End, prevEnd)
		}
		prevEnd = sp.End
	}
}
