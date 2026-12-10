package syntax

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

type cachedLine struct {
	text  string
	spans []editor.TokenSpan
}

// ChromaHighlighter adapts any Chroma v2 lexer to [editor.Highlighter] and
// [editor.DocumentHighlighter]. It caches document tokenization by document
// instance and [editor.Document.Version] so multi-line constructs such as block
// comments, raw backtick strings, Python triple-quoted strings, and heredocs
// highlight accurately across every line.
//
// Tokenization is bounded: lexers known never to finish (JSONata and Jungle in
// the pinned Chroma version) are never selected, and a lexer that runs away,
// stalls, or emits text that is not the document leaves that document as plain
// text instead of blocking the caller for more than a fraction of a second.
type ChromaHighlighter struct {
	lexer        chroma.Lexer
	palette      Palette
	chromaStyle  *chroma.Style
	chromaBaseBG chroma.Colour

	mu            sync.RWMutex
	cacheGen      uint64
	invalidateGen uint64
	cachedValid   bool
	cachedDoc     *editor.Document
	cachedVersion uint64
	cachedLines   []cachedLine

	// Lazy, bounded tokenization of cachedLines (see chroma_bounded.go):
	// lines [0, linesDone) have final spans; worker lexes the rest on demand.
	linesDone int
	worker    *chromaLexWorker
	// waitBudget is how long (ns) HighlightLine may still wait for the lexer
	// before the next PrepareDocument call.
	waitBudget atomic.Int64
	// clock is the time source for awaiting the lexer (real wall clock when nil).
	clock waitClock
}

// NewChromaHighlighter constructs a [ChromaHighlighter] for a language name,
// alias, extension, or filename (resolved via Chroma's [lexers.Match] and
// [lexers.Get], falling back cleanly to [lexers.Fallback], i.e. plain text, when
// unrecognized or when the lexer is known never to finish).
func NewChromaHighlighter(langOrFile string, opts ...Option) (*ChromaHighlighter, error) {
	cfg, err := resolveOptions(opts...)
	if err != nil {
		return nil, err
	}

	lex := resolveChromaLexer(langOrFile)
	var baseBG chroma.Colour
	if cfg.chromaStyle != nil {
		baseBG = cfg.chromaStyle.Get(chroma.Background).Background
	}

	return &ChromaHighlighter{
		lexer:        lex,
		palette:      cfg.palette,
		chromaStyle:  cfg.chromaStyle,
		chromaBaseBG: baseBG,
	}, nil
}

// LexerName returns the resolved Chroma lexer name (for example, "Go", "Python", or "fallback").
func (h *ChromaHighlighter) LexerName() string {
	if h == nil || h.lexer == nil || h.lexer.Config() == nil {
		return ""
	}
	return h.lexer.Config().Name
}

// PrepareDocument snapshots doc when its pointer or [editor.Document.Version]
// differs from the cached snapshot and starts a lexer over it on its own
// goroutine. Lines are tokenized lazily, in order, the first time
// [ChromaHighlighter.HighlightLine] asks for them, with multi-line tokens split
// across newlines into normalized per-line [editor.TokenSpan] slices. Chroma
// lexers can only run from the start of the text, so a render costs lexing up
// to its last visible line instead of the whole document.
//
// Every call (one per render) also renews the time HighlightLine may wait for
// the lexer: a lexer that runs away, stalls, or emits text that is not the
// document leaves the document as plain text instead of blocking the caller.
func (h *ChromaHighlighter) PrepareDocument(doc *editor.Document) {
	if h == nil {
		return
	}
	h.waitBudget.Store(int64(chromaFrameBudget))
	if doc == nil {
		h.mu.Lock()
		h.cacheGen++
		h.invalidateGen++
		h.cachedValid = false
		h.cachedDoc = nil
		h.cachedVersion = 0
		h.cachedLines = nil
		h.linesDone = 0
		h.stopWorker()
		h.mu.Unlock()
		return
	}

	ver := doc.Version()

	h.mu.RLock()
	if h.cachedValid && h.cachedDoc == doc && h.cachedVersion == ver {
		h.mu.RUnlock()
		return
	}
	gen := h.cacheGen
	invGen := h.invalidateGen
	h.mu.RUnlock()

	text := doc.Text()
	for {
		afterVer := doc.Version()
		if afterVer == ver {
			break
		}
		ver = afterVer
		text = doc.Text()
	}
	lines, _ := splitLines(text)

	h.mu.Lock()
	if h.invalidateGen == invGen && (h.cacheGen == gen || (h.cachedValid && h.cachedDoc == doc && ver > h.cachedVersion)) {
		h.cacheGen++
		h.cachedValid = true
		h.cachedDoc = doc
		h.cachedVersion = ver
		h.cachedLines = lines
		h.stopWorker()
		h.linesDone = len(lines)
		if text != "" && h.lexer != nil && !chromaLexerHung(h.lexer) {
			lineLens := make([]int, len(lines))
			for i, l := range lines {
				lineLens[i] = len(l.text)
			}
			h.linesDone = 0
			h.startWorker(lineLens, strings.ReplaceAll(text, "\r\n", "\n"))
		}
	}
	h.mu.Unlock()
}

