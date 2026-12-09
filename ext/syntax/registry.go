package syntax

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

// EngineKind selects which syntax highlighting backend powers a highlighter.
type EngineKind uint8

const (
	// EngineAuto chooses Tree-sitter when a matching [Language] is registered
	// (including built-in Go, JSON, and TOML), and Chroma otherwise.
	EngineAuto EngineKind = iota
	// EngineChroma forces the Chroma v2 lexer backend.
	EngineChroma
	// EngineTreeSitter forces the Tree-sitter CST/query backend.
	EngineTreeSitter
)

// Option configures highlighters constructed via [NewHighlighter],
// [NewChromaHighlighter], [NewTreeSitterHighlighter], [ForFile],
// [ForLanguage], and [MarkdownHighlighter].
type Option func(*config)

type config struct {
	engine          EngineKind
	theme           *style.Theme
	palette         Palette
	chromaStyleName string
	chromaStyle     *chroma.Style
	query           string
	hasQuery        bool
	language        *Language
}

// WithEngine selects the highlighting engine backend ([EngineAuto],
// [EngineChroma], or [EngineTreeSitter]).
func WithEngine(kind EngineKind) Option {
	return func(c *config) {
		c.engine = kind
	}
}

// WithTheme derives the syntax [Palette] from Matrix theme th.
func WithTheme(th *style.Theme) Option {
	return func(c *config) {
		c.theme = th
		c.palette = PaletteFromTheme(th)
		c.chromaStyleName = ""
		c.chromaStyle = nil
	}
}

// WithPalette sets an explicit semantic [Palette].
func WithPalette(p Palette) Option {
	return func(c *config) {
		c.palette = p
		c.chromaStyleName = ""
		c.chromaStyle = nil
	}
}

// WithChromaStyle configures highlighting using a named built-in Chroma style
// (for example, "tokyonight-night", "monokai", "github", or "dracula").
func WithChromaStyle(name string) Option {
	return func(c *config) {
		c.chromaStyleName = name
	}
}

// WithQuery overrides the Tree-sitter S-expression highlight query used by
// [TreeSitterHighlighter].
func WithQuery(scm string) Option {
	return func(c *config) {
		c.query = scm
		c.hasQuery = true
	}
}

// WithLanguage supplies an explicit Tree-sitter [Language] (for example, an
// adapter around an external CGO or WASM Tree-sitter parser).
func WithLanguage(lang *Language) Option {
	return func(c *config) {
		c.language = lang
	}
}

