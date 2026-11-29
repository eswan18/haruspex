package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// docSet holds the Go doc comments of the registered types and of their
// fields, keyed by docKey. reflect cannot see comments, so they are read
// from the source.
type docSet map[string]typeDocs

// typeDocs is one type's doc comment and its fields', by Go field name.
type typeDocs struct {
	doc    string
	fields map[string]string
}

func docKey(pkgPath, name string) string { return pkgPath + "." + name }

// of returns t's comments; none when the set has no entry (or is nil).
func (s docSet) of(t reflect.Type) typeDocs {
	return s[docKey(t.PkgPath(), t.Name())]
}

// loadDocs reads the doc comments of every registered type and its fields
// from the Go source of the packages that declare them. Each package is
// found with go/build, which asks the go command, so gentypes must run
// inside the module (as `go run ./cmd/gentypes` from api/ does); the files
// are parsed without type-checking, test files left out.
func loadDocs(types []ops.WireType) (docSet, error) {
	set := docSet{}
	done := map[string]bool{}
	for _, wt := range types {
		path := wt.Type.PkgPath()
		if done[path] {
			continue
		}
		done[path] = true
		pkg, err := build.Import(path, ".", build.FindOnly)
		if err != nil {
			return nil, fmt.Errorf("finding the source of %s: %w", path, err)
		}
		if err := set.parseDir(pkg.Dir, path, packageName(wt.Type), false); err != nil {
			return nil, err
		}
	}
	return set, nil
}

// packageName is the name a type's package declares ("ops" for
// ops.Competition), which is how the files of that package are told apart
// from an external test package in the same directory.
func packageName(t reflect.Type) string {
	name, _, _ := strings.Cut(t.String(), ".")
	return name
}

// parseDir adds the type declarations of package pkgName in dir, recorded
// under pkgPath. Test files are read only when withTests is set.
func (s docSet) parseDir(dir, pkgPath, pkgName string, withTests bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("reading the source of %s: %w", pkgPath, err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || (!withTests && strings.HasSuffix(n, "_test.go")) {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, parser.ParseComments)
		if err != nil {
			return fmt.Errorf("parsing %s: %w", n, err)
		}
		if f.Name.Name != pkgName {
			continue
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts := spec.(*ast.TypeSpec)
				doc := ts.Doc
				if doc == nil && len(gd.Specs) == 1 {
					doc = gd.Doc
				}
				td := typeDocs{doc: doc.Text(), fields: map[string]string{}}
				if st, ok := ts.Type.(*ast.StructType); ok {
					for _, field := range st.Fields.List {
						text := field.Doc.Text()
						if text == "" {
							text = field.Comment.Text()
						}
						for _, name := range field.Names {
							td.fields[name.Name] = text
						}
					}
				}
				s[docKey(pkgPath, ts.Name.Name)] = td
			}
		}
	}
	return nil
}
