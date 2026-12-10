package syntax

import (
	"go/scanner"
	"go/token"
	"strings"
	"unicode"

	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/style"
)

type goHighlighter struct {
	th      *style.Theme
	docVer  uint64
	cached  [][]editor.TokenSpan
	hasPrep bool
}

func newGoHighlighter(th *style.Theme) editor.Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return &goHighlighter{th: th}
}

var goBuiltins = map[string]struct{}{
	"any": {}, "bool": {}, "byte": {}, "comparable": {}, "complex64": {}, "complex128": {},
	"error": {}, "false": {}, "float32": {}, "float64": {}, "int": {}, "int8": {}, "int16": {},
	"int32": {}, "int64": {}, "iota": {}, "nil": {}, "rune": {}, "string": {}, "true": {},
	"uint": {}, "uint8": {}, "uint16": {}, "uint32": {}, "uint64": {}, "uintptr": {},
	"append": {}, "cap": {}, "clear": {}, "close": {}, "copy": {}, "delete": {},
	"len": {}, "make": {}, "max": {}, "min": {}, "new": {}, "panic": {}, "print": {},
	"println": {}, "recover": {},
}

func (g *goHighlighter) PrepareDocument(doc *editor.Document) {
	if doc == nil {
		g.cached = nil
		g.hasPrep = false
		return
	}
	ver := doc.Version()
	if g.hasPrep && ver == g.docVer {
		return
	}
	g.cached = g.scanFull(doc.Text())
	g.docVer = ver
	g.hasPrep = true
}

func (g *goHighlighter) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if g.hasPrep && lineIdx >= 0 && lineIdx < len(g.cached) {
		return g.cached[lineIdx]
	}
	lines := g.scanFull(lineText)
	if len(lines) > 0 {
		return lines[0]
	}
	return nil
}

func (g *goHighlighter) scanFull(src string) [][]editor.TokenSpan {
	lines := strings.Split(src, "\n")
	out := make([][]editor.TokenSpan, len(lines))
	lineStarts := make([]int, len(lines))
	off := 0
	for i, l := range lines {
		lineStarts[i] = off
		off += len(l) + 1
	}

	var s scanner.Scanner
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	bytesSrc := []byte(src)
	s.Init(file, bytesSrc, nil, scanner.ScanComments)

	emitSpan := func(absStart, absEnd int, fg style.Color, attrs style.TextAttr) {
		if absEnd <= absStart {
			return
		}
		if absStart < 0 {
			absStart = 0
		}
		if absEnd > len(src) {
			absEnd = len(src)
		}
		pos := fset.Position(file.Pos(absStart))
		li := pos.Line - 1
		for li >= 0 && li < len(lines) && absStart < absEnd {
			lStart := lineStarts[li]
			lEnd := lStart + len(lines[li])
			segStart := max(absStart, lStart)
			segEnd := min(absEnd, lEnd)
			if segEnd > segStart {
				relStart := segStart - lStart
				relEnd := segEnd - lStart
				cur := out[li]
				if len(cur) == 0 || relStart >= cur[len(cur)-1].End {
					out[li] = append(cur, editor.TokenSpan{
						Start: relStart,
						End:   relEnd,
						FG:    fg,
						Attrs: attrs,
					})
				}
			}
			absStart = lEnd + 1
			li++
		}
	}

	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		startOff := file.Offset(pos)
		endOff := startOff + len(lit)
		if endOff <= startOff {
			endOff = startOff + len(tok.String())
		}

		switch {
		case tok == token.COMMENT:
			emitSpan(startOff, endOff, g.th.TextMuted, style.AttrItalic)
		case tok == token.STRING || tok == token.CHAR:
			emitSpan(startOff, endOff, g.th.Success, style.AttrNone)
		case tok == token.INT || tok == token.FLOAT || tok == token.IMAG:
			emitSpan(startOff, endOff, g.th.Warning, style.AttrNone)
		case tok.IsKeyword():
			emitSpan(startOff, endOff, g.th.Accent, style.AttrBold)
		case tok == token.IDENT:
			if _, ok := goBuiltins[lit]; ok {
				emitSpan(startOff, endOff, g.th.Info, style.AttrNone)
			} else if len(lit) > 0 && unicode.IsUpper(rune(lit[0])) {
				emitSpan(startOff, endOff, g.th.Secondary, style.AttrNone)
			}
		case tok.IsOperator():
			emitSpan(startOff, endOff, g.th.AccentHover, style.AttrNone)
		}
	}
	return out
}
