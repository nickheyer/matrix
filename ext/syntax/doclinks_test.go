package syntax_test

import (
	"go/ast"
	"go/doc"
	"go/doc/comment"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// unresolvedDocLink matches doc link syntax left as plain text by the doc comment parser,
// that is, a link whose package or symbol could not be resolved.
var unresolvedDocLink = regexp.MustCompile(`\[\*?(?:[A-Za-z_][\w./-]*\.)?[A-Z]\w*\]`)

// TestDocLinksResolve: the package doc and MarkdownHighlighter linked [ui.MarkdownWith], but
// no file of the package imports matrix/ui, so the doc comment parser cannot resolve the
// package name and renders the text as-is instead of a link. Every link in an exported doc
// comment must resolve against the imports of the file it is in. That is stricter than go doc
// and pkg.go.dev, which resolve against the imports of the whole package, so that a file such
// as doc.go, which imports nothing, does not link only because some other file happens to
// import the package; a package the file does not import is named by its full import path.
func TestDocLinksResolve(t *testing.T) {
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	// PreserveAST: by default go/doc takes the doc comments out of the files it reads.
	pkg, err := doc.NewFromFiles(fset, files, "github.com/nickheyer/matrix/ext/syntax", doc.PreserveAST)
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range files {
		imports := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			name := testAssumedPackageName(p)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			imports[name] = p
		}
		dp := pkg.Parser()
		dp.LookupPackage = func(name string) (string, bool) {
			if p, ok := imports[name]; ok {
				return p, true
			}
			return "", name == f.Name.Name
		}
		check := func(cg *ast.CommentGroup) {
			if cg == nil {
				return
			}
			for _, text := range testPlainDocText(dp.Parse(cg.Text()).Content) {
				for _, m := range unresolvedDocLink.FindAllString(text, -1) {
					t.Errorf("%s: doc link %s does not resolve", fset.Position(cg.Pos()), m)
				}
			}
		}

		check(f.Doc)
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.IsExported() {
					check(d.Doc)
				}
			case *ast.GenDecl:
				check(d.Doc)
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !s.Name.IsExported() {
							continue
						}
						check(s.Doc)
						var fields *ast.FieldList
						switch tt := s.Type.(type) {
						case *ast.StructType:
							fields = tt.Fields
						case *ast.InterfaceType:
							fields = tt.Methods
						}
						if fields != nil {
							for _, fld := range fields.List {
								check(fld.Doc)
							}
						}
					case *ast.ValueSpec:
						check(s.Doc)
					}
				}
			}
		}
	}
}

// testPlainDocText returns the unlinked text of the blocks, skipping code blocks.
func testPlainDocText(blocks []comment.Block) []string {
	var out []string
	var texts func([]comment.Text)
	texts = func(ts []comment.Text) {
		for _, t := range ts {
			switch t := t.(type) {
			case comment.Plain:
				out = append(out, string(t))
			case comment.Italic:
				out = append(out, string(t))
			case *comment.Link:
				texts(t.Text)
			}
		}
	}
	for _, b := range blocks {
		switch b := b.(type) {
		case *comment.Paragraph:
			texts(b.Text)
		case *comment.Heading:
			texts(b.Text)
		case *comment.List:
			for _, it := range b.Items {
				out = append(out, testPlainDocText(it.Content)...)
			}
		}
	}
	return out
}

// testAssumedPackageName is the package name goimports (and go/doc) assume for importPath.
func testAssumedPackageName(importPath string) string {
	notIdentifier := func(ch rune) bool {
		return !('a' <= ch && ch <= 'z' || 'A' <= ch && ch <= 'Z' || '0' <= ch && ch <= '9' || ch == '_' ||
			ch >= utf8.RuneSelf && (unicode.IsLetter(ch) || unicode.IsDigit(ch)))
	}
	base := path.Base(importPath)
	if strings.HasPrefix(base, "v") {
		if _, err := strconv.Atoi(base[1:]); err == nil {
			if dir := path.Dir(importPath); dir != "." {
				base = path.Base(dir)
			}
		}
	}
	base = strings.TrimPrefix(base, "go-")
	if i := strings.IndexFunc(base, notIdentifier); i >= 0 {
		base = base[:i]
	}
	return base
}