// HighlightLine returns sorted, non-overlapping [editor.TokenSpan] values for
// lineIdx. When [ChromaHighlighter.PrepareDocument] has cached a matching lineIdx
// and lineText, multi-line spans from the document tokenization are returned
// (lexing up to lineIdx on first use); otherwise it falls back to standalone
// single-line Chroma tokenization.
func (h *ChromaHighlighter) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if h == nil || lineText == "" {
		return nil
	}

	h.mu.RLock()
	if h.cachedValid && lineIdx >= 0 && lineIdx < len(h.cachedLines) && h.cachedLines[lineIdx].text == lineText {
		if lineIdx < h.linesDone {
			spans := h.cachedLines[lineIdx].spans
			h.mu.RUnlock()
			return spans
		}
		h.mu.RUnlock()
		h.mu.Lock()
		if h.cachedValid && lineIdx < len(h.cachedLines) && h.cachedLines[lineIdx].text == lineText {
			h.lexThrough(lineIdx)
			spans := h.cachedLines[lineIdx].spans
			h.mu.Unlock()
			return spans
		}
		h.mu.Unlock()
	} else {
		h.mu.RUnlock()
	}

	return h.tokenizeSingleLine(lineText)
}

// tokenStyler returns the style lookup for this highlighter's tokens. The
// function does not reference h, so a lexer goroutine using it does not keep
// the highlighter reachable.
func (h *ChromaHighlighter) tokenStyler() func(chroma.TokenType) (TokenStyle, bool) {
	pal, st, baseBG := h.palette, h.chromaStyle, h.chromaBaseBG
	return func(tt chroma.TokenType) (TokenStyle, bool) {
		return chromaStyleForToken(pal, st, baseBG, tt)
	}
}

// chromaStyleForToken styles tt with Chroma style st when it is set, and with
// palette p otherwise.
func chromaStyleForToken(p Palette, st *chroma.Style, baseBG chroma.Colour, tt chroma.TokenType) (TokenStyle, bool) {
	switch tt {
	case chroma.EOFType, chroma.Ignore, chroma.None, chroma.Background:
		return TokenStyle{}, false
	}

	if st != nil {
		ts := chromaEntryToTokenStyle(st.Get(tt), baseBG)
		if tt == chroma.TextWhitespace && !ts.BG.IsSet() {
			return TokenStyle{}, false
		}
		return ts, !ts.IsZero()
	}

	if ts, ok := chromaTokenStyleFromPalette(p, tt); ok && !ts.IsZero() {
		return ts, true
	}
	return TokenStyle{}, false
}

