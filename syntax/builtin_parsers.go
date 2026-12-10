package syntax

import (
	"bytes"
	"go/scanner"
	"go/token"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// --- Shared Concrete Syntax Tree (CST) & Registry ---

type cstNode struct {
	kind       string
	named      bool
	startByte  uint32
	endByte    uint32
	startPoint Point
	endPoint   Point
	parent     *cstNode
	children   []*cstNode
	fields     []string
}

// Type returns the node's Tree-sitter grammar type name.
func (n *cstNode) Type() string { return n.kind }

// IsNamed reports whether the node is a named CST grammar rule.
func (n *cstNode) IsNamed() bool { return n.named }

// StartByte returns the inclusive starting byte offset of the node.
func (n *cstNode) StartByte() uint32 { return n.startByte }

// EndByte returns the exclusive ending byte offset of the node.
func (n *cstNode) EndByte() uint32 { return n.endByte }

// StartPoint returns the starting row/column position of the node.
func (n *cstNode) StartPoint() Point { return n.startPoint }

// EndPoint returns the ending row/column position of the node.
func (n *cstNode) EndPoint() Point { return n.endPoint }

// ChildCount returns the number of child nodes.
func (n *cstNode) ChildCount() int { return len(n.children) }

// Child returns the i-th child node or nil when out of range.
func (n *cstNode) Child(i int) SyntaxNode {
	if i < 0 || i >= len(n.children) || n.children[i] == nil {
		return nil
	}
	return n.children[i]
}

// FieldNameForChild returns the field name assigned to child i, or "".
func (n *cstNode) FieldNameForChild(i int) string {
	if i < 0 || i >= len(n.fields) {
		return ""
	}
	return n.fields[i]
}

// ChildByFieldName returns the first child node matching field name, or nil.
func (n *cstNode) ChildByFieldName(name string) SyntaxNode {
	if name == "" {
		return nil
	}
	for i, f := range n.fields {
		if f == name && i < len(n.children) && n.children[i] != nil {
			return n.children[i]
		}
	}
	return nil
}

// Parent returns the parent node or nil for the root node.
func (n *cstNode) Parent() SyntaxNode {
	if n.parent == nil {
		return nil
	}
	return n.parent
}

func (n *cstNode) addChild(field string, ch *cstNode) {
	if ch == nil {
		return
	}
	ch.parent = n
	n.children = append(n.children, ch)
	n.fields = append(n.fields, field)
	if len(n.children) == 1 {
		if n.endByte == n.startByte {
			n.startByte = ch.startByte
			n.startPoint = ch.startPoint
			n.endByte = ch.endByte
			n.endPoint = ch.endPoint
			return
		}
	}
	if ch.startByte < n.startByte {
		n.startByte = ch.startByte
		n.startPoint = ch.startPoint
	}
	if ch.endByte > n.endByte {
		n.endByte = ch.endByte
		n.endPoint = ch.endPoint
	}
}

type cstTree struct {
	root *cstNode
}

// RootNode returns the root CST node of the parsed tree.
func (t *cstTree) RootNode() SyntaxNode {
	if t == nil || t.root == nil {
		return nil
	}
	return t.root
}

// Edit applies an incremental byte and point edit across the CST.
func (t *cstTree) Edit(edit InputEdit) {
	if t == nil || t.root == nil {
		return
	}
	applyEditNode(t.root, edit)
}

// applyEditNode shifts the positions of every node of the tree under root for edit. Trees can be
// as deep as their source is long (an operator or selector chain nests once per element), so
// the walk keeps its own stack instead of recursing.
func applyEditNode(root *cstNode, edit InputEdit) {
	deltaBytes := int64(edit.NewEndByte) - int64(edit.OldEndByte)
	stack := []*cstNode{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil || n.endByte <= edit.StartByte {
			continue
		}
		if n.startByte >= edit.OldEndByte {
			n.startByte = clampUint32Add(n.startByte, deltaBytes)
			n.endByte = clampUint32Add(n.endByte, deltaBytes)
			n.startPoint = shiftPoint(n.startPoint, edit)
			n.endPoint = shiftPoint(n.endPoint, edit)
		} else {
			if n.startByte > edit.StartByte {
				// The node started inside the replaced text: like Tree-sitter,
				// move its start to the end of the new text so it cannot point
				// past the edited source or outside its parent.
				n.startByte = edit.NewEndByte
				n.startPoint = edit.NewEndPoint
			}
			if n.endByte >= edit.OldEndByte {
				n.endByte = clampUint32Add(n.endByte, deltaBytes)
				n.endPoint = shiftPoint(n.endPoint, edit)
			} else {
				n.endByte = edit.NewEndByte
				n.endPoint = edit.NewEndPoint
			}
			if n.endByte < n.startByte {
				n.endByte = n.startByte
				n.endPoint = n.startPoint
			}
		}
		stack = append(stack, n.children...)
	}
}

func clampUint32Add(v uint32, delta int64) uint32 {
	res := int64(v) + delta
	if res < 0 {
		return 0
	}
	return uint32(res)
}

func shiftPoint(pt Point, edit InputEdit) Point {
	if pt.Row < edit.OldEndPoint.Row {
		return pt
	}
	if pt.Row == edit.OldEndPoint.Row {
		col := int64(pt.Column) - int64(edit.OldEndPoint.Column) + int64(edit.NewEndPoint.Column)
		if col < 0 {
			col = 0
		}
		return Point{Row: edit.NewEndPoint.Row, Column: uint32(col)}
	}
	rowDelta := int64(edit.NewEndPoint.Row) - int64(edit.OldEndPoint.Row)
	row := int64(pt.Row) + rowDelta
	if row < 0 {
		row = 0
	}
	return Point{Row: uint32(row), Column: pt.Column}
}

type pointTable struct {
	lineStarts []uint32
	srcLen     uint32
}

func newPointTable(src []byte) pointTable {
	starts := []uint32{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, uint32(i+1))
		}
	}
	return pointTable{lineStarts: starts, srcLen: uint32(len(src))}
}

func (pt pointTable) at(off uint32) Point {
	if off > pt.srcLen {
		off = pt.srcLen
	}
	idx := sort.Search(len(pt.lineStarts), func(i int) bool {
		return pt.lineStarts[i] > off
	}) - 1
	if idx < 0 {
		idx = 0
	}
	return Point{Row: uint32(idx), Column: off - pt.lineStarts[idx]}
}

func newLeaf(pt pointTable, kind string, named bool, start, end uint32) *cstNode {
	if end < start {
		end = start
	}
	return &cstNode{
		kind:       kind,
		named:      named,
		startByte:  start,
		endByte:    end,
		startPoint: pt.at(start),
		endPoint:   pt.at(end),
	}
}

// newNode returns an interior node; its range grows as children are added.
func newNode(pt pointTable, kind string, named bool, start, end uint32) *cstNode {
	return newLeaf(pt, kind, named, start, end)
}

// attachStringEscapes adds an escape_sequence child for every backslash escape
// inside node. goOctal enables Go's three-digit octal escapes (`\101`).
func attachStringEscapes(node *cstNode, src []byte, pt pointTable, quoteOffset uint32, goOctal bool) {
	if node == nil {
		return
	}
	start := node.startByte + quoteOffset
	end := node.endByte
	if end > uint32(len(src)) {
		end = uint32(len(src))
	}
	// Exclude closing quote(s) if present.
	limit := end
	if limit > start && quoteOffset > 0 && bytes.HasSuffix(src[start:limit], src[node.startByte:node.startByte+quoteOffset]) {
		limit -= quoteOffset
	}
	for i := int(start); i < int(limit)-1; {
		if src[i] != '\\' {
			i++
			continue
		}
		escStart := uint32(i)
		i++
		if i >= int(limit) {
			break
		}
		switch src[i] {
		case 'x':
			i = scanEscapeHex(src, i+1, int(limit), 2)
		case 'u':
			i = scanEscapeHex(src, i+1, int(limit), 4)
		case 'U':
			i = scanEscapeHex(src, i+1, int(limit), 8)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			if !goOctal {
				i++
				break
			}
			for count := 0; count < 3 && i < int(limit) && src[i] >= '0' && src[i] <= '7'; count++ {
				i++
			}
		default:
			_, sz := utf8.DecodeRune(src[i:limit])
			if sz <= 0 {
				sz = 1
			}
			i += sz
		}
		node.addChild("", newLeaf(pt, "escape_sequence", true, escStart, uint32(i)))
	}
}

func scanEscapeHex(src []byte, i, limit, maxDigits int) int {
	for count := 0; count < maxDigits && i < limit && isHexDigit(src[i]); count++ {
		i++
	}
	return i
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// --- Built-in Language Registry ---

var (
	langMu         sync.RWMutex
	langByKey      = make(map[string]*Language)
	langByExt      = make(map[string]*Language)
	langByFilename = make(map[string]*Language)
	registeredAll  = make(map[string]*Language)
)

func init() {
	registerBuiltin("go", goLanguage, []string{"golang"}, []string{".go"}, nil)
	registerBuiltin("json", jsonLanguage, []string{"jsonc"}, []string{".json"}, nil)
	registerBuiltin("toml", tomlLanguage, nil, []string{".toml"}, []string{"Cargo.toml", "pyproject.toml", "Gopkg.toml"})
}

func registerBuiltin(name string, lang *Language, aliases, exts, filenames []string) {
	key := strings.ToLower(name)
	langByKey[key] = lang
	registeredAll[key] = lang
	for _, a := range aliases {
		langByKey[strings.ToLower(a)] = lang
	}
	for _, ext := range exts {
		langByExt[strings.ToLower(ext)] = lang
	}
	for _, fn := range filenames {
		langByFilename[strings.ToLower(fn)] = lang
	}
}

// RegisterLanguage registers a custom Tree-sitter [Language] along with optional
// aliases or file extensions (for example, ".rs", "rust") so [LookupLanguage],
// [NewHighlighter], [ForFile], and [ForLanguage] can discover it automatically.
func RegisterLanguage(lang *Language, aliasesAndExts ...string) {
	if lang == nil || strings.TrimSpace(lang.Name) == "" {
		return
	}
	langMu.Lock()
	defer langMu.Unlock()

	key := strings.ToLower(strings.TrimSpace(lang.Name))
	langByKey[key] = lang
	registeredAll[key] = lang
	for _, item := range aliasesAndExts {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			continue
		}
		if strings.HasPrefix(v, ".") {
			langByExt[v] = lang
		} else {
			langByKey[v] = lang
		}
	}
}

// BuiltinLanguage returns one of the built-in pure-Go Tree-sitter [Language]
// definitions ("go", "json", or "toml", case-insensitive) and reports whether
// a match was found.
func BuiltinLanguage(name string) (*Language, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	switch key {
	case "go", "golang":
		return goLanguage, true
	case "json", "jsonc":
		return jsonLanguage, true
	case "toml":
		return tomlLanguage, true
	default:
		return nil, false
	}
}

// LookupLanguage resolves a registered Tree-sitter [Language] by name, alias,
// extension, or filename.
func LookupLanguage(langOrFile string) (*Language, bool) {
	needle := strings.TrimSpace(langOrFile)
	if needle == "" {
		return nil, false
	}
	lower := strings.ToLower(needle)

	langMu.RLock()
	defer langMu.RUnlock()

	if l, ok := langByKey[lower]; ok {
		return l, true
	}
	base := strings.ToLower(filepath.Base(needle))
	if l, ok := langByFilename[base]; ok {
		return l, true
	}
	if ext := strings.ToLower(filepath.Ext(base)); ext != "" {
		if l, ok := langByExt[ext]; ok {
			return l, true
		}
	}
	if strings.HasPrefix(lower, ".") {
		if l, ok := langByExt[lower]; ok {
			return l, true
		}
	}
	return nil, false
}

func registeredLanguageNames() []string {
	langMu.RLock()
	defer langMu.RUnlock()
	out := make([]string, 0, len(registeredAll))
	for _, l := range registeredAll {
		out = append(out, l.Name)
	}
	slices.Sort(out)
	return out
}

// --- 1. Built-in Go CST Parser & Query ---

var goLanguage = &Language{
	Name:         "Go",
	NewParser:    func() Parser { return goParser{} },
	DefaultQuery: goDefaultQuery,
}

const goDefaultQuery = `
; Base identifiers
(identifier) @variable
(type_identifier) @type
(field_identifier) @property
(package_identifier) @namespace

; Builtin types and functions
((type_identifier) @type.builtin
 (#any-of? @type.builtin
   "any" "bool" "byte" "comparable" "complex64" "complex128"
   "error" "float32" "float64" "int" "int8" "int16" "int32" "int64"
   "rune" "string" "uint" "uint8" "uint16" "uint32" "uint64" "uintptr"))

((identifier) @function.builtin
 (#any-of? @function.builtin
   "append" "cap" "clear" "close" "complex" "copy" "delete" "imag"
   "len" "make" "max" "min" "new" "panic" "print" "println" "real" "recover"))

; Constants
((identifier) @constant
 (#match? @constant "^[A-Z][A-Z0-9_]+$"))
[(true) (false) (nil) (iota)] @constant.builtin

; Function and method declarations & calls
(function_declaration name: (identifier) @function)
(method_declaration name: (field_identifier) @function.method)
(call_expression function: (identifier) @function)
(call_expression function: (selector_expression field: (field_identifier) @function.method))
(call_expression
 function: (identifier) @function.builtin
 (#any-of? @function.builtin
   "append" "cap" "clear" "close" "complex" "copy" "delete" "imag"
   "len" "make" "max" "min" "new" "panic" "print" "println" "real" "recover"))

; Literals and comments
[(interpreted_string_literal) (raw_string_literal) (rune_literal)] @string
(escape_sequence) @constant
[(int_literal) (float_literal) (imaginary_literal)] @number
(comment) @comment
(ERROR) @error

; Keywords
[
  "break" "case" "chan" "const" "continue" "default" "defer" "else"
  "fallthrough" "for" "func" "go" "goto" "if" "import" "interface"
  "map" "package" "range" "return" "select" "struct" "switch" "type" "var"
] @keyword

; Operators & punctuation
[
  "+" "-" "*" "/" "%" "&" "|" "^" "<<" ">>" "&^"
  "+=" "-=" "*=" "/=" "%=" "&=" "|=" "^=" "<<=" ">>=" "&^="
  "&&" "||" "<-" "++" "--" "==" "<" ">" "=" "!" "!=" "<=" ">=" ":=" "..." "~"
] @operator

["(" ")" "{" "}" "[" "]" "," "." ";" ":"] @punctuation
`

