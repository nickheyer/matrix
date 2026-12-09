package matrix_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// corePackages are the directories of the root module's public packages, relative to its root.
var corePackages = []string{".", "anim", "devtools", "fiber", "keymap", "layout", "runtime", "style", "term", "testutil", "ui", "ui/editor", "vdom"}

// Every exported symbol of the core packages has a doc comment that starts with its name, and
// every package has a package comment.
func TestAllExportedSymbolsDocumented(t *testing.T) {
	root := filepath.Join("..", "..")
	var missing []string
	for _, dir := range corePackages {
		missing = append(missing, undocumented(t, filepath.Join(root, dir))...)
	}
	if len(missing) > 0 {
		t.Errorf("found %d documentation issues:\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

func undocumented(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var files []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	sort.Strings(files)

	fset := token.NewFileSet()
	var missing []string
	report := func(pos token.Pos, msg string) {
		missing = append(missing, fset.Position(pos).String()+": "+msg)
	}
	pkgName, hasPkgDoc := "", false
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("ParseFile(%q): %v", path, err)
		}
		pkgName = f.Name.Name
		if f.Doc != nil && strings.TrimSpace(f.Doc.Text()) != "" {
			if !hasIdentPrefix("Package "+pkgName, strings.TrimSpace(f.Doc.Text())) {
				report(f.Doc.Pos(), "package doc comment must start with \"Package "+pkgName+"\"")
			} else {
				hasPkgDoc = true
			}
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() || !exportedReceiver(d) {
					continue
				}
				if d.Doc == nil || strings.TrimSpace(d.Doc.Text()) == "" {
					report(d.Pos(), "undocumented func "+d.Name.Name)
				} else if !hasIdentPrefix(d.Name.Name, d.Doc.Text()) {
					report(d.Pos(), "doc comment for func "+d.Name.Name+" should start with "+d.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !s.Name.IsExported() {
							continue
						}
						doc := s.Doc
						if doc == nil && len(d.Specs) == 1 {
							doc = d.Doc
						}
						if doc == nil || strings.TrimSpace(doc.Text()) == "" {
							report(s.Pos(), "undocumented type "+s.Name.Name)
						} else if !hasIdentPrefix(s.Name.Name, doc.Text()) {
							report(s.Pos(), "doc comment for type "+s.Name.Name+" should start with "+s.Name.Name)
						}
					case *ast.ValueSpec:
						first := ""
						for _, ident := range s.Names {
							if ident.IsExported() && first == "" {
								first = ident.Name
							}
						}
						if first == "" {
							continue
						}
						doc := s.Doc
						if doc == nil {
							doc = d.Doc
						}
						if doc == nil || strings.TrimSpace(doc.Text()) == "" {
							report(s.Pos(), "undocumented value "+first)
						} else if len(d.Specs) == 1 && len(s.Names) == 1 && !hasIdentPrefix(first, doc.Text()) {
							report(s.Pos(), "doc comment for "+first+" should start with "+first)
						}
					}
				}
			}
		}
	}
	if !hasPkgDoc {
		missing = append(missing, dir+": missing package doc comment (// Package "+pkgName+" ...)")
	}
	return missing
}

// exportedReceiver reports whether d is a function or a method of an exported type: a method
// of an unexported type is not part of the documented API.
func exportedReceiver(d *ast.FuncDecl) bool {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return true
	}
	typ := d.Recv.List[0].Type
	for {
		switch x := typ.(type) {
		case *ast.StarExpr:
			typ = x.X
		case *ast.IndexExpr:
			typ = x.X
		case *ast.IndexListExpr:
			typ = x.X
		case *ast.Ident:
			return x.IsExported()
		default:
			return true
		}
	}
}

func hasIdentPrefix(ident, docText string) bool {
	trimmed := strings.TrimSpace(docText)
	if trimmed == ident {
		return true
	}
	for _, next := range []string{" ", "\n", ",", "'s", "(", "["} {
		if strings.HasPrefix(trimmed, ident+next) {
			return true
		}
	}
	return false
}
