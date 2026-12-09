package syntax

import (
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/alecthomas/chroma/v2"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

type compiledMDTemplate struct {
	tsLang       *Language
	tsQuery      *Query
	chromaLex    chroma.Lexer
	chromaStyle  *chroma.Style
	chromaBaseBG chroma.Colour
	palette      Palette
}

func (t *compiledMDTemplate) instantiate() editor.DocumentHighlighter {
	if t.tsLang != nil && t.tsQuery != nil && t.tsLang.NewParser != nil {
		if p := t.tsLang.NewParser(); p != nil {
			return &TreeSitterHighlighter{
				lang:    t.tsLang,
				query:   t.tsQuery,
				parser:  p,
				palette: t.palette,
			}
		}
	}
	if t.chromaLex != nil {
		return &ChromaHighlighter{
			lexer:        t.chromaLex,
			palette:      t.palette,
			chromaStyle:  t.chromaStyle,
			chromaBaseBG: t.chromaBaseBG,
		}
	}
	// No engine serves this language: a nil highlighter tells the Markdown
	// view to render the block as plain code, as it does for a fence without
	// a language.
	return nil
}

// MarkdownHighlighter returns a highlighter factory function suitable for
// [github.com/nickheyer/matrix/ui.MarkdownProps.Highlight] in
// [github.com/nickheyer/matrix/ui.MarkdownWith].
//
// The factory returns nil, leaving the block unhighlighted, for a fence
// without a language. With [EngineAuto] a language that has no registered
// Tree-sitter [Language] (or whose [WithQuery] query does not compile) is
// highlighted by Chroma instead; with [EngineTreeSitter] it is left
// unhighlighted too, just as [NewHighlighter] reports an error for it rather
// than switch engines.
//
// Compiled Tree-sitter queries and Chroma lexers are cached per language tag
// while returning lightweight per-block [editor.DocumentHighlighter] instances
// that support multi-line fenced code blocks cleanly and concurrently.
func MarkdownHighlighter(opts ...Option) func(lang string) editor.Highlighter {
	cfg, err := resolveOptions(opts...)
	if err != nil {
		// Keep the caller's theme/palette/engine when only the Chroma style
		// name is unknown.
		cfg, err = resolveOptions(append(slices.Clone(opts), dropUnknownChromaStyle)...)
	}
	if err != nil {
		cfg = &config{
			engine:  EngineAuto,
			palette: PaletteFromTheme(&style.TokyoNight),
		}
	}
	return newMarkdownFactory(cfg).highlighter
}

// markdownLanguageTag extracts the language from a fenced code block info
// string. CommonMark makes the first word the language; the common attribute
// forms `rust,ignore`, `{.python .numberLines}`, `{r, echo=FALSE}` and
// `python{linenos=table}` are reduced to their language as well.
func markdownLanguageTag(info string) string {
	s := strings.TrimSpace(info)
	if strings.HasPrefix(s, "{") {
		s = s[1:]
		if i := strings.IndexByte(s, '}'); i >= 0 {
			s = s[:i]
		}
		s = strings.TrimSpace(s)
	}
	if i := strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == '{'
	}); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(strings.TrimPrefix(s, "."))
}

// maxMarkdownTemplates bounds the per-factory template cache: language tags come
// from document content, so an unbounded cache would grow with every distinct
// tag a long-running view is shown. Tags beyond the bound are still resolved,
// just not retained.
const maxMarkdownTemplates = 256

type markdownFactory struct {
	cfg    *config
	baseBG chroma.Colour

	mu    sync.RWMutex
	cache map[string]*compiledMDTemplate
}

func newMarkdownFactory(cfg *config) *markdownFactory {
	f := &markdownFactory{cfg: cfg, cache: make(map[string]*compiledMDTemplate)}
	if cfg.chromaStyle != nil {
		f.baseBG = cfg.chromaStyle.Get(chroma.Background).Background
	}
	return f
}

func (f *markdownFactory) cacheLen() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.cache)
}

func (f *markdownFactory) highlighter(lang string) editor.Highlighter {
	key := markdownLanguageTag(lang)
	if key == "" {
		return nil
	}

	f.mu.RLock()
	tmpl := f.cache[key]
	f.mu.RUnlock()
	if tmpl != nil {
		return tmpl.instantiate()
	}

	tmpl = buildMarkdownTemplate(key, f.cfg, f.baseBG)

	f.mu.Lock()
	if existing := f.cache[key]; existing != nil {
		tmpl = existing
	} else if len(f.cache) < maxMarkdownTemplates {
		f.cache[key] = tmpl
	}
	f.mu.Unlock()

	return tmpl.instantiate()
}

func buildMarkdownTemplate(langKey string, cfg *config, baseBG chroma.Colour) *compiledMDTemplate {
	tmpl := &compiledMDTemplate{
		palette:      cfg.palette,
		chromaStyle:  cfg.chromaStyle,
		chromaBaseBG: baseBG,
	}

	if cfg.engine != EngineChroma {
		tsLang := cfg.language
		if tsLang == nil {
			tsLang, _ = LookupLanguage(langKey)
		}
		if tsLang != nil && tsLang.NewParser != nil {
			scm := tsLang.DefaultQuery
			if cfg.hasQuery {
				scm = cfg.query
			}
			if q, err := ParseQuery(scm); err == nil {
				tmpl.tsLang = tsLang
				tmpl.tsQuery = q
				return tmpl
			}
		}
		if cfg.engine == EngineTreeSitter {
			// Tree-sitter was asked for explicitly: switching to Chroma would
			// silently override that choice (NewHighlighter refuses the same
			// request with an error), so the block stays plain.
			return tmpl
		}
	}

	tmpl.chromaLex = resolveChromaLexer(langKey)
	return tmpl
}