type goTok struct {
	tok   token.Token
	lit   string
	start uint32
	end   uint32
	// auto marks a semicolon the scanner inserted at a line end; it has no
	// source text but still terminates statements and declarations.
	auto bool
}

type goParser struct{}

// Parse parses Go source bytes into a Tree-sitter-compatible CST.
func (goParser) Parse(src []byte, _ SyntaxTree) (SyntaxTree, error) {
	pt := newPointTable(src)
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, scanner.ScanComments)

	codeToks := make([]goTok, 0, len(src)/4+16)
	var comments []goTok
	var prevEnd uint32

	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && lit == "\n" {
			// Keep automatic semicolons as statement terminators (as the Go
			// grammar does) but give them no text: anchor them, zero-width,
			// at the end of the token they follow, so they can never overlap
			// a comment (the scanner reports some inside a /*...*/ comment).
			codeToks = append(codeToks, goTok{tok: tok, lit: lit, start: prevEnd, end: prevEnd, auto: true})
			continue
		}
		start := uint32(max(0, min(len(src), file.Offset(pos))))
		end := computeGoTokenEnd(src, start, tok, lit)
		gt := goTok{tok: tok, lit: lit, start: start, end: end}
		if tok == token.COMMENT {
			comments = append(comments, gt)
		} else {
			codeToks = append(codeToks, gt)
			prevEnd = end
		}
	}

	p := &goCSTBuilder{
		src:  src,
		pt:   pt,
		toks: codeToks,
	}
	root := p.parseSourceFile()
	if len(comments) > 0 {
		cNodes := make([]*cstNode, len(comments))
		for i, c := range comments {
			cNodes[i] = newLeaf(pt, "comment", true, c.start, c.end)
		}
		attachComments(root, cNodes)
	}
	return &cstTree{root: root}, nil
}

// ignoresOldTree marks the built-in Go parser as always parsing from scratch.
func (goParser) ignoresOldTree() {}

func computeGoTokenEnd(src []byte, start uint32, tok token.Token, lit string) uint32 {
	n := uint32(len(src))
	if start >= n {
		return n
	}
	switch tok {
	case token.COMMENT:
		if start+1 < n && src[start+1] == '/' {
			idx := bytes.IndexByte(src[start:], '\n')
			if idx < 0 {
				return n
			}
			return start + uint32(idx)
		}
		if start+1 < n && src[start+1] == '*' {
			idx := bytes.Index(src[start+2:], []byte("*/"))
			if idx < 0 {
				return n
			}
			return start + 2 + uint32(idx) + 2
		}
	case token.STRING:
		if src[start] == '`' {
			idx := bytes.IndexByte(src[start+1:], '`')
			if idx < 0 {
				return n
			}
			return start + 1 + uint32(idx) + 1
		}
		return scanQuotedEnd(src, start, '"')
	case token.CHAR:
		return scanQuotedEnd(src, start, '\'')
	case token.ILLEGAL:
		_, sz := utf8.DecodeRune(src[start:])
		if sz <= 0 {
			sz = 1
		}
		return min(n, start+uint32(sz))
	}
	if lit != "" {
		return min(n, start+uint32(len(lit)))
	}
	s := tok.String()
	return min(n, start+uint32(len(s)))
}

func scanQuotedEnd(src []byte, start uint32, quote byte) uint32 {
	n := len(src)
	i := int(start) + 1
	for i < n {
		c := src[i]
		if c == '\\' {
			if i+1 >= n {
				return uint32(n)
			}
			if src[i+1] == '\n' || (src[i+1] == '\r' && i+2 < n && src[i+2] == '\n') {
				return uint32(i + 1)
			}
			_, sz := utf8.DecodeRune(src[i+1:])
			if sz <= 0 {
				sz = 1
			}
			i += 1 + sz
			continue
		}
		if c == quote {
			return uint32(i + 1)
		}
		if c == '\n' {
			return uint32(i)
		}
		i++
	}
	return uint32(n)
}

// attachComments merges comments (sorted by start and non-overlapping) into the
// tree rooted at root in a single pass: a comment enclosed by a named child that
// has children of its own descends into that child, every other comment is
// spliced among the node's children in start order. Each node that receives
// comments is rebuilt once, so the cost is linear in the touched children plus
// the comments, however many comments a single node receives. The descent uses
// an explicit stack because operator, selector and call chains form trees as
// deep as they are long.
func attachComments(root *cstNode, comments []*cstNode) {
	type pending struct {
		node     *cstNode
		comments []*cstNode
	}
	stack := []pending{{root, comments}}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node, comments := p.node, p.comments
		if len(comments) == 0 {
			continue
		}
		merged := make([]*cstNode, 0, len(node.children)+len(comments))
		mergedFields := make([]string, 0, len(node.children)+len(comments))
		ci := 0
		for i, ch := range node.children {
			for ci < len(comments) && comments[ci].startByte < ch.startByte {
				comments[ci].parent = node
				merged = append(merged, comments[ci])
				mergedFields = append(mergedFields, "")
				ci++
			}
			if ch.named && len(ch.children) > 0 {
				j := ci
				for j < len(comments) && comments[j].startByte >= ch.startByte && comments[j].endByte <= ch.endByte {
					j++
				}
				if j > ci {
					stack = append(stack, pending{ch, comments[ci:j]})
					ci = j
				}
			}
			merged = append(merged, ch)
			field := ""
			if i < len(node.fields) {
				field = node.fields[i]
			}
			mergedFields = append(mergedFields, field)
		}
		for ; ci < len(comments); ci++ {
			comments[ci].parent = node
			merged = append(merged, comments[ci])
			mergedFields = append(mergedFields, "")
		}
		node.children = merged
		node.fields = mergedFields
	}
}

type goCSTBuilder struct {
	src         []byte
	pt          pointTable
	toks        []goTok
	pos         int
	noComposite bool
	depth       int
	// unionOperands ends a type literal in an expression before a following
	// `|`, which then is a binary operator, as in go/parser; see
	// parseTypeParamsOrArrayType.
	unionOperands bool

	// closers[i] is the index of the token closing the '[' or '{' at index i
	// (counting only brackets of the same kind), or -1; built on first use.
	closers []int32

	// Memo for looksLikeNamedParamList: every IDENT of one `a, b, c` run has
	// the same answer, so the run is scanned once instead of once per IDENT.
	paramRunFrom, paramRunTo int
	paramRunOK, paramRunSet  bool
}

// maxCSTNestingDepth bounds how deeply the built-in recursive-descent parsers
// nest. Deeper input (megabytes of `((((` or `[[[[`) would otherwise grow the
// goroutine stack without limit and abort the process with a fatal stack
// overflow; past the limit each opening token becomes a flat ERROR leaf, which
// keeps parsing linear and the tree depth bounded.
const maxCSTNestingDepth = 10000

// enter reports whether the parser may descend one more nesting level, and
// records the descent when it may.
func (b *goCSTBuilder) enter() bool {
	if b.depth >= maxCSTNestingDepth {
		return false
	}
	b.depth++
	return true
}

func (b *goCSTBuilder) leave() { b.depth-- }

// tooDeep consumes the current token as an ERROR leaf once the nesting limit
// is reached.
func (b *goCSTBuilder) tooDeep() *cstNode {
	t := b.next()
	return newLeaf(b.pt, "ERROR", true, t.start, t.end)
}

// closerIndex returns the index of the token that closes the '[' or '{' token
// at idx, or -1 when it is unclosed. All pairs are matched in one linear pass
// on first use, so repeated lookahead never rescans the token stream.
func (b *goCSTBuilder) closerIndex(idx int) int {
	if b.closers == nil {
		b.closers = make([]int32, len(b.toks))
		var brackets, braces []int32
		for i, t := range b.toks {
			b.closers[i] = -1
			switch t.tok {
			case token.LBRACK:
				brackets = append(brackets, int32(i))
			case token.RBRACK:
				if n := len(brackets); n > 0 {
					b.closers[brackets[n-1]] = int32(i)
					brackets = brackets[:n-1]
				}
			case token.LBRACE:
				braces = append(braces, int32(i))
			case token.RBRACE:
				if n := len(braces); n > 0 {
					b.closers[braces[n-1]] = int32(i)
					braces = braces[:n-1]
				}
			}
		}
	}
	if idx < 0 || idx >= len(b.closers) {
		return -1
	}
	return int(b.closers[idx])
}

func (b *goCSTBuilder) peek() goTok {
	if b.pos >= len(b.toks) {
		return goTok{tok: token.EOF, start: uint32(len(b.src)), end: uint32(len(b.src))}
	}
	return b.toks[b.pos]
}

func (b *goCSTBuilder) peekAt(off int) goTok {
	idx := b.pos + off
	if idx < 0 || idx >= len(b.toks) {
		return goTok{tok: token.EOF, start: uint32(len(b.src)), end: uint32(len(b.src))}
	}
	return b.toks[idx]
}

func (b *goCSTBuilder) next() goTok {
	t := b.peek()
	if b.pos < len(b.toks) {
		b.pos++
	}
	return t
}

// addSemicolon consumes a ';' token and adds it to node, unless it is an
// automatic semicolon, which has no source text to cover.
func (b *goCSTBuilder) addSemicolon(node *cstNode) {
	if t := b.next(); !t.auto {
		node.addChild("", b.anon(t))
	}
}

func (b *goCSTBuilder) anon(t goTok) *cstNode {
	txt := t.tok.String()
	if t.lit != "" && !t.tok.IsLiteral() {
		txt = t.lit
	}
	return newLeaf(b.pt, txt, false, t.start, t.end)
}

