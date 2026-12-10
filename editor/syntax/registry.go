package syntax

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/style"
)

// Factory constructs an [editor.Highlighter] styled for theme th.
type Factory func(th *style.Theme) editor.Highlighter

var registry = map[string]Factory{
	"go":         newGoHighlighter,
	"json":       newJSONHighlighter,
	"toml":       newTOMLHighlighter,
	"yaml":       newYAMLHighlighter,
	"markdown":   newMarkdownHighlighter,
	"rust":       func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(rustSpec, th) },
	"typescript": func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(tsSpec, th) },
	"javascript": func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(tsSpec, th) },
	"python":     func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(pythonSpec, th) },
	"c":          func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(cSpec, th) },
	"cpp":        func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(cSpec, th) },
	"shell":      func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(shellSpec, th) },
	"sql":        func(th *style.Theme) editor.Highlighter { return newCodeHighlighter(sqlSpec, th) },
}

var aliases = map[string]string{
	"golang":   "go",
	"js":       "javascript",
	"jsx":      "javascript",
	"mjs":      "javascript",
	"ts":       "typescript",
	"tsx":      "typescript",
	"rs":       "rust",
	"py":       "python",
	"md":       "markdown",
	"yml":      "yaml",
	"sh":       "shell",
	"bash":     "shell",
	"zsh":      "shell",
	"cc":       "cpp",
	"cxx":      "cpp",
	"h":        "c",
	"hpp":      "cpp",
	"postgres": "sql",
}

// DetectLanguage infers a canonical language name from a file path or extension.
func DetectLanguage(filename string) string {
	base := strings.ToLower(filepath.Base(filename))
	switch base {
	case "makefile", "gnumakefile":
		return "shell"
	case "go.mod", "go.sum":
		return "toml"
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(base)), ".")
	if ext == "" {
		return ""
	}
	if canon, ok := aliases[ext]; ok {
		return canon
	}
	if _, ok := registry[ext]; ok {
		return ext
	}
	return ""
}

// ForLanguage returns a pure-Go highlighter for lang styled with th, or nil if
// lang has no registered highlighter.
func ForLanguage(lang string, th *style.Theme) editor.Highlighter {
	key := strings.ToLower(strings.TrimSpace(lang))
	if canon, ok := aliases[key]; ok {
		key = canon
	}
	if th == nil {
		th = &style.TokyoNight
	}
	fn := registry[key]
	if fn == nil {
		return nil
	}
	return fn(th)
}

// ForFilename detects the language from filename and returns the matching
// highlighter styled with th, or nil if unrecognized.
func ForFilename(filename string, th *style.Theme) editor.Highlighter {
	lang := DetectLanguage(filename)
	if lang == "" {
		return nil
	}
	return ForLanguage(lang, th)
}

// Languages returns all canonical language identifiers sorted alphabetically.
func Languages() []string {
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
