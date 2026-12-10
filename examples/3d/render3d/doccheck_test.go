package render3d_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

func TestAllExportedSymbolsDocumented(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files = append(files, name)
	}
	sort.Strings(files)

	fset := token.NewFileSet()
	var missing []string
	hasPkgDoc := false

	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("ParseFile(%q): %v", path, err)
		}
		if f.Doc != nil && strings.TrimSpace(f.Doc.Text()) != "" {
			docText := strings.TrimSpace(f.Doc.Text())
			if !strings.HasPrefix(docText, "Package matrix3d ") && docText != "Package matrix3d" {
				pos := fset.Position(f.Doc.Pos())
				missing = append(missing, pos.String()+": package doc comment must start with \"Package matrix3d\"")
			} else {
				hasPkgDoc = true
			}
		}

		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				if d.Doc == nil || strings.TrimSpace(d.Doc.Text()) == "" {
					pos := fset.Position(d.Pos())
					missing = append(missing, pos.String()+": undocumented func "+d.Name.Name)
				} else if !hasIdentPrefix(d.Doc.Text(), d.Name.Name) {
					pos := fset.Position(d.Pos())
					missing = append(missing, pos.String()+": doc comment for func "+d.Name.Name+" should start with "+d.Name.Name)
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
							pos := fset.Position(s.Pos())
							missing = append(missing, pos.String()+": undocumented type "+s.Name.Name)
						} else if !hasIdentPrefix(doc.Text(), s.Name.Name) {
							pos := fset.Position(s.Pos())
							missing = append(missing, pos.String()+": doc comment for type "+s.Name.Name+" should start with "+s.Name.Name)
						}
					case *ast.ValueSpec:
						hasExported := false
						var firstExported string
						for _, ident := range s.Names {
							if ident.IsExported() {
								hasExported = true
								if firstExported == "" {
									firstExported = ident.Name
								}
							}
						}
						if !hasExported {
							continue
						}
						doc := s.Doc
						if doc == nil {
							doc = d.Doc
						}
						if doc == nil || strings.TrimSpace(doc.Text()) == "" {
							pos := fset.Position(s.Pos())
							missing = append(missing, pos.String()+": undocumented value "+firstExported)
						} else if len(d.Specs) == 1 && len(s.Names) == 1 && !hasIdentPrefix(doc.Text(), firstExported) {
							pos := fset.Position(s.Pos())
							missing = append(missing, pos.String()+": doc comment for "+firstExported+" should start with "+firstExported)
						}
					}
				}
			}
		}
	}

	if !hasPkgDoc {
		missing = append(missing, "missing package doc comment (// Package matrix3d ...)")
	}
	if len(missing) > 0 {
		t.Errorf("found %d documentation issues:\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

func hasIdentPrefix(docText, ident string) bool {
	trimmed := strings.TrimSpace(docText)
	return trimmed == ident ||
		strings.HasPrefix(trimmed, ident+" ") ||
		strings.HasPrefix(trimmed, ident+"\n") ||
		strings.HasPrefix(trimmed, ident+",") ||
		strings.HasPrefix(trimmed, ident+"'s") ||
		strings.HasPrefix(trimmed, ident+"(") ||
		strings.HasPrefix(trimmed, ident+"[")
}