func resolveOptions(opts ...Option) (*config, error) {
	cfg := &config{
		engine:  EngineAuto,
		palette: PaletteFromTheme(&style.TokyoNight),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	if cfg.chromaStyleName != "" {
		key := strings.ToLower(strings.TrimSpace(cfg.chromaStyleName))
		st, ok := styles.Registry[key]
		if !ok || st == nil {
			return nil, fmt.Errorf("syntax: unknown chroma style %q", cfg.chromaStyleName)
		}
		pal, _ := PaletteFromChromaStyle(cfg.chromaStyleName)
		cfg.palette = pal
		cfg.chromaStyle = st
	}
	return cfg, nil
}

// NewHighlighter constructs an [editor.DocumentHighlighter] for a language name,
// alias, extension, or filename according to opts.
func NewHighlighter(langOrFile string, opts ...Option) (editor.DocumentHighlighter, error) {
	cfg, err := resolveOptions(opts...)
	if err != nil {
		return nil, err
	}

	switch cfg.engine {
	case EngineChroma:
		return NewChromaHighlighter(langOrFile, opts...)
	case EngineTreeSitter:
		lang := cfg.language
		if lang == nil {
			lang, _ = LookupLanguage(langOrFile)
		}
		if lang == nil {
			return nil, fmt.Errorf("syntax: no tree-sitter language registered for %q", langOrFile)
		}
		return NewTreeSitterHighlighter(lang, opts...)
	default: // EngineAuto
		lang := cfg.language
		if lang == nil {
			lang, _ = LookupLanguage(langOrFile)
		}
		if lang != nil {
			return NewTreeSitterHighlighter(lang, opts...)
		}
		return NewChromaHighlighter(langOrFile, opts...)
	}
}

// ForFile returns an [editor.DocumentHighlighter] suited for filename, falling
// back cleanly if an explicit engine or option cannot be satisfied.
func ForFile(filename string, opts ...Option) editor.DocumentHighlighter {
	if hl, err := NewHighlighter(filename, opts...); err == nil {
		return hl
	}
	return fallbackHighlighter(filename, opts...)
}

// ForLanguage returns an [editor.DocumentHighlighter] suited for lang, falling
// back cleanly if an explicit engine or option cannot be satisfied.
func ForLanguage(lang string, opts ...Option) editor.DocumentHighlighter {
	if hl, err := NewHighlighter(lang, opts...); err == nil {
		return hl
	}
	return fallbackHighlighter(lang, opts...)
}

func fallbackHighlighter(langOrFile string, opts ...Option) editor.DocumentHighlighter {
	// Drop only an unknown Chroma style name, keeping engine, theme, palette,
	// query, and language options.
	sanitized := append(slices.Clone(opts), dropUnknownChromaStyle)
	if hl, err := NewHighlighter(langOrFile, sanitized...); err == nil {
		return hl
	}
	// Retry forcing Chroma while preserving safe theme/palette options.
	safeOpts := append(sanitized, WithEngine(EngineChroma))
	if hl, err := NewChromaHighlighter(langOrFile, safeOpts...); err == nil {
		return hl
	}
	if hl, err := NewChromaHighlighter(langOrFile); err == nil {
		return hl
	}
	return noopDocumentHighlighter{}
}

// dropUnknownChromaStyle clears a [WithChromaStyle] name that is not a
// registered Chroma style, so the remaining options still apply.
func dropUnknownChromaStyle(c *config) {
	if c.chromaStyleName == "" {
		return
	}
	if st, ok := styles.Registry[strings.ToLower(strings.TrimSpace(c.chromaStyleName))]; !ok || st == nil {
		c.chromaStyleName = ""
	}
}

type noopDocumentHighlighter struct{}

// PrepareDocument implements [editor.DocumentHighlighter] as a no-op.
func (noopDocumentHighlighter) PrepareDocument(*editor.Document) {}

// HighlightLine implements [editor.Highlighter] as a no-op.
func (noopDocumentHighlighter) HighlightLine(int, string) []editor.TokenSpan { return nil }

// DetectLanguage infers the canonical language name from filename and/or a
// source text sample, returning "" when no confident match is found.
func DetectLanguage(filename, sample string) string {
	name := strings.TrimSpace(filename)
	if name != "" {
		if lang, ok := LookupLanguage(name); ok && lang != nil {
			return lang.Name
		}
		if lex := lexers.Match(name); lex != nil && lex.Config() != nil {
			if isBrokenChromaLexer(lex) {
				return "" // highlighted as plain text
			}
			if cfgName := lex.Config().Name; cfgName != "" && cfgName != "fallback" {
				return cfgName
			}
		}
	}

	trimmed := strings.TrimSpace(sample)
	if trimmed == "" {
		return ""
	}

	if heur := detectHeuristicLanguage(trimmed); heur != "" {
		return heur
	}

	if lex := lexers.Analyse(sample); lex != nil && lex.Config() != nil && !isBrokenChromaLexer(lex) {
		if cfgName := lex.Config().Name; cfgName != "" && cfgName != "fallback" {
			return cfgName
		}
	}

	return ""
}

func detectHeuristicLanguage(trimmed string) string {
	// JSON object or array heuristic.
	if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
		return "JSON"
	}
	// Go heuristic.
	if strings.HasPrefix(trimmed, "package ") && (strings.Contains(trimmed, "\nfunc ") || strings.Contains(trimmed, "\nimport ")) {
		return "Go"
	}
	// TOML heuristic: [section] header combined with key = value line.
	hasSection := false
	hasPair := false
	for _, line := range strings.Split(trimmed, "\n") {
		lt := strings.TrimSpace(line)
		if lt == "" || strings.HasPrefix(lt, "#") {
			continue
		}
		if strings.HasPrefix(lt, "[") && strings.HasSuffix(lt, "]") {
			hasSection = true
		} else if eq := strings.IndexByte(lt, '='); eq > 0 && !strings.Contains(lt[:eq], ":") && !strings.HasPrefix(lt, "{") {
			hasPair = true
		}
	}
	if hasSection && hasPair {
		return "TOML"
	}
	return ""
}

// Languages returns a sorted, deduplicated slice of all supported language
// names from both registered Tree-sitter languages and Chroma lexers.
func Languages() []string {
	seen := make(map[string]string)
	for _, n := range lexers.Names(false) {
		if _, broken := brokenChromaLexers[n]; broken {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(n))
		if key != "" {
			seen[key] = n
		}
	}
	for _, n := range registeredLanguageNames() {
		key := strings.ToLower(strings.TrimSpace(n))
		if key != "" {
			seen[key] = n
		}
	}
	out := make([]string, 0, len(seen))
	for _, n := range seen {
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b string) int {
		la, lb := strings.ToLower(a), strings.ToLower(b)
		if la != lb {
			return strings.Compare(la, lb)
		}
		return strings.Compare(a, b)
	})
	return out
}