func chromaTokenStyleFromPalette(p Palette, tt chroma.TokenType) (TokenStyle, bool) {
	switch tt {
	case chroma.Text, chroma.TextWhitespace, chroma.TextSymbol, chroma.Other:
		return TokenStyle{}, false
	case chroma.Error, chroma.GenericError, chroma.GenericTraceback, chroma.GenericDeleted:
		return p.Error, true
	case chroma.Comment, chroma.CommentHashbang, chroma.CommentMultiline,
		chroma.CommentSingle, chroma.CommentSpecial, chroma.CommentPreproc, chroma.CommentPreprocFile:
		return p.Comment, true
	case chroma.KeywordType:
		return p.Type, true
	case chroma.KeywordConstant:
		return p.Constant, true
	case chroma.Keyword, chroma.KeywordDeclaration, chroma.KeywordNamespace,
		chroma.KeywordPseudo, chroma.KeywordReserved, chroma.NameKeyword:
		return p.Keyword, true
	case chroma.NameFunction, chroma.NameFunctionMagic:
		return p.Function, true
	case chroma.NameBuiltin, chroma.NameBuiltinPseudo, chroma.NamePseudo:
		return p.Builtin, true
	case chroma.NameClass, chroma.NameException, chroma.NameNamespace:
		return p.Type, true
	case chroma.NameConstant:
		return p.Constant, true
	case chroma.NameProperty:
		return p.Property, true
	case chroma.NameTag:
		return p.Tag, true
	case chroma.NameAttribute, chroma.NameDecorator, chroma.NameLabel, chroma.NameEntity:
		return p.Attribute, true
	case chroma.NameOperator:
		return p.Operator, true
	case chroma.Name, chroma.NameOther, chroma.NameVariable, chroma.NameVariableAnonymous,
		chroma.NameVariableClass, chroma.NameVariableGlobal, chroma.NameVariableInstance, chroma.NameVariableMagic:
		return p.Variable, true
	case chroma.LiteralStringEscape, chroma.LiteralStringInterpol, chroma.LiteralStringAffix, chroma.LiteralStringBoolean:
		return p.Constant, true
	case chroma.LiteralStringRegex:
		return p.Builtin, true
	case chroma.LiteralString, chroma.LiteralStringAtom, chroma.LiteralStringBacktick,
		chroma.LiteralStringChar, chroma.LiteralStringDelimiter, chroma.LiteralStringDoc,
		chroma.LiteralStringDouble, chroma.LiteralStringHeredoc, chroma.LiteralStringName,
		chroma.LiteralStringOther, chroma.LiteralStringSingle, chroma.LiteralStringSymbol:
		return p.String, true
	case chroma.LiteralNumber, chroma.LiteralNumberBin, chroma.LiteralNumberFloat,
		chroma.LiteralNumberHex, chroma.LiteralNumberInteger, chroma.LiteralNumberIntegerLong,
		chroma.LiteralNumberOct, chroma.LiteralNumberByte:
		return p.Number, true
	case chroma.Literal, chroma.LiteralDate, chroma.LiteralOther:
		return p.Constant, true
	case chroma.Operator, chroma.OperatorWord, chroma.OperatorReserved:
		return p.Operator, true
	case chroma.Punctuation, chroma.TextPunctuation:
		return p.Punctuation, true
	case chroma.GenericHeading, chroma.GenericSubheading:
		return p.Heading, true
	case chroma.GenericEmph:
		return TokenStyle{FG: p.Default.FG, Attrs: style.AttrItalic}, true
	case chroma.GenericStrong:
		return TokenStyle{FG: p.Default.FG, Attrs: style.AttrBold}, true
	case chroma.GenericUnderline:
		return p.Link, true
	case chroma.GenericInserted:
		return TokenStyle{FG: p.String.FG}, true
	case chroma.Generic, chroma.GenericOutput, chroma.GenericPrompt:
		return p.Default, true
	default:
		// Fall back by Chroma token category.
		switch tt.Category() {
		case chroma.Keyword:
			return p.Keyword, true
		case chroma.Name:
			return p.Variable, true
		case chroma.Literal:
			if tt.SubCategory() == chroma.LiteralNumber {
				return p.Number, true
			}
			return p.String, true
		case chroma.Operator:
			return p.Operator, true
		case chroma.Punctuation:
			return p.Punctuation, true
		case chroma.Comment:
			return p.Comment, true
		default:
			return TokenStyle{}, false
		}
	}
}

// resolveChromaLexer resolves langOrFile to a Chroma lexer, never returning one
// listed in brokenChromaLexers.
func resolveChromaLexer(langOrFile string) chroma.Lexer {
	needle := strings.TrimSpace(langOrFile)
	if needle == "" {
		return lexers.Fallback
	}

	var lex chroma.Lexer
	if strings.ContainsAny(needle, "/\\.") {
		lex = lexers.Match(needle)
		if lex == nil {
			lex = lexers.Get(needle)
		}
	} else {
		lex = lexers.Get(needle)
		if lex == nil {
			lex = lexers.Match(needle)
		}
	}
	return usableChromaLexer(lex)
}