func (b *goCSTBuilder) parseSourceFile() *cstNode {
	root := newNode(b.pt, "source_file", true, 0, uint32(len(b.src)))
	for b.peek().tok != token.EOF {
		before := b.pos
		switch b.peek().tok {
		case token.PACKAGE:
			root.addChild("", b.parsePackageClause())
		case token.IMPORT:
			root.addChild("", b.parseImportDecl())
		case token.FUNC:
			root.addChild("", b.parseFuncOrMethodDecl())
		case token.TYPE:
			root.addChild("", b.parseTypeDecl())
		case token.VAR, token.CONST:
			root.addChild("", b.parseVarOrConstDecl())
		case token.SEMICOLON:
			b.addSemicolon(root)
		default:
			root.addChild("", b.parseStatement())
		}
		if b.pos == before {
			t := b.next()
			root.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	return root
}

func (b *goCSTBuilder) parsePackageClause() *cstNode {
	kw := b.next()
	node := newNode(b.pt, "package_clause", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok == token.IDENT {
		id := b.next()
		node.addChild("", newLeaf(b.pt, "package_identifier", true, id.start, id.end))
	}
	return node
}

func (b *goCSTBuilder) parseImportDecl() *cstNode {
	kw := b.next()
	node := newNode(b.pt, "import_declaration", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok == token.LPAREN {
		lp := b.next()
		list := newNode(b.pt, "import_spec_list", true, lp.start, lp.end)
		list.addChild("", b.anon(lp))
		for b.peek().tok != token.EOF && b.peek().tok != token.RPAREN {
			if b.peek().tok == token.SEMICOLON {
				b.addSemicolon(list)
				continue
			}
			before := b.pos
			list.addChild("", b.parseImportSpec())
			if b.pos == before {
				t := b.next()
				list.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
			}
		}
		if b.peek().tok == token.RPAREN {
			list.addChild("", b.anon(b.next()))
		}
		node.addChild("", list)
		return node
	}
	node.addChild("", b.parseImportSpec())
	return node
}

func (b *goCSTBuilder) parseImportSpec() *cstNode {
	start := b.peek().start
	spec := newNode(b.pt, "import_spec", true, start, start)
	if b.peek().tok == token.IDENT {
		id := b.next()
		spec.addChild("name", newLeaf(b.pt, "package_identifier", true, id.start, id.end))
	} else if b.peek().tok == token.PERIOD {
		dot := b.next()
		spec.addChild("name", newLeaf(b.pt, "dot", true, dot.start, dot.end))
	}
	if b.peek().tok == token.STRING {
		str := b.next()
		spec.addChild("path", b.makeStringNode(str))
	}
	return spec
}

func (b *goCSTBuilder) parseFuncOrMethodDecl() *cstNode {
	kw := b.next()
	if b.peek().tok == token.LPAREN {
		node := newNode(b.pt, "method_declaration", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		node.addChild("receiver", b.parseParameterList())
		if b.peek().tok == token.IDENT {
			id := b.next()
			node.addChild("name", newLeaf(b.pt, "field_identifier", true, id.start, id.end))
		}
		if b.peek().tok == token.LBRACK {
			node.addChild("type_parameters", b.parseBracketedParams())
		}
		if b.peek().tok == token.LPAREN {
			node.addChild("parameters", b.parseParameterList())
		}
		if b.startsFuncResult() {
			node.addChild("result", b.parseFuncResult())
		}
		if b.peek().tok == token.LBRACE {
			node.addChild("body", b.parseBlock())
		}
		return node
	}

	node := newNode(b.pt, "function_declaration", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok == token.IDENT {
		id := b.next()
		node.addChild("name", newLeaf(b.pt, "identifier", true, id.start, id.end))
	}
	if b.peek().tok == token.LBRACK {
		node.addChild("type_parameters", b.parseBracketedParams())
	}
	if b.peek().tok == token.LPAREN {
		node.addChild("parameters", b.parseParameterList())
	}
	if b.startsFuncResult() {
		node.addChild("result", b.parseFuncResult())
	}
	if b.peek().tok == token.LBRACE {
		node.addChild("body", b.parseBlock())
	}
	return node
}

func (b *goCSTBuilder) startsFuncResult() bool {
	switch b.peek().tok {
	case token.LPAREN, token.MUL, token.LBRACK, token.MAP, token.CHAN, token.ARROW, token.STRUCT, token.INTERFACE, token.FUNC, token.IDENT:
		return true
	default:
		return false
	}
}

func (b *goCSTBuilder) parseFuncResult() *cstNode {
	if b.peek().tok == token.LPAREN {
		return b.parseParameterList()
	}
	return b.parseTypeExpr()
}

func (b *goCSTBuilder) parseBracketedParams() *cstNode {
	lb := b.next()
	node := newNode(b.pt, "type_parameter_list", true, lb.start, lb.end)
	node.addChild("", b.anon(lb))
	return b.finishTypeParams(node)
}

// finishTypeParams parses the rest of the type parameter list node, whose '['
// (and possibly first parameter) it already holds, through the closing ']'.
func (b *goCSTBuilder) finishTypeParams(node *cstNode) *cstNode {
	for b.peek().tok != token.EOF && b.peek().tok != token.RBRACK {
		before := b.pos
		if b.peek().tok == token.COMMA {
			node.addChild("", b.anon(b.next()))
			continue
		}
		if b.peek().tok == token.IDENT {
			id := b.next()
			pd := newNode(b.pt, "type_parameter_declaration", true, id.start, id.end)
			pd.addChild("name", newLeaf(b.pt, "identifier", true, id.start, id.end))
			if b.startsTypeExpr() {
				pd.addChild("type", b.parseTypeExpr())
			}
			node.addChild("", pd)
		}
		if b.pos == before {
			t := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	if b.peek().tok == token.RBRACK {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parseParameterList() *cstNode {
	lp := b.next()
	node := newNode(b.pt, "parameter_list", true, lp.start, lp.end)
	node.addChild("", b.anon(lp))
	for b.peek().tok != token.EOF && b.peek().tok != token.RPAREN {
		if b.peek().tok == token.COMMA {
			node.addChild("", b.anon(b.next()))
			continue
		}
		before := b.pos
		node.addChild("", b.parseParameterDecl())
		if b.pos == before {
			t := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	if b.peek().tok == token.RPAREN {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parseParameterDecl() *cstNode {
	start := b.peek().start
	pd := newNode(b.pt, "parameter_declaration", true, start, start)
	// Distinguish `a, b int` or `a int` vs unnamed `int`, `*T`, `pkg.T`, or `Box[T]`.
	if b.peek().tok == token.IDENT {
		nextTok := b.peekAt(1).tok
		if nextTok == token.IDENT || nextTok == token.MUL ||
			(nextTok == token.LBRACK && b.looksLikeNamedParamWithBracket()) ||
			nextTok == token.MAP || nextTok == token.CHAN || nextTok == token.ARROW ||
			nextTok == token.STRUCT || nextTok == token.INTERFACE ||
			nextTok == token.FUNC || nextTok == token.ELLIPSIS {
			id := b.next()
			pd.addChild("name", newLeaf(b.pt, "identifier", true, id.start, id.end))
		} else if nextTok == token.COMMA && b.looksLikeNamedParamList() {
			for b.peek().tok == token.IDENT {
				id := b.next()
				pd.addChild("name", newLeaf(b.pt, "identifier", true, id.start, id.end))
				if b.peek().tok == token.COMMA && b.peekAt(1).tok == token.IDENT {
					pd.addChild("", b.anon(b.next()))
				} else {
					break
				}
			}
		}
	}
	if b.peek().tok == token.ELLIPSIS {
		pd.addChild("", b.anon(b.next()))
	}
	if b.startsTypeExpr() {
		pd.addChild("type", b.parseTypeExpr())
	}
	return pd
}

func (b *goCSTBuilder) looksLikeNamedParamWithBracket() bool {
	if b.peekAt(1).tok != token.LBRACK {
		return false
	}
	closer := b.closerIndex(b.pos + 1)
	if closer < 0 {
		return false
	}
	return isTypeStartToken(b.peekAt(closer + 1 - b.pos).tok)
}

func (b *goCSTBuilder) looksLikeNamedParamList() bool {
	if b.paramRunSet && b.pos >= b.paramRunFrom && b.pos < b.paramRunTo && (b.pos-b.paramRunFrom)%2 == 0 {
		return b.paramRunOK
	}
	off := 0
	ok := false
	for {
		if b.peekAt(off).tok != token.IDENT {
			break
		}
		off++
		if b.peekAt(off).tok == token.COMMA {
			off++
			continue
		}
		switch t := b.peekAt(off).tok; t {
		case token.RPAREN, token.EOF, token.PERIOD:
			// `(a, b)` or `(int, pkg.T)`: a list of types, not names.
			ok = false
		case token.LBRACK:
			// `(a, b [4]int)` names an array type; `(int, List[T])` is an
			// instantiated generic type.
			closer := b.closerIndex(b.pos + off)
			ok = closer >= 0 && isTypeStartToken(b.peekAt(closer+1-b.pos).tok)
		default:
			ok = true
		}
		break
	}
	b.paramRunFrom, b.paramRunTo, b.paramRunOK, b.paramRunSet = b.pos, b.pos+off, ok, true
	return ok
}

func (b *goCSTBuilder) parseTypeDecl() *cstNode {
	kw := b.next()
	node := newNode(b.pt, "type_declaration", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok == token.LPAREN {
		lp := b.next()
		node.addChild("", b.anon(lp))
		for b.peek().tok != token.EOF && b.peek().tok != token.RPAREN {
			if b.peek().tok == token.SEMICOLON {
				b.addSemicolon(node)
				continue
			}
			before := b.pos
			node.addChild("", b.parseTypeSpec())
			if b.pos == before {
				t := b.next()
				node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
			}
		}
		if b.peek().tok == token.RPAREN {
			node.addChild("", b.anon(b.next()))
		}
		return node
	}
	node.addChild("", b.parseTypeSpec())
	return node
}

func (b *goCSTBuilder) parseTypeSpec() *cstNode {
	start := b.peek().start
	spec := newNode(b.pt, "type_spec", true, start, start)
	if b.peek().tok == token.IDENT {
		id := b.next()
		spec.addChild("name", newLeaf(b.pt, "type_identifier", true, id.start, id.end))
	}
	if b.peek().tok == token.LBRACK && b.peekAt(1).tok == token.IDENT {
		switch next := b.peekAt(2).tok; {
		case startsTypeParamConstraint(next):
			spec.addChild("type_parameters", b.parseBracketedParams())
		case next == token.MUL || next == token.LPAREN:
			params, array := b.parseTypeParamsOrArrayType()
			if array != nil {
				spec.addChild("type", array)
				return spec
			}
			spec.addChild("type_parameters", params)
		}
	}
	if b.peek().tok == token.ASSIGN {
		spec.addChild("", b.anon(b.next()))
	}
	if b.startsTypeExpr() {
		spec.addChild("type", b.parseTypeExpr())
	}
	return spec
}

// parseTypeParamsOrArrayType parses the '[' after a type name when it is
// followed by `P *` or `P (`: the brackets hold either a type parameter list
// or an array length, and only the whole first expression tells which.
// `[P *C]T` and `[P (C)]T` are arrays; `[P *C,]`, `[P (C),]`, `[P *struct{}]`
// and `[P *C | ~int]` are type parameter lists. Like go/parser, it parses that
// expression once and splits it into a parameter name and constraint when it
// can (typeParamFromExpr); otherwise the expression is the array length. It
// returns the type parameter list or the array type (with any union that
// follows it), whichever the input is.
func (b *goCSTBuilder) parseTypeParamsOrArrayType() (params, array *cstNode) {
	lb := b.next()
	// Elsewhere a type literal in an expression takes the `| T` terms after
	// it, but here `P *[]int | T` must be (P * []int) | T for the split.
	prevUnion := b.unionOperands
	b.unionOperands = true
	x := b.parseExpr(0)
	b.unionOperands = prevUnion
	name, constraint := b.typeParamFromExpr(x, b.peek().tok == token.COMMA)
	if name == nil || (constraint == nil && b.peek().tok == token.RBRACK) {
		arr := newNode(b.pt, "array_type", true, lb.start, lb.end)
		arr.addChild("", b.anon(lb))
		arr.addChild("length", x)
		return nil, b.parseTypeUnion(b.finishArrayType(arr))
	}
	params = newNode(b.pt, "type_parameter_list", true, lb.start, lb.end)
	params.addChild("", b.anon(lb))
	name.kind = "identifier"
	pd := newNode(b.pt, "type_parameter_declaration", true, name.startByte, name.endByte)
	pd.addChild("name", name)
	pd.addChild("type", constraint)
	params.addChild("", pd)
	return b.finishTypeParams(params), nil
}

// isIdentLeaf reports whether n is the expression node of a bare identifier
// (the predeclared true, false, nil and iota have nodes of their own).
func isIdentLeaf(n *cstNode) bool {
	switch n.kind {
	case "identifier", "true", "false", "nil", "iota":
		return true
	default:
		return false
	}
}

// clearFields drops the field names of n's children, for an expression node
// relabelled as a type node whose children have none.
func clearFields(n *cstNode) {
	for i := range n.fields {
		n.fields[i] = ""
	}
}

// binaryOperands returns the operands and operator text of a binary
// expression node, or ok false for any other node.
func binaryOperands(n *cstNode) (left *cstNode, op string, right *cstNode, ok bool) {
	if n.kind != "binary_expression" || len(n.children) != 3 {
		return nil, "", nil, false
	}
	return n.children[0], n.children[1].kind, n.children[2], true
}

// typeParamFromExpr splits x, the expression after `type T[`, into a type
// parameter name and its constraint the way go/parser's extractName does:
//
//	x            force   name   constraint
//	P            any     P      none
//	P *C         true    P      *C
//	P *C         false   none   (array length P*C)
//	P *[]int     any     P      *[]int
//	P (C)        true    P      (C)
//	P (C)        false   none   (array length P(C))
//	P *C | ~D    any     P      *C | ~D
//	P *C | D     false   none   (array length P*C|D)
//
// The split happens when the constraint can only be a type (isTypeElemExpr
// holds for it or for any term of a union) or when force is set, which the
// caller does when a ',' follows x. On success the constraint's expression
// nodes are relabelled as the type nodes the type parser builds for the same
// text. A nil name means x does not split and is unchanged.
func (b *goCSTBuilder) typeParamFromExpr(x *cstNode, force bool) (name, constraint *cstNode) {
	if isIdentLeaf(x) {
		return x, nil
	}
	// Descend the left spine of a `|` chain without recursion: unions nest
	// as deep as they are long. A union term that can only be a type forces
	// the split of everything to its left.
	var unions []*cstNode
	head := x
	for {
		left, op, right, ok := binaryOperands(head)
		if !ok || op != "|" {
			break
		}
		force = force || b.isTypeElemExpr(right)
		unions = append(unions, head)
		head = left
	}
	switch head.kind {
	case "binary_expression":
		left, op, right, _ := binaryOperands(head)
		if op != "*" || !isIdentLeaf(left) || !(force || b.isTypeElemExpr(right)) {
			return nil, x
		}
		star := head.children[1]
		b.exprAsType(right)
		ptr := newNode(b.pt, "pointer_type", true, star.startByte, star.endByte)
		ptr.addChild("", star)
		ptr.addChild("", right)
		name, constraint = left, ptr
	case "call_expression":
		if len(head.children) != 2 || !isIdentLeaf(head.children[0]) || head.children[1].kind != "argument_list" {
			return nil, x
		}
		args := head.children[1]
		var arg *cstNode
		for _, ch := range args.children {
			if ch.kind == "..." {
				return nil, x
			}
			if ch.named {
				if arg != nil {
					return nil, x
				}
				arg = ch
			}
		}
		if arg == nil || !(force || b.isTypeElemExpr(arg)) {
			return nil, x
		}
		b.exprAsType(arg)
		args.kind = "parenthesized_type"
		clearFields(args)
		name, constraint = head.children[0], args
	default:
		return nil, x
	}
	// Rebuild the unions bottom-up around the split-off constraint.
	for i := len(unions) - 1; i >= 0; i-- {
		u := unions[i]
		b.exprAsType(u.children[2])
		u.kind = "type_union"
		clearFields(u)
		u.children[0] = constraint
		constraint.parent = u
		u.startByte, u.startPoint = constraint.startByte, constraint.startPoint
		constraint = u
	}
	return name, constraint
}

// isTypeElemExpr reports whether the expression n can only be a type element,
// as go/parser's isTypeElem does: a slice, array, struct, function, interface,
// map or channel type, a `~T` term, or a binary or parenthesized expression
// containing one. An expression that could also be a value (`T`, `*T`,
// `pkg.T`, `List[T]`, a call) reports false.
func (b *goCSTBuilder) isTypeElemExpr(n *cstNode) bool {
	stack := []*cstNode{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch n.kind {
		case "slice_type", "array_type", "implicit_length_array_type", "struct_type", "function_type",
			"interface_type", "map_type", "channel_type", "negated_type", "type_union":
			// A type_union in an expression is a type literal followed by `|`.
			return true
		case "func_literal":
			if n.ChildByFieldName("body") == nil {
				return true // `func(...)` without a body is a function type
			}
		case "binary_expression", "parenthesized_expression":
			for _, ch := range n.children {
				if ch.named {
					stack = append(stack, ch)
				}
			}
		case "unary_expression":
			if len(n.children) == 2 {
				switch n.children[0].kind {
				case "~":
					return true
				case "<-":
					// `<-chan T` is a receive-only channel type.
					if n.children[1].kind == "channel_type" {
						return true
					}
				}
			}
		}
	}
	return false
}

// exprAsType relabels the expression n, parsed where a type turned out to be
// expected, with the nodes the type parser builds for the same text:
// identifiers become type_identifier, `pkg.T` a qualified_type, `List[T]` a
// generic_type, `*T` a pointer_type, `~T` a negated_type, `<-chan T` a
// channel_type, `(T)` a parenthesized_type, `A | B` a type_union and a
// body-less func literal a function_type. Expressions that are no type are
// left as they are. The walk keeps its own stack, since operator chains nest
// as deep as they are long.
func (b *goCSTBuilder) exprAsType(n *cstNode) {
	stack := []*cstNode{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !n.named {
			continue
		}
		switch n.kind {
		case "identifier", "true", "false", "nil", "iota":
			n.kind = "type_identifier"
		case "selector_expression":
			b.asTypeNode(n)
		case "index_expression":
			b.asTypeNode(n)
			if n.kind == "generic_type" {
				stack = append(stack, n.children[1].children...)
			}
		case "generic_type":
			if len(n.children) == 2 && n.children[1].kind == "type_arguments" {
				stack = append(stack, n.children[1].children...)
			}
		case "unary_expression":
			if len(n.children) != 2 {
				break
			}
			op, operand := n.children[0], n.children[1]
			switch op.kind {
			case "*":
				n.kind = "pointer_type"
			case "~":
				n.kind = "negated_type"
			case "<-":
				// `<-` applied to `chan T` is the channel type `<-chan T`.
				if operand.kind != "channel_type" || len(operand.children) != 2 || operand.children[0].kind != "chan" {
					continue
				}
				n.kind = "channel_type"
				n.children = append([]*cstNode{op}, operand.children...)
				n.fields = append([]string{""}, operand.fields...)
				for _, ch := range operand.children {
					ch.parent = n
				}
				continue
			default:
				continue
			}
			clearFields(n)
			stack = append(stack, operand)
		case "parenthesized_expression":
			n.kind = "parenthesized_type"
			stack = append(stack, n.children...)
		case "binary_expression":
			if _, op, _, _ := binaryOperands(n); op == "|" {
				n.kind = "type_union"
				clearFields(n)
				stack = append(stack, n.children...)
			}
		case "func_literal":
			if n.ChildByFieldName("body") == nil {
				n.kind = "function_type"
			}
		}
	}
}

func (b *goCSTBuilder) parseVarOrConstDecl() *cstNode {
	kw := b.next()
	declKind := "var_declaration"
	specKind := "var_spec"
	if kw.tok == token.CONST {
		declKind = "const_declaration"
		specKind = "const_spec"
	}
	node := newNode(b.pt, declKind, true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok == token.LPAREN {
		lp := b.next()
		node.addChild("", b.anon(lp))
		for b.peek().tok != token.EOF && b.peek().tok != token.RPAREN {
			if b.peek().tok == token.SEMICOLON {
				b.addSemicolon(node)
				continue
			}
			before := b.pos
			node.addChild("", b.parseValueSpec(specKind))
			if b.pos == before {
				t := b.next()
				node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
			}
		}
		if b.peek().tok == token.RPAREN {
			node.addChild("", b.anon(b.next()))
		}
		return node
	}
	node.addChild("", b.parseValueSpec(specKind))
	return node
}

func (b *goCSTBuilder) parseValueSpec(kind string) *cstNode {
	start := b.peek().start
	spec := newNode(b.pt, kind, true, start, start)
	for b.peek().tok == token.IDENT {
		id := b.next()
		spec.addChild("name", newLeaf(b.pt, "identifier", true, id.start, id.end))
		if b.peek().tok == token.COMMA {
			spec.addChild("", b.anon(b.next()))
		} else {
			break
		}
	}
	if b.peek().tok != token.ASSIGN && b.peek().tok != token.SEMICOLON && b.peek().tok != token.EOF && b.startsTypeExpr() {
		spec.addChild("type", b.parseTypeExpr())
	}
	if b.peek().tok == token.ASSIGN {
		spec.addChild("", b.anon(b.next()))
		// Only parse a value that is there: with it missing (`x =` while
		// typing) the next token is the ')' closing a var block, the '}'
		// closing a function body or a ';', and parsing it as an expression
		// would turn it into an ERROR and leave the block open to swallow the
		// declarations after it.
		for b.startsExpr() {
			spec.addChild("value", b.parseExpr(0))
			if b.peek().tok == token.COMMA {
				spec.addChild("", b.anon(b.next()))
			} else {
				break
			}
		}
	}
	return spec
}

// startsTypeParamConstraint reports whether t, following `[Name` in a type
// declaration, makes the brackets a type parameter list (`[T any]`,
// `[K comparable, V any]`, `[S ~[]E]`). Any other token but '*' and '('
// makes them an array length (`[N]T`, `[pkg.Size]T`, `[N + 8]T`); after those
// two only the whole expression decides (parseTypeParamsOrArrayType).
func startsTypeParamConstraint(t token.Token) bool {
	switch t {
	case token.IDENT, token.COMMA, token.LBRACK, token.INTERFACE, token.TILDE,
		token.FUNC, token.CHAN, token.MAP, token.STRUCT, token.ARROW:
		return true
	default:
		return false
	}
}

func isTypeStartToken(t token.Token) bool {
	switch t {
	case token.IDENT, token.MUL, token.LBRACK, token.MAP, token.CHAN, token.ARROW, token.STRUCT, token.INTERFACE, token.FUNC, token.LPAREN, token.TILDE:
		return true
	default:
		return false
	}
}

func (b *goCSTBuilder) startsTypeExpr() bool {
	return isTypeStartToken(b.peek().tok)
}

func (b *goCSTBuilder) parseTypeExpr() *cstNode {
	return b.parseTypeUnion(b.parsePrimaryTypeExpr())
}

// parseTypeUnion parses the `| T` terms, if any, that follow the type left.
func (b *goCSTBuilder) parseTypeUnion(left *cstNode) *cstNode {
	for b.peek().tok == token.OR {
		op := b.next()
		union := newNode(b.pt, "type_union", true, left.startByte, op.end)
		union.addChild("", left)
		union.addChild("", b.anon(op))
		if b.startsTypeExpr() {
			union.addChild("", b.parsePrimaryTypeExpr())
		}
		left = union
	}
	return left
}

func (b *goCSTBuilder) parsePrimaryTypeExpr() *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	t := b.peek()
	switch t.tok {
	case token.TILDE:
		op := b.next()
		node := newNode(b.pt, "negated_type", true, op.start, op.end)
		node.addChild("", b.anon(op))
		if b.startsTypeExpr() {
			node.addChild("", b.parsePrimaryTypeExpr())
		}
		return node
	case token.MUL:
		op := b.next()
		node := newNode(b.pt, "pointer_type", true, op.start, op.end)
		node.addChild("", b.anon(op))
		if b.startsTypeExpr() {
			node.addChild("", b.parsePrimaryTypeExpr())
		}
		return node
	case token.LBRACK:
		lb := b.next()
		if b.peek().tok == token.RBRACK {
			rb := b.next()
			node := newNode(b.pt, "slice_type", true, lb.start, rb.end)
			node.addChild("", b.anon(lb))
			node.addChild("", b.anon(rb))
			if b.startsTypeExpr() {
				node.addChild("element", b.parsePrimaryTypeExpr())
			}
			return node
		}
		node := newNode(b.pt, "array_type", true, lb.start, lb.end)
		node.addChild("", b.anon(lb))
		if b.peek().tok == token.ELLIPSIS {
			// [...]T: array whose length comes from its composite literal.
			node.kind = "implicit_length_array_type"
			node.addChild("", b.anon(b.next()))
		} else if b.peek().tok != token.RBRACK {
			node.addChild("length", b.parseExpr(0))
		}
		return b.finishArrayType(node)
	case token.MAP:
		kw := b.next()
		node := newNode(b.pt, "map_type", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		if b.peek().tok == token.LBRACK {
			node.addChild("", b.anon(b.next()))
			if b.startsTypeExpr() {
				node.addChild("key", b.parseTypeExpr())
			}
			if b.peek().tok == token.RBRACK {
				node.addChild("", b.anon(b.next()))
			}
		}
		if b.startsTypeExpr() {
			node.addChild("value", b.parsePrimaryTypeExpr())
		}
		return node
	case token.CHAN, token.ARROW:
		first := b.next()
		node := newNode(b.pt, "channel_type", true, first.start, first.end)
		node.addChild("", b.anon(first))
		if first.tok == token.ARROW && b.peek().tok == token.CHAN {
			node.addChild("", b.anon(b.next()))
		} else if first.tok == token.CHAN && b.peek().tok == token.ARROW {
			node.addChild("", b.anon(b.next()))
		}
		if b.startsTypeExpr() {
			node.addChild("value", b.parsePrimaryTypeExpr())
		}
		return node
	case token.STRUCT:
		return b.parseStructType()
	case token.INTERFACE:
		return b.parseInterfaceType()
	case token.FUNC:
		kw := b.next()
		node := newNode(b.pt, "function_type", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		if b.peek().tok == token.LPAREN {
			node.addChild("parameters", b.parseParameterList())
		}
		if b.startsFuncResult() {
			node.addChild("result", b.parseFuncResult())
		}
		return node
	case token.LPAREN:
		lp := b.next()
		node := newNode(b.pt, "parenthesized_type", true, lp.start, lp.end)
		node.addChild("", b.anon(lp))
		if b.startsTypeExpr() {
			node.addChild("", b.parseTypeExpr())
		}
		if b.peek().tok == token.RPAREN {
			node.addChild("", b.anon(b.next()))
		}
		return node
	case token.IDENT:
		id := b.next()
		var base *cstNode
		if b.peek().tok == token.PERIOD && b.peekAt(1).tok == token.IDENT {
			dot := b.next()
			name := b.next()
			qt := newNode(b.pt, "qualified_type", true, id.start, name.end)
			qt.addChild("package", newLeaf(b.pt, "package_identifier", true, id.start, id.end))
			qt.addChild("", b.anon(dot))
			qt.addChild("name", newLeaf(b.pt, "type_identifier", true, name.start, name.end))
			base = qt
		} else {
			base = newLeaf(b.pt, "type_identifier", true, id.start, id.end)
		}
		if b.peek().tok == token.LBRACK {
			typeArgs := b.parseTypeArguments()
			gt := newNode(b.pt, "generic_type", true, base.startByte, typeArgs.endByte)
			gt.addChild("type", base)
			gt.addChild("type_arguments", typeArgs)
			return gt
		}
		return base
	default:
		tok := b.next()
		return newLeaf(b.pt, "ERROR", true, tok.start, tok.end)
	}
}

// finishArrayType adds the closing ']' and the element type to the array type
// node, which already holds its '[' and length.
func (b *goCSTBuilder) finishArrayType(node *cstNode) *cstNode {
	if b.peek().tok == token.RBRACK {
		node.addChild("", b.anon(b.next()))
	}
	if b.startsTypeExpr() {
		node.addChild("element", b.parsePrimaryTypeExpr())
	}
	return node
}

func (b *goCSTBuilder) parseTypeArguments() *cstNode {
	lb := b.next()
	node := newNode(b.pt, "type_arguments", true, lb.start, lb.end)
	node.addChild("", b.anon(lb))
	for b.peek().tok != token.EOF && b.peek().tok != token.RBRACK {
		if b.peek().tok == token.COMMA {
			node.addChild("", b.anon(b.next()))
			continue
		}
		before := b.pos
		if b.startsTypeExpr() {
			node.addChild("", b.parseTypeExpr())
		}
		if b.pos == before {
			tok := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, tok.start, tok.end))
		}
	}
	if b.peek().tok == token.RBRACK {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parseStructType() *cstNode {
	kw := b.next()
	node := newNode(b.pt, "struct_type", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok != token.LBRACE {
		return node
	}
	lb := b.next()
	list := newNode(b.pt, "field_declaration_list", true, lb.start, lb.end)
	list.addChild("", b.anon(lb))
	for b.peek().tok != token.EOF && b.peek().tok != token.RBRACE {
		if b.peek().tok == token.SEMICOLON {
			b.addSemicolon(list)
			continue
		}
		before := b.pos
		fd := newNode(b.pt, "field_declaration", true, b.peek().start, b.peek().start)
		if next := b.peekAt(1).tok; b.peek().tok == token.IDENT && next != token.PERIOD && next != token.STRING && next != token.SEMICOLON && next != token.RBRACE &&
			(next != token.LBRACK || b.looksLikeNamedParamWithBracket()) {
			for b.peek().tok == token.IDENT {
				id := b.next()
				fd.addChild("name", newLeaf(b.pt, "field_identifier", true, id.start, id.end))
				if b.peek().tok == token.COMMA {
					fd.addChild("", b.anon(b.next()))
				} else {
					break
				}
			}
		}
		if b.startsTypeExpr() {
			fd.addChild("type", b.parseTypeExpr())
		}
		if b.peek().tok == token.STRING {
			fd.addChild("tag", b.makeStringNode(b.next()))
		}
		if b.pos == before {
			t := b.next()
			list.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
			continue
		}
		list.addChild("", fd)
	}
	if b.peek().tok == token.RBRACE {
		list.addChild("", b.anon(b.next()))
	}
	node.addChild("", list)
	return node
}

func (b *goCSTBuilder) parseInterfaceType() *cstNode {
	kw := b.next()
	node := newNode(b.pt, "interface_type", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok != token.LBRACE {
		return node
	}
	node.addChild("", b.anon(b.next())) // '{'
	for b.peek().tok != token.EOF && b.peek().tok != token.RBRACE {
		if b.peek().tok == token.SEMICOLON {
			b.addSemicolon(node)
			continue
		}
		before := b.pos
		if b.peek().tok == token.IDENT && b.peekAt(1).tok == token.LPAREN {
			id := b.next()
			ms := newNode(b.pt, "method_spec", true, id.start, id.end)
			ms.addChild("name", newLeaf(b.pt, "field_identifier", true, id.start, id.end))
			ms.addChild("parameters", b.parseParameterList())
			if b.startsFuncResult() {
				ms.addChild("result", b.parseFuncResult())
			}
			node.addChild("", ms)
		} else if b.startsTypeExpr() {
			node.addChild("", b.parseTypeExpr())
		}
		if b.pos == before {
			t := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	if b.peek().tok == token.RBRACE {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parseBlock() *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	lb := b.next()
	node := newNode(b.pt, "block", true, lb.start, lb.end)
	node.addChild("", b.anon(lb))
	for b.peek().tok != token.EOF && b.peek().tok != token.RBRACE {
		if b.peek().tok == token.SEMICOLON {
			b.addSemicolon(node)
			continue
		}
		before := b.pos
		node.addChild("", b.parseStatement())
		if b.pos == before {
			t := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	if b.peek().tok == token.RBRACE {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parseStatement() *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	switch b.peek().tok {
	case token.LBRACE:
		return b.parseBlock()
	case token.VAR, token.CONST:
		return b.parseVarOrConstDecl()
	case token.TYPE:
		return b.parseTypeDecl()
	case token.RETURN:
		kw := b.next()
		node := newNode(b.pt, "return_statement", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		for b.peek().tok != token.EOF && b.peek().tok != token.RBRACE && b.peek().tok != token.SEMICOLON && b.startsExpr() {
			node.addChild("", b.parseExpr(0))
			if b.peek().tok == token.COMMA {
				node.addChild("", b.anon(b.next()))
			} else {
				break
			}
		}
		return node
	case token.DEFER, token.GO:
		kw := b.next()
		kind := "defer_statement"
		if kw.tok == token.GO {
			kind = "go_statement"
		}
		node := newNode(b.pt, kind, true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		if b.startsExpr() {
			node.addChild("", b.parseExpr(0))
		}
		return node
	case token.BREAK, token.CONTINUE, token.GOTO, token.FALLTHROUGH:
		kw := b.next()
		node := newNode(b.pt, "branch_statement", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		if kw.tok != token.FALLTHROUGH && b.peek().tok == token.IDENT {
			id := b.next()
			node.addChild("", newLeaf(b.pt, "label_name", true, id.start, id.end))
		}
		return node
	case token.IF:
		return b.parseIfStatement()
	case token.FOR:
		return b.parseForStatement()
	case token.SWITCH, token.SELECT:
		return b.parseSwitchOrSelectStatement()
	case token.CASE, token.DEFAULT:
		kw := b.next()
		node := newNode(b.pt, "case_clause", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		if kw.tok == token.CASE && b.peek().tok != token.EOF && b.peek().tok != token.COLON && b.startsExpr() {
			lhs := b.parseExprList()
			for _, l := range lhs {
				node.addChild("", l)
			}
			switch b.peek().tok {
			case token.DEFINE, token.ASSIGN:
				node.addChild("", b.anon(b.next()))
				for _, r := range b.parseExprList() {
					node.addChild("", r)
				}
			case token.ARROW:
				if len(lhs) == 1 {
					node.addChild("", b.anon(b.next()))
					if b.startsExpr() {
						node.addChild("", b.parseExpr(0))
					}
				}
			}
		}
		if b.peek().tok == token.COLON {
			node.addChild("", b.anon(b.next()))
		}
		return node
	default:
		if b.peek().tok == token.IDENT && b.peekAt(1).tok == token.COLON {
			id := b.next()
			colon := b.next()
			lbl := newNode(b.pt, "labeled_statement", true, id.start, colon.end)
			lbl.addChild("label", newLeaf(b.pt, "label_name", true, id.start, id.end))
			lbl.addChild("", b.anon(colon))
			if next := b.peek().tok; next != token.RBRACE && next != token.EOF && next != token.CASE && next != token.DEFAULT && next != token.SEMICOLON {
				lbl.addChild("", b.parseStatement())
			}
			return lbl
		}
		return b.parseSimpleStmt()
	}
}

func (b *goCSTBuilder) parseIfStatement() *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	kw := b.next()
	node := newNode(b.pt, "if_statement", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if b.peek().tok != token.LBRACE && b.startsExpr() {
		prevNoComp := b.noComposite
		b.noComposite = true
		first := b.parseSimpleStmt()
		if b.peek().tok == token.SEMICOLON && !b.peek().auto {
			node.addChild("initializer", first)
			node.addChild("", b.anon(b.next()))
			if b.peek().tok != token.LBRACE && b.startsExpr() {
				node.addChild("condition", b.parseExpr(0))
			}
		} else {
			node.addChild("condition", first)
		}
		b.noComposite = prevNoComp
	}
	if b.peek().tok == token.LBRACE {
		node.addChild("consequence", b.parseBlock())
	}
	if b.peek().tok == token.ELSE {
		node.addChild("", b.anon(b.next()))
		if b.peek().tok == token.IF {
			node.addChild("alternative", b.parseIfStatement())
		} else if b.peek().tok == token.LBRACE {
			node.addChild("alternative", b.parseBlock())
		}
	}
	return node
}

func (b *goCSTBuilder) parseForStatement() *cstNode {
	kw := b.next()
	node := newNode(b.pt, "for_statement", true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	prevNoComp := b.noComposite
	b.noComposite = true
	if b.peek().tok == token.RANGE {
		node.addChild("", b.anon(b.next()))
		if b.startsExpr() {
			node.addChild("right", b.parseExpr(0))
		}
	} else if b.peek().tok != token.LBRACE {
		for b.peek().tok != token.EOF && b.peek().tok != token.LBRACE {
			if b.peek().tok == token.SEMICOLON {
				if b.peek().auto {
					break // a line end before '{': incomplete header
				}
				node.addChild("", b.anon(b.next()))
				continue
			}
			if b.peek().tok == token.RANGE {
				node.addChild("", b.anon(b.next()))
				if b.startsExpr() {
					node.addChild("", b.parseExpr(0))
				}
				continue
			}
			before := b.pos
			if b.startsExpr() {
				node.addChild("", b.parseSimpleStmt())
			}
			if b.pos == before {
				break
			}
		}
	}
	b.noComposite = prevNoComp
	if b.peek().tok == token.LBRACE {
		node.addChild("body", b.parseBlock())
	}
	return node
}

func (b *goCSTBuilder) parseSwitchOrSelectStatement() *cstNode {
	kw := b.next()
	kind := "expression_switch_statement"
	if kw.tok == token.SELECT {
		kind = "select_statement"
	}
	node := newNode(b.pt, kind, true, kw.start, kw.end)
	node.addChild("", b.anon(kw))
	if kw.tok == token.SWITCH {
		prevNoComp := b.noComposite
		b.noComposite = true
		for b.peek().tok != token.EOF && b.peek().tok != token.LBRACE {
			if b.peek().tok == token.SEMICOLON {
				if b.peek().auto {
					break // a line end before '{': incomplete header
				}
				node.addChild("", b.anon(b.next()))
				continue
			}
			before := b.pos
			if b.startsExpr() {
				node.addChild("", b.parseSimpleStmt())
			}
			if b.pos == before {
				break
			}
		}
		b.noComposite = prevNoComp
	}
	if b.peek().tok == token.LBRACE {
		node.addChild("", b.parseBlock())
	}
	return node
}

func (b *goCSTBuilder) parseSimpleStmt() *cstNode {
	if !b.startsExpr() {
		t := b.next()
		return newLeaf(b.pt, "ERROR", true, t.start, t.end)
	}

	lhs := b.parseExprList()
	switch b.peek().tok {
	case token.DEFINE:
		op := b.next()
		if b.peek().tok == token.RANGE {
			return b.parseRangeClause(lhs, op)
		}
		node := newNode(b.pt, "short_var_declaration", true, lhs[0].startByte, op.end)
		addListChildren(node, "left", lhs)
		node.addChild("", b.anon(op))
		addListChildren(node, "right", b.parseExprList())
		return node
	case token.ASSIGN, token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN,
		token.REM_ASSIGN, token.AND_ASSIGN, token.OR_ASSIGN, token.XOR_ASSIGN,
		token.SHL_ASSIGN, token.SHR_ASSIGN, token.AND_NOT_ASSIGN:
		op := b.next()
		if op.tok == token.ASSIGN && b.peek().tok == token.RANGE {
			return b.parseRangeClause(lhs, op)
		}
		node := newNode(b.pt, "assignment_statement", true, lhs[0].startByte, op.end)
		addListChildren(node, "left", lhs)
		node.addChild("operator", b.anon(op))
		addListChildren(node, "right", b.parseExprList())
		return node
	case token.INC, token.DEC:
		op := b.next()
		node := newNode(b.pt, "inc_statement", true, lhs[0].startByte, op.end)
		for _, l := range lhs {
			node.addChild("", l)
		}
		node.addChild("", b.anon(op))
		return node
	case token.ARROW:
		if len(lhs) == 1 {
			op := b.next()
			node := newNode(b.pt, "send_statement", true, lhs[0].startByte, op.end)
			node.addChild("channel", lhs[0])
			node.addChild("", b.anon(op))
			if b.startsExpr() {
				node.addChild("value", b.parseExpr(0))
			}
			return node
		}
	}
	if len(lhs) == 1 {
		return lhs[0]
	}
	exprList := newNode(b.pt, "expression_list", true, lhs[0].startByte, lhs[len(lhs)-1].endByte)
	for _, e := range lhs {
		exprList.addChild("", e)
	}
	return exprList
}

func (b *goCSTBuilder) parseRangeClause(lhs []*cstNode, op goTok) *cstNode {
	node := newNode(b.pt, "range_clause", true, lhs[0].startByte, op.end)
	if len(lhs) == 1 {
		node.addChild("left", lhs[0])
	} else {
		exprList := newNode(b.pt, "expression_list", true, lhs[0].startByte, lhs[len(lhs)-1].endByte)
		for _, l := range lhs {
			exprList.addChild("", l)
		}
		node.addChild("left", exprList)
	}
	node.addChild("", b.anon(op))
	if b.peek().tok == token.RANGE {
		node.addChild("", b.anon(b.next()))
	}
	if b.startsExpr() {
		node.addChild("right", b.parseExpr(0))
	}
	return node
}

// parseExprList parses a comma-separated expression list and returns the
// expressions interleaved with their anonymous ',' separator nodes.
func (b *goCSTBuilder) parseExprList() []*cstNode {
	var out []*cstNode
	for b.startsExpr() {
		out = append(out, b.parseExpr(0))
		if b.peek().tok == token.COMMA && isExprStart(b.peekAt(1).tok) {
			out = append(out, b.anon(b.next()))
			continue
		}
		break
	}
	if len(out) == 0 {
		t := b.next()
		out = append(out, newLeaf(b.pt, "ERROR", true, t.start, t.end))
	}
	return out
}

// addListChildren appends the items of an expression list to node, giving the
// expressions field and the ',' separators no field.
func addListChildren(node *cstNode, field string, items []*cstNode) {
	for _, it := range items {
		if it.named {
			node.addChild(field, it)
		} else {
			node.addChild("", it)
		}
	}
}

func (b *goCSTBuilder) startsExpr() bool {
	return isExprStart(b.peek().tok)
}

func isExprStart(t token.Token) bool {
	switch t {
	case token.IDENT, token.INT, token.FLOAT, token.IMAG, token.CHAR, token.STRING,
		token.LPAREN, token.LBRACK, token.FUNC, token.STRUCT, token.INTERFACE, token.MAP, token.CHAN,
		token.ADD, token.SUB, token.NOT, token.XOR, token.MUL, token.AND, token.ARROW, token.TILDE:
		return true
	default:
		return false
	}
}

func goPrec(t token.Token) int {
	switch t {
	case token.LOR:
		return 1
	case token.LAND:
		return 2
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return 3
	case token.ADD, token.SUB, token.OR, token.XOR:
		return 4
	case token.MUL, token.QUO, token.REM, token.SHL, token.SHR, token.AND, token.AND_NOT:
		return 5
	default:
		return 0
	}
}

func (b *goCSTBuilder) parseExpr(minPrec int) *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	left := b.parseUnaryExpr()
	for {
		prec := goPrec(b.peek().tok)
		if prec == 0 || prec < minPrec {
			break
		}
		op := b.next()
		right := b.parseExpr(prec + 1)
		bin := newNode(b.pt, "binary_expression", true, left.startByte, right.endByte)
		bin.addChild("left", left)
		bin.addChild("operator", b.anon(op))
		bin.addChild("right", right)
		left = bin
	}
	return left
}

// parseUnaryExpr parses a unary expression. `~x` is one too, as in go/parser:
// the tilde is only meaningful in a constraint, but the grammar accepts it
// wherever a unary operator may stand and leaves the rejection to the type
// checker.
func (b *goCSTBuilder) parseUnaryExpr() *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	switch b.peek().tok {
	case token.ADD, token.SUB, token.NOT, token.XOR, token.MUL, token.AND, token.ARROW, token.TILDE:
		op := b.next()
		operand := b.parseUnaryExpr()
		node := newNode(b.pt, "unary_expression", true, op.start, operand.endByte)
		node.addChild("operator", b.anon(op))
		node.addChild("operand", operand)
		return node
	}
	return b.parsePostfixExpr()
}

func (b *goCSTBuilder) parsePostfixExpr() *cstNode {
	expr := b.parsePrimaryExpr()
	for {
		switch b.peek().tok {
		case token.PERIOD:
			dot := b.next()
			if b.peek().tok == token.LPAREN {
				lp := b.next()
				ta := newNode(b.pt, "type_assertion_expression", true, expr.startByte, lp.end)
				ta.addChild("operand", expr)
				ta.addChild("", b.anon(dot))
				ta.addChild("", b.anon(lp))
				if b.peek().tok == token.TYPE {
					ta.addChild("", b.anon(b.next()))
				} else if b.startsTypeExpr() {
					ta.addChild("type", b.parseTypeExpr())
				}
				if b.peek().tok == token.RPAREN {
					ta.addChild("", b.anon(b.next()))
				}
				expr = ta
			} else if b.peek().tok == token.IDENT {
				fld := b.next()
				sel := newNode(b.pt, "selector_expression", true, expr.startByte, fld.end)
				sel.addChild("operand", expr)
				sel.addChild("", b.anon(dot))
				sel.addChild("field", newLeaf(b.pt, "field_identifier", true, fld.start, fld.end))
				expr = sel
			} else {
				// Incomplete selector such as `fmt.` while typing: keep the dot.
				sel := newNode(b.pt, "selector_expression", true, expr.startByte, dot.end)
				sel.addChild("operand", expr)
				sel.addChild("", b.anon(dot))
				return sel
			}
		case token.LPAREN:
			args := b.parseArgumentList()
			call := newNode(b.pt, "call_expression", true, expr.startByte, args.endByte)
			call.addChild("function", expr)
			call.addChild("arguments", args)
			expr = call
		case token.LBRACK:
			// Composite literals inside brackets need no parentheses even in
			// an if/for/switch header.
			prevNoComp := b.noComposite
			b.noComposite = false
			lb := b.next()
			idxNode := newNode(b.pt, "index_expression", true, expr.startByte, lb.end)
			idxNode.addChild("operand", expr)
			idxNode.addChild("", b.anon(lb))
			hasColon := false
			for b.peek().tok != token.EOF && b.peek().tok != token.RBRACK {
				if b.peek().tok == token.COLON {
					hasColon = true
					idxNode.addChild("", b.anon(b.next()))
					continue
				}
				if b.peek().tok == token.COMMA {
					idxNode.addChild("", b.anon(b.next()))
					continue
				}
				before := b.pos
				if b.startsExpr() {
					idxNode.addChild("index", b.parseExpr(0))
				}
				if b.pos == before {
					break
				}
			}
			if b.peek().tok == token.RBRACK {
				idxNode.addChild("", b.anon(b.next()))
			}
			if hasColon {
				idxNode.kind = "slice_expression"
			}
			b.noComposite = prevNoComp
			expr = idxNode
		case token.LBRACE:
			// A '{' after a slice, array, map or struct type always opens a
			// literal; only a bare type name in an if/for/switch header is
			// ambiguous with the statement's block (Go spec, Composite literals).
			if (!b.noComposite || isCompoundTypeExpr(expr)) && canStartCompositeBody(expr) {
				b.asTypeNode(expr)
				body := b.parseLiteralValue()
				comp := newNode(b.pt, "composite_literal", true, expr.startByte, body.endByte)
				comp.addChild("type", expr)
				comp.addChild("body", body)
				expr = comp
				continue
			}
			return expr
		default:
			return expr
		}
	}
}

func isCompoundTypeExpr(expr *cstNode) bool {
	if expr == nil {
		return false
	}
	switch expr.kind {
	case "slice_type", "array_type", "implicit_length_array_type", "map_type", "struct_type":
		return true
	default:
		return false
	}
}

// asTypeNode relabels an expression that names a composite literal's type with
// the type nodes of the Go grammar: `T` becomes a type_identifier, `pkg.T` a
// qualified_type and `List[K, V]` a generic_type, so highlight queries see the
// same nodes as for any other type.
func (b *goCSTBuilder) asTypeNode(expr *cstNode) {
	switch expr.kind {
	case "identifier":
		expr.kind = "type_identifier"
	case "selector_expression":
		if len(expr.children) == 3 && expr.children[0].kind == "identifier" && expr.children[2].kind == "field_identifier" {
			expr.kind = "qualified_type"
			expr.children[0].kind = "package_identifier"
			expr.fields[0] = "package"
			expr.children[2].kind = "type_identifier"
			expr.fields[2] = "name"
		}
	case "index_expression":
		if len(expr.children) < 2 || (expr.children[0].kind != "identifier" && expr.children[0].kind != "selector_expression") {
			return
		}
		operand := expr.children[0]
		b.asTypeNode(operand)
		rest := expr.children[1:]
		args := newNode(b.pt, "type_arguments", true, rest[0].startByte, rest[len(rest)-1].endByte)
		for _, ch := range rest {
			b.asTypeNode(ch)
			args.addChild("", ch)
		}
		expr.kind = "generic_type"
		expr.children = []*cstNode{operand, args}
		expr.fields = []string{"type", "type_arguments"}
		args.parent = expr
	}
}

func canStartCompositeBody(expr *cstNode) bool {
	if expr == nil {
		return false
	}
	switch expr.kind {
	case "identifier", "type_identifier", "selector_expression", "qualified_type",
		"slice_type", "array_type", "implicit_length_array_type", "map_type", "struct_type",
		"generic_type", "index_expression":
		return true
	default:
		return false
	}
}

func (b *goCSTBuilder) parseArgumentList() *cstNode {
	prevNoComp := b.noComposite
	b.noComposite = false
	defer func() { b.noComposite = prevNoComp }()

	lp := b.next()
	node := newNode(b.pt, "argument_list", true, lp.start, lp.end)
	node.addChild("", b.anon(lp))
	for b.peek().tok != token.EOF && b.peek().tok != token.RPAREN {
		if b.peek().tok == token.COMMA {
			node.addChild("", b.anon(b.next()))
			continue
		}
		if b.peek().tok == token.ELLIPSIS {
			node.addChild("", b.anon(b.next()))
			continue
		}
		before := b.pos
		if b.startsExpr() {
			node.addChild("", b.parseExpr(0))
		}
		if b.pos == before {
			t := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	if b.peek().tok == token.RPAREN {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parseLiteralValue() *cstNode {
	if !b.enter() {
		return b.tooDeep()
	}
	defer b.leave()
	// Elements inside braces may be composite literals even in a header.
	prevNoComp := b.noComposite
	b.noComposite = false
	defer func() { b.noComposite = prevNoComp }()
	lb := b.next()
	node := newNode(b.pt, "literal_value", true, lb.start, lb.end)
	node.addChild("", b.anon(lb))
	for b.peek().tok != token.EOF && b.peek().tok != token.RBRACE {
		if b.peek().tok == token.COMMA {
			node.addChild("", b.anon(b.next()))
			continue
		}
		if b.peek().tok == token.COLON {
			node.addChild("", b.anon(b.next()))
			continue
		}
		before := b.pos
		if b.peek().tok == token.LBRACE {
			node.addChild("", b.parseLiteralValue())
		} else if b.startsExpr() {
			val := b.parseExpr(0)
			if b.peek().tok == token.COLON {
				colon := b.next()
				ke := newNode(b.pt, "keyed_element", true, val.startByte, colon.end)
				ke.addChild("", val)
				ke.addChild("", b.anon(colon))
				if b.peek().tok == token.LBRACE {
					ke.addChild("", b.parseLiteralValue())
				} else if b.startsExpr() {
					ke.addChild("", b.parseExpr(0))
				}
				node.addChild("", ke)
			} else {
				node.addChild("", val)
			}
		}
		if b.pos == before {
			t := b.next()
			node.addChild("", newLeaf(b.pt, "ERROR", true, t.start, t.end))
		}
	}
	if b.peek().tok == token.RBRACE {
		node.addChild("", b.anon(b.next()))
	}
	return node
}

func (b *goCSTBuilder) parsePrimaryExpr() *cstNode {
	t := b.peek()
	switch t.tok {
	case token.IDENT:
		b.next()
		switch t.lit {
		case "true", "false", "nil", "iota":
			return newLeaf(b.pt, t.lit, true, t.start, t.end)
		default:
			return newLeaf(b.pt, "identifier", true, t.start, t.end)
		}
	case token.INT:
		b.next()
		return newLeaf(b.pt, "int_literal", true, t.start, t.end)
	case token.FLOAT:
		b.next()
		return newLeaf(b.pt, "float_literal", true, t.start, t.end)
	case token.IMAG:
		b.next()
		return newLeaf(b.pt, "imaginary_literal", true, t.start, t.end)
	case token.CHAR:
		b.next()
		node := newLeaf(b.pt, "rune_literal", true, t.start, t.end)
		attachStringEscapes(node, b.src, b.pt, 1, true)
		return node
	case token.STRING:
		b.next()
		return b.makeStringNode(t)
	case token.LPAREN:
		prevNoComp := b.noComposite
		b.noComposite = false
		lp := b.next()
		node := newNode(b.pt, "parenthesized_expression", true, lp.start, lp.end)
		node.addChild("", b.anon(lp))
		if b.startsExpr() {
			node.addChild("", b.parseExpr(0))
		}
		if b.peek().tok == token.RPAREN {
			node.addChild("", b.anon(b.next()))
		}
		b.noComposite = prevNoComp
		return node
	case token.FUNC:
		prevNoComp := b.noComposite
		b.noComposite = false
		kw := b.next()
		node := newNode(b.pt, "func_literal", true, kw.start, kw.end)
		node.addChild("", b.anon(kw))
		if b.peek().tok == token.LPAREN {
			node.addChild("parameters", b.parseParameterList())
		}
		if b.startsFuncResult() {
			node.addChild("result", b.parseFuncResult())
		}
		if b.peek().tok == token.LBRACE {
			node.addChild("body", b.parseBlock())
		}
		b.noComposite = prevNoComp
		return node
	case token.LBRACK, token.MAP, token.STRUCT, token.INTERFACE, token.CHAN:
		if b.unionOperands {
			return b.parsePrimaryTypeExpr()
		}
		return b.parseTypeExpr()
	default:
		tok := b.next()
		return newLeaf(b.pt, "ERROR", true, tok.start, tok.end)
	}
}

func (b *goCSTBuilder) makeStringNode(t goTok) *cstNode {
	if t.start < uint32(len(b.src)) && b.src[t.start] == '`' {
		return newLeaf(b.pt, "raw_string_literal", true, t.start, t.end)
	}
	node := newLeaf(b.pt, "interpreted_string_literal", true, t.start, t.end)
	attachStringEscapes(node, b.src, b.pt, 1, true)
	return node
}

// --- 2. Built-in JSON CST Parser & Query ---

var jsonLanguage = &Language{
	Name:         "JSON",
	NewParser:    func() Parser { return jsonParser{} },
	DefaultQuery: jsonDefaultQuery,
}

const jsonDefaultQuery = `
(string) @string
(escape_sequence) @constant
(pair key: (string) @property)
(number) @number
[(true) (false) (null)] @constant.builtin
(comment) @comment
(ERROR) @error
["{" "}" "[" "]" ":" ","] @punctuation
`

type jsonParser struct{}

// Parse parses JSON/JSONC source bytes into a Tree-sitter-compatible CST.
func (jsonParser) Parse(src []byte, _ SyntaxTree) (SyntaxTree, error) {
	p := &jsonCSTBuilder{src: src, pt: newPointTable(src)}
	root := p.parseDocument()
	return &cstTree{root: root}, nil
}

// ignoresOldTree marks the built-in JSON parser as always parsing from scratch.
func (jsonParser) ignoresOldTree() {}

type jsonCSTBuilder struct {
	src   []byte
	pt    pointTable
	pos   int
	depth int
}

func (j *jsonCSTBuilder) skipWSAndComments(parent *cstNode) {
	n := len(j.src)
	for j.pos < n {
		c := j.src[j.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			j.pos++
			continue
		}
		if c == '/' && j.pos+1 < n {
			if j.src[j.pos+1] == '/' {
				start := uint32(j.pos)
				j.pos += 2
				for j.pos < n && j.src[j.pos] != '\n' {
					j.pos++
				}
				if parent != nil {
					parent.addChild("", newLeaf(j.pt, "comment", true, start, uint32(j.pos)))
				}
				continue
			}
			if j.src[j.pos+1] == '*' {
				start := uint32(j.pos)
				j.pos += 2
				for j.pos+1 < n && !(j.src[j.pos] == '*' && j.src[j.pos+1] == '/') {
					j.pos++
				}
				if j.pos+1 < n {
					j.pos += 2
				} else {
					j.pos = n
				}
				if parent != nil {
					parent.addChild("", newLeaf(j.pt, "comment", true, start, uint32(j.pos)))
				}
				continue
			}
		}
		break
	}
}

func (j *jsonCSTBuilder) parseDocument() *cstNode {
	root := newNode(j.pt, "document", true, 0, uint32(len(j.src)))
	for {
		j.skipWSAndComments(root)
		if j.pos >= len(j.src) {
			break
		}
		before := j.pos
		root.addChild("", j.parseValue())
		if j.pos == before {
			j.advanceError(root)
		}
	}
	return root
}

func (j *jsonCSTBuilder) parseValue() *cstNode {
	j.skipWSAndComments(nil)
	if j.pos >= len(j.src) {
		return nil
	}
	switch j.src[j.pos] {
	case '{', '[':
		if j.depth >= maxCSTNestingDepth {
			return j.scanErrorNode()
		}
		j.depth++
		defer func() { j.depth-- }()
		if j.src[j.pos] == '{' {
			return j.parseObject()
		}
		return j.parseArray()
	case '"':
		return j.parseString()
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return j.parseNumber()
	default:
		if bytes.HasPrefix(j.src[j.pos:], []byte("true")) && !isIdentCont(j.src, j.pos+4) {
			start := uint32(j.pos)
			j.pos += 4
			return newLeaf(j.pt, "true", true, start, uint32(j.pos))
		}
		if bytes.HasPrefix(j.src[j.pos:], []byte("false")) && !isIdentCont(j.src, j.pos+5) {
			start := uint32(j.pos)
			j.pos += 5
			return newLeaf(j.pt, "false", true, start, uint32(j.pos))
		}
		if bytes.HasPrefix(j.src[j.pos:], []byte("null")) && !isIdentCont(j.src, j.pos+4) {
			start := uint32(j.pos)
			j.pos += 4
			return newLeaf(j.pt, "null", true, start, uint32(j.pos))
		}
		return j.scanErrorNode()
	}
}

func isIdentCont(src []byte, idx int) bool {
	if idx >= len(src) {
		return false
	}
	b := src[idx]
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func (j *jsonCSTBuilder) parseObject() *cstNode {
	start := uint32(j.pos)
	obj := newNode(j.pt, "object", true, start, start+1)
	obj.addChild("", newLeaf(j.pt, "{", false, start, start+1))
	j.pos++

	for {
		j.skipWSAndComments(obj)
		if j.pos >= len(j.src) {
			break
		}
		if j.src[j.pos] == '}' {
			end := uint32(j.pos)
			obj.addChild("", newLeaf(j.pt, "}", false, end, end+1))
			j.pos++
			break
		}
		if j.src[j.pos] == ',' {
			cPos := uint32(j.pos)
			obj.addChild("", newLeaf(j.pt, ",", false, cPos, cPos+1))
			j.pos++
			continue
		}
		before := j.pos
		obj.addChild("", j.parsePair())
		if j.pos == before {
			j.advanceError(obj)
		}
	}
	return obj
}

func (j *jsonCSTBuilder) parsePair() *cstNode {
	start := uint32(j.pos)
	pair := newNode(j.pt, "pair", true, start, start)
	if j.src[j.pos] == '"' {
		pair.addChild("key", j.parseString())
	} else {
		pair.addChild("key", j.scanErrorNode())
	}
	j.skipWSAndComments(pair)
	if j.pos < len(j.src) && j.src[j.pos] == ':' {
		cPos := uint32(j.pos)
		pair.addChild("", newLeaf(j.pt, ":", false, cPos, cPos+1))
		j.pos++
	}
	j.skipWSAndComments(pair)
	if j.pos < len(j.src) && j.src[j.pos] != ',' && j.src[j.pos] != '}' {
		pair.addChild("value", j.parseValue())
	}
	return pair
}

func (j *jsonCSTBuilder) parseArray() *cstNode {
	start := uint32(j.pos)
	arr := newNode(j.pt, "array", true, start, start+1)
	arr.addChild("", newLeaf(j.pt, "[", false, start, start+1))
	j.pos++

	for {
		j.skipWSAndComments(arr)
		if j.pos >= len(j.src) {
			break
		}
		if j.src[j.pos] == ']' {
			end := uint32(j.pos)
			arr.addChild("", newLeaf(j.pt, "]", false, end, end+1))
			j.pos++
			break
		}
		if j.src[j.pos] == ',' {
			cPos := uint32(j.pos)
			arr.addChild("", newLeaf(j.pt, ",", false, cPos, cPos+1))
			j.pos++
			continue
		}
		before := j.pos
		arr.addChild("", j.parseValue())
		if j.pos == before {
			j.advanceError(arr)
		}
	}
	return arr
}

func (j *jsonCSTBuilder) parseString() *cstNode {
	start := uint32(j.pos)
	end := scanQuotedEnd(j.src, start, '"')
	j.pos = int(end)
	node := newLeaf(j.pt, "string", true, start, end)
	attachStringEscapes(node, j.src, j.pt, 1, false)
	return node
}

func (j *jsonCSTBuilder) parseNumber() *cstNode {
	start := uint32(j.pos)
	n := len(j.src)
	if j.src[j.pos] == '-' {
		j.pos++
	}
	for j.pos < n && j.src[j.pos] >= '0' && j.src[j.pos] <= '9' {
		j.pos++
	}
	if j.pos < n && j.src[j.pos] == '.' {
		j.pos++
		for j.pos < n && j.src[j.pos] >= '0' && j.src[j.pos] <= '9' {
			j.pos++
		}
	}
	if j.pos < n && (j.src[j.pos] == 'e' || j.src[j.pos] == 'E') {
		j.pos++
		if j.pos < n && (j.src[j.pos] == '+' || j.src[j.pos] == '-') {
			j.pos++
		}
		for j.pos < n && j.src[j.pos] >= '0' && j.src[j.pos] <= '9' {
			j.pos++
		}
	}
	if j.pos == int(start) || (j.pos == int(start)+1 && j.src[start] == '-') {
		return newLeaf(j.pt, "ERROR", true, start, uint32(j.pos))
	}
	return newLeaf(j.pt, "number", true, start, uint32(j.pos))
}

func (j *jsonCSTBuilder) scanErrorNode() *cstNode {
	start := uint32(j.pos)
	_, sz := utf8.DecodeRune(j.src[j.pos:])
	if sz <= 0 {
		sz = 1
	}
	j.pos += sz
	return newLeaf(j.pt, "ERROR", true, start, uint32(j.pos))
}

func (j *jsonCSTBuilder) advanceError(parent *cstNode) {
	parent.addChild("", j.scanErrorNode())
}

// --- 3. Built-in TOML CST Parser & Query ---

var tomlLanguage = &Language{
	Name:         "TOML",
	NewParser:    func() Parser { return tomlParser{} },
	DefaultQuery: tomlDefaultQuery,
}

const tomlDefaultQuery = `
(comment) @comment
(table (bare_key) @type)
(table (dotted_key) @type)
(table (quoted_key) @type)
(table_array_element (bare_key) @type)
(table_array_element (dotted_key) @type)
(table_array_element (quoted_key) @type)
(pair (bare_key) @property)
(pair (dotted_key (bare_key) @property))
(pair (dotted_key (quoted_key) @property))
(pair (quoted_key) @property)
(inline_table (pair (bare_key) @property))
(inline_table (pair (quoted_key) @property))
(string) @string
(escape_sequence) @constant
[(integer) (float)] @number
(boolean) @constant.builtin
[(offset_date_time) (local_date_time) (local_date) (local_time)] @constant
(ERROR) @error
["=" "." "," "[" "]" "[[" "]]" "{" "}"] @punctuation
`

type tomlParser struct{}

// Parse parses TOML source bytes into a Tree-sitter-compatible CST.
func (tomlParser) Parse(src []byte, _ SyntaxTree) (SyntaxTree, error) {
	p := &tomlCSTBuilder{src: src, pt: newPointTable(src)}
	root := p.parseDocument()
	return &cstTree{root: root}, nil
}

// ignoresOldTree marks the built-in TOML parser as always parsing from scratch.
func (tomlParser) ignoresOldTree() {}

type tomlCSTBuilder struct {
	src   []byte
	pt    pointTable
	pos   int
	depth int
}

func (t *tomlCSTBuilder) skipHSpace() {
	for t.pos < len(t.src) {
		c := t.src[t.pos]
		if c == ' ' || c == '\t' || c == '\r' {
			t.pos++
		} else {
			break
		}
	}
}

func (t *tomlCSTBuilder) skipWSAndComments(parent *cstNode) {
	n := len(t.src)
	for t.pos < n {
		c := t.src[t.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			t.pos++
			continue
		}
		if c == '#' {
			parent.addChild("", t.parseComment())
			continue
		}
		break
	}
}

func (t *tomlCSTBuilder) parseComment() *cstNode {
	start := uint32(t.pos)
	for t.pos < len(t.src) && t.src[t.pos] != '\n' {
		t.pos++
	}
	return newLeaf(t.pt, "comment", true, start, uint32(t.pos))
}

func (t *tomlCSTBuilder) parseDocument() *cstNode {
	root := newNode(t.pt, "document", true, 0, uint32(len(t.src)))
	var activeTable *cstNode

	for {
		// Comments after a table header belong to that table (as in
		// tree-sitter-toml); attaching them to the root would leave them inside
		// the table's byte range as overlapping, out-of-order siblings.
		if activeTable != nil {
			t.skipWSAndComments(activeTable)
		} else {
			t.skipWSAndComments(root)
		}
		if t.pos >= len(t.src) {
			break
		}
		before := t.pos
		if t.src[t.pos] == '[' {
			if t.pos+1 < len(t.src) && t.src[t.pos+1] == '[' {
				activeTable = t.parseTableArrayHeader()
			} else {
				activeTable = t.parseTableHeader()
			}
			root.addChild("", activeTable)
			continue
		}
		target := root
		if activeTable != nil {
			target = activeTable
		}
		target.addChild("", t.parsePair())
		if t.pos == before {
			t.advanceError(target)
		}
	}
	return root
}

func (t *tomlCSTBuilder) parseTableHeader() *cstNode {
	start := uint32(t.pos)
	tbl := newNode(t.pt, "table", true, start, start+1)
	tbl.addChild("", newLeaf(t.pt, "[", false, start, start+1))
	t.pos++
	t.skipHSpace()
	if key := t.parseKey(); key != nil {
		tbl.addChild("", key)
	}
	t.skipHSpace()
	if t.pos < len(t.src) && t.src[t.pos] == ']' {
		e := uint32(t.pos)
		tbl.addChild("", newLeaf(t.pt, "]", false, e, e+1))
		t.pos++
	}
	t.skipHSpace()
	if t.pos < len(t.src) && t.src[t.pos] == '#' {
		tbl.addChild("", t.parseComment())
	}
	return tbl
}

func (t *tomlCSTBuilder) parseTableArrayHeader() *cstNode {
	start := uint32(t.pos)
	tbl := newNode(t.pt, "table_array_element", true, start, start+2)
	tbl.addChild("", newLeaf(t.pt, "[[", false, start, start+2))
	t.pos += 2
	t.skipHSpace()
	if key := t.parseKey(); key != nil {
		tbl.addChild("", key)
	}
	t.skipHSpace()
	if t.pos+1 < len(t.src) && t.src[t.pos] == ']' && t.src[t.pos+1] == ']' {
		e := uint32(t.pos)
		tbl.addChild("", newLeaf(t.pt, "]]", false, e, e+2))
		t.pos += 2
	}
	t.skipHSpace()
	if t.pos < len(t.src) && t.src[t.pos] == '#' {
		tbl.addChild("", t.parseComment())
	}
	return tbl
}

func (t *tomlCSTBuilder) parsePair() *cstNode {
	start := uint32(t.pos)
	pair := newNode(t.pt, "pair", true, start, start)
	key := t.parseKey()
	if key == nil {
		pair.addChild("", t.scanErrorNode())
		return pair
	}
	pair.addChild("", key)
	t.skipHSpace()
	if t.pos < len(t.src) && t.src[t.pos] == '=' {
		eq := uint32(t.pos)
		pair.addChild("", newLeaf(t.pt, "=", false, eq, eq+1))
		t.pos++
		t.skipHSpace()
		// With the value missing (`{a = , b = 1}`, `{a = }`, typical while
		// typing) the pair ends at the ',' or '}': parsed as a value it would
		// be an ERROR that takes the inline table's separator or its closing
		// brace. Outside an inline table the delimiter is still left over and
		// reported as an error, just not as this pair's value.
		if t.pos < len(t.src) {
			switch t.src[t.pos] {
			case '\n', '#', ',', '}':
			default:
				pair.addChild("", t.parseValue())
			}
		}
	}
	t.skipHSpace()
	if t.pos < len(t.src) && t.src[t.pos] == '#' {
		pair.addChild("", t.parseComment())
	}
	return pair
}

func (t *tomlCSTBuilder) parseKey() *cstNode {
	first := t.parseSimpleKey()
	if first == nil {
		return nil
	}
	t.skipHSpace()
	if t.pos >= len(t.src) || t.src[t.pos] != '.' {
		return first
	}
	dk := newNode(t.pt, "dotted_key", true, first.startByte, first.endByte)
	dk.addChild("", first)
	for t.pos < len(t.src) && t.src[t.pos] == '.' {
		dot := uint32(t.pos)
		dk.addChild("", newLeaf(t.pt, ".", false, dot, dot+1))
		t.pos++
		t.skipHSpace()
		next := t.parseSimpleKey()
		if next == nil {
			break
		}
		dk.addChild("", next)
		t.skipHSpace()
	}
	return dk
}

func (t *tomlCSTBuilder) parseSimpleKey() *cstNode {
	if t.pos >= len(t.src) {
		return nil
	}
	c := t.src[t.pos]
	if c == '"' {
		start := uint32(t.pos)
		end := scanQuotedEnd(t.src, start, '"')
		t.pos = int(end)
		return newLeaf(t.pt, "quoted_key", true, start, end)
	}
	if c == '\'' {
		start := uint32(t.pos)
		end := scanLiteralQuotedEnd(t.src, start, '\'')
		t.pos = int(end)
		return newLeaf(t.pt, "quoted_key", true, start, end)
	}
	if isTOMLBareKeyChar(c) {
		start := uint32(t.pos)
		for t.pos < len(t.src) && isTOMLBareKeyChar(t.src[t.pos]) {
			t.pos++
		}
		return newLeaf(t.pt, "bare_key", true, start, uint32(t.pos))
	}
	return nil
}

func isTOMLBareKeyChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func (t *tomlCSTBuilder) parseValue() *cstNode {
	if t.pos >= len(t.src) {
		return nil
	}
	c := t.src[t.pos]
	switch c {
	case '"':
		if bytes.HasPrefix(t.src[t.pos:], []byte(`"""`)) {
			return t.parseMultilineBasicString()
		}
		start := uint32(t.pos)
		end := scanQuotedEnd(t.src, start, '"')
		t.pos = int(end)
		node := newLeaf(t.pt, "string", true, start, end)
		attachStringEscapes(node, t.src, t.pt, 1, false)
		return node
	case '\'':
		if bytes.HasPrefix(t.src[t.pos:], []byte(`'''`)) {
			return t.parseMultilineLiteralString()
		}
		start := uint32(t.pos)
		end := scanLiteralQuotedEnd(t.src, start, '\'')
		t.pos = int(end)
		return newLeaf(t.pt, "string", true, start, end)
	case '[', '{':
		if t.depth >= maxCSTNestingDepth {
			return t.scanErrorNode()
		}
		t.depth++
		defer func() { t.depth-- }()
		if c == '[' {
			return t.parseArray()
		}
		return t.parseInlineTable()
	default:
		return t.parseScalar()
	}
}

func scanLiteralQuotedEnd(src []byte, start uint32, quote byte) uint32 {
	n := len(src)
	i := int(start) + 1
	for i < n {
		if src[i] == quote {
			return uint32(i + 1)
		}
		if src[i] == '\n' {
			return uint32(i)
		}
		i++
	}
	return uint32(n)
}

func (t *tomlCSTBuilder) parseMultilineBasicString() *cstNode {
	start := uint32(t.pos)
	n := len(t.src)
	i := t.pos + 3
	for i < n {
		if t.src[i] == '\\' {
			if i+1 < n {
				i += 2
				continue
			}
			i = n
			break
		}
		if i+2 < n && t.src[i] == '"' && t.src[i+1] == '"' && t.src[i+2] == '"' {
			i += 3
			// TOML allows up to 2 extra quotes at the end of """..."""""
			for extra := 0; extra < 2 && i < n && t.src[i] == '"'; extra++ {
				i++
			}
			break
		}
		i++
	}
	t.pos = i
	node := newLeaf(t.pt, "string", true, start, uint32(i))
	attachStringEscapes(node, t.src, t.pt, 3, false)
	return node
}

func (t *tomlCSTBuilder) parseMultilineLiteralString() *cstNode {
	start := uint32(t.pos)
	n := len(t.src)
	i := t.pos + 3
	for i < n {
		if i+2 < n && t.src[i] == '\'' && t.src[i+1] == '\'' && t.src[i+2] == '\'' {
			i += 3
			for extra := 0; extra < 2 && i < n && t.src[i] == '\''; extra++ {
				i++
			}
			break
		}
		i++
	}
	t.pos = i
	return newLeaf(t.pt, "string", true, start, uint32(i))
}

func (t *tomlCSTBuilder) parseArray() *cstNode {
	start := uint32(t.pos)
	arr := newNode(t.pt, "array", true, start, start+1)
	arr.addChild("", newLeaf(t.pt, "[", false, start, start+1))
	t.pos++

	for {
		t.skipWSAndComments(arr)
		if t.pos >= len(t.src) {
			break
		}
		if t.src[t.pos] == ']' {
			e := uint32(t.pos)
			arr.addChild("", newLeaf(t.pt, "]", false, e, e+1))
			t.pos++
			break
		}
		if t.src[t.pos] == ',' {
			cPos := uint32(t.pos)
			arr.addChild("", newLeaf(t.pt, ",", false, cPos, cPos+1))
			t.pos++
			continue
		}
		before := t.pos
		arr.addChild("", t.parseValue())
		if t.pos == before {
			t.advanceError(arr)
		}
	}
	return arr
}

func (t *tomlCSTBuilder) parseInlineTable() *cstNode {
	start := uint32(t.pos)
	tbl := newNode(t.pt, "inline_table", true, start, start+1)
	tbl.addChild("", newLeaf(t.pt, "{", false, start, start+1))
	t.pos++

	for {
		t.skipHSpace()
		if t.pos >= len(t.src) || t.src[t.pos] == '\n' {
			break
		}
		if t.src[t.pos] == '}' {
			e := uint32(t.pos)
			tbl.addChild("", newLeaf(t.pt, "}", false, e, e+1))
			t.pos++
			break
		}
		if t.src[t.pos] == ',' {
			cPos := uint32(t.pos)
			tbl.addChild("", newLeaf(t.pt, ",", false, cPos, cPos+1))
			t.pos++
			continue
		}
		before := t.pos
		tbl.addChild("", t.parsePair())
		if t.pos == before {
			t.advanceError(tbl)
		}
	}
	return tbl
}

func (t *tomlCSTBuilder) parseScalar() *cstNode {
	start := uint32(t.pos)
	n := len(t.src)

	// Date/time can contain a single space separating date and time (e.g. 1979-05-27 07:32:00Z).
	if dtKind, endPos := matchTOMLDateTime(t.src, t.pos); dtKind != "" {
		t.pos = endPos
		return newLeaf(t.pt, dtKind, true, start, uint32(endPos))
	}

	i := t.pos
	for i < n && !endsTOMLScalar(t.src, i) {
		i++
	}
	if i == int(start) {
		return t.scanErrorNode()
	}
	t.pos = i
	word := string(t.src[start:i])
	switch word {
	case "true", "false":
		return newLeaf(t.pt, "boolean", true, start, uint32(i))
	case "inf", "+inf", "-inf", "nan", "+nan", "-nan":
		return newLeaf(t.pt, "float", true, start, uint32(i))
	}
	if isTOMLInt(word) {
		return newLeaf(t.pt, "integer", true, start, uint32(i))
	}
	if isTOMLFloat(word) {
		return newLeaf(t.pt, "float", true, start, uint32(i))
	}
	return newLeaf(t.pt, "ERROR", true, start, uint32(i))
}

// endsTOMLScalar reports whether a bare scalar (a number, a boolean, a date or time) ends at
// src[i]: at the end of the input, at whitespace, at a comment, or at a delimiter of the array
// or inline table the value is in.
func endsTOMLScalar(src []byte, i int) bool {
	if i >= len(src) {
		return true
	}
	switch src[i] {
	case ' ', '\t', '\n', '\r', '#', ',', ']', '}':
		return true
	}
	return false
}

// matchTOMLDateTime recognises a TOML (RFC 3339) date, time or date-time at pos and returns
// its node type and where it ends; "" when there is none. A value counts only when it is
// whole: every field in range, a complete HH:MM:SS (with at least one digit after a '.'), an
// offset of "Z" or "+HH:MM" - and only after a date - and a scalar delimiter right behind
// it. Anything else that merely starts like a date or a time ("1979-05-27T07:", "25:00:00",
// "1979-05-27abc") is left to the caller, which makes one invalid scalar of it up to the
// next delimiter instead of a date followed by stray text.
//
// A date and a time may be separated by a single space instead of the "T". A space also
// ends a scalar, so a date followed by a space and something that is not a whole time is
// that date, and the rest is not part of the value.
func matchTOMLDateTime(src []byte, pos int) (string, int) {
	if end, ok := matchTOMLDate(src, pos); ok {
		if end < len(src) && (src[end] == 'T' || src[end] == 't' || src[end] == ' ') {
			if tEnd, offset, ok := matchTOMLTime(src, end+1, true); ok && endsTOMLScalar(src, tEnd) {
				if offset {
					return "offset_date_time", tEnd
				}
				return "local_date_time", tEnd
			}
		}
		if endsTOMLScalar(src, end) {
			return "local_date", end
		}
		return "", pos
	}
	if end, _, ok := matchTOMLTime(src, pos, false); ok && endsTOMLScalar(src, end) {
		return "local_time", end
	}
	return "", pos
}

// tomlTwoDigits reads the two-digit number at src[i:], which must be at most max.
func tomlTwoDigits(src []byte, i, max int) (int, bool) {
	if i+2 > len(src) || !isDigits(src[i:i+2]) {
		return 0, false
	}
	v := int(src[i]-'0')*10 + int(src[i+1]-'0')
	return v, v <= max
}

// matchTOMLDate matches YYYY-MM-DD at pos (month 01-12, day 01-31).
func matchTOMLDate(src []byte, pos int) (end int, ok bool) {
	if pos+10 > len(src) || !isDigits(src[pos:pos+4]) || src[pos+4] != '-' || src[pos+7] != '-' {
		return pos, false
	}
	month, okM := tomlTwoDigits(src, pos+5, 12)
	day, okD := tomlTwoDigits(src, pos+8, 31)
	if !okM || !okD || month == 0 || day == 0 {
		return pos, false
	}
	return pos + 10, true
}

// matchTOMLTime matches HH:MM:SS at pos (seconds up to 60, for a leap second), an optional
// fraction and - where allowOffset says so - an optional offset, "Z" or "+HH:MM". offset
// reports whether there was one.
func matchTOMLTime(src []byte, pos int, allowOffset bool) (end int, offset, ok bool) {
	if pos+8 > len(src) || src[pos+2] != ':' || src[pos+5] != ':' {
		return pos, false, false
	}
	_, okH := tomlTwoDigits(src, pos, 23)
	_, okM := tomlTwoDigits(src, pos+3, 59)
	_, okS := tomlTwoDigits(src, pos+6, 60)
	if !okH || !okM || !okS {
		return pos, false, false
	}
	end = pos + 8
	if end < len(src) && src[end] == '.' {
		digits := end + 1
		for digits < len(src) && src[digits] >= '0' && src[digits] <= '9' {
			digits++
		}
		if digits == end+1 {
			return pos, false, false // a '.' with no digits after it
		}
		end = digits
	}
	if !allowOffset || end >= len(src) {
		return end, false, true
	}
	switch src[end] {
	case 'Z', 'z':
		return end + 1, true, true
	case '+', '-':
		_, okOH := tomlTwoDigits(src, end+1, 23)
		_, okOM := tomlTwoDigits(src, end+4, 59)
		if !okOH || !okOM || src[end+3] != ':' {
			return pos, false, false
		}
		return end + 6, true, true
	}
	return end, false, true
}

func isDigits(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func isTOMLInt(s string) bool {
	if s == "" {
		return false
	}
	switch {
	case strings.HasPrefix(s, "0x"):
		return isTOMLDigitsWithUnderscores(s[2:], isHexDigit)
	case strings.HasPrefix(s, "0o"):
		return isTOMLDigitsWithUnderscores(s[2:], func(b byte) bool { return b >= '0' && b <= '7' })
	case strings.HasPrefix(s, "0b"):
		return isTOMLDigitsWithUnderscores(s[2:], func(b byte) bool { return b == '0' || b == '1' })
	}
	if s[0] == '+' || s[0] == '-' {
		s = s[1:]
	}
	return isTOMLDigitsWithUnderscores(s, func(b byte) bool { return b >= '0' && b <= '9' })
}

func isTOMLDigitsWithUnderscores(s string, valid func(byte) bool) bool {
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' {
		return false
	}
	prevUnderscore := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' {
			if prevUnderscore {
				return false
			}
			prevUnderscore = true
			continue
		}
		if !valid(c) {
			return false
		}
		prevUnderscore = false
	}
	return true
}

func isTOMLFloat(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		s = s[1:]
	}
	if s == "" || !strings.ContainsAny(s, ".eE") {
		return false
	}
	hasDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case c == '.', c == 'e', c == 'E', c == '+', c == '-', c == '_':
		default:
			return false
		}
	}
	return hasDigit
}

func (t *tomlCSTBuilder) scanErrorNode() *cstNode {
	start := uint32(t.pos)
	_, sz := utf8.DecodeRune(t.src[t.pos:])
	if sz <= 0 {
		sz = 1
	}
	t.pos += sz
	return newLeaf(t.pt, "ERROR", true, start, uint32(t.pos))
}

func (t *tomlCSTBuilder) advanceError(parent *cstNode) {
	parent.addChild("", t.scanErrorNode())
}
