package sonoryx

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strings"
	"testing"
)

// gomobile binds only some types. A signature outside this set makes gobind
// skip the function or method with a warning, so the app would silently
// miss it; this test fails instead.
var bindableTypes = map[string]bool{
	"string": true, "bool": true, "error": true, "[]byte": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"float32": true, "float64": true,
}

func TestExportedAPIIsBindable(t *testing.T) {
	fset := token.NewFileSet()
	packages, err := parser.ParseDir(fset, ".", func(info fs.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	exportedTypes := map[string]bool{}
	for _, pkg := range packages {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.TYPE {
					for _, spec := range gen.Specs {
						if name := spec.(*ast.TypeSpec).Name; name.IsExported() {
							exportedTypes[name.Name] = true
						}
					}
				}
			}
		}
	}
	allowed := func(expr ast.Expr) bool {
		switch e := expr.(type) {
		case *ast.StarExpr:
			ident, ok := e.X.(*ast.Ident)
			return ok && exportedTypes[ident.Name]
		case *ast.Ident:
			return bindableTypes[e.Name] || exportedTypes[e.Name]
		case *ast.ArrayType:
			ident, ok := e.Elt.(*ast.Ident)
			return e.Len == nil && ok && ident.Name == "byte"
		}
		return false
	}
	check := func(where string, fields *ast.FieldList, results bool) {
		if fields == nil {
			return
		}
		count := 0
		for _, field := range fields.List {
			n := max(len(field.Names), 1)
			count += n
			if !allowed(field.Type) {
				t.Errorf("%s: type %s cannot be bound", where, position(fset, field.Type))
			}
		}
		if results && count == 2 {
			if ident, ok := fields.List[len(fields.List)-1].Type.(*ast.Ident); !ok || ident.Name != "error" {
				t.Errorf("%s: a second result must be error", where)
			}
		}
		if results && count > 2 {
			t.Errorf("%s: more than two results", where)
		}
	}
	checkFunc := func(where string, fn *ast.FuncType) {
		check(where, fn.Params, false)
		check(where, fn.Results, true)
	}
	for _, pkg := range packages {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					if d.Recv != nil {
						recv := d.Recv.List[0].Type
						if star, ok := recv.(*ast.StarExpr); ok {
							recv = star.X
						}
						if ident, ok := recv.(*ast.Ident); !ok || !ident.IsExported() {
							continue
						}
					}
					checkFunc(d.Name.Name, d.Type)
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok || !ts.Name.IsExported() {
							continue
						}
						switch typ := ts.Type.(type) {
						case *ast.InterfaceType:
							for _, method := range typ.Methods.List {
								fn, ok := method.Type.(*ast.FuncType)
								if !ok {
									t.Errorf("%s embeds an interface", ts.Name.Name)
									continue
								}
								checkFunc(ts.Name.Name+"."+method.Names[0].Name, fn)
							}
						case *ast.StructType:
							for _, field := range typ.Fields.List {
								for _, name := range field.Names {
									if name.IsExported() && !allowed(field.Type) {
										t.Errorf("%s.%s cannot be bound", ts.Name.Name, name.Name)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

func position(fset *token.FileSet, expr ast.Expr) string {
	at := fset.Position(expr.Pos())
	return at.String()
}
