package tracer

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// PredeclaredIdentifiers contains Go predeclared types, built-in functions, constants, and zero-values.
var PredeclaredIdentifiers = map[string]bool{
	// Types
	"bool": true, "byte": true, "complex64": true, "complex128": true,
	"error": true, "float32": true, "float64": true, "int": true,
	"int8": true, "int16": true, "int32": true, "int64": true,
	"rune": true, "string": true, "uint": true, "uint8": true,
	"uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"any": true, "comparable": true,

	// Constants & Zero-values
	"true": true, "false": true, "iota": true, "nil": true,

	// Built-in functions
	"append": true, "cap": true, "close": true, "complex": true,
	"copy": true, "delete": true, "imag": true, "len": true,
	"make": true, "new": true, "panic": true, "print": true,
	"println": true, "real": true, "recover": true, "clear": true,
	"min": true, "max": true,
}

// FileSymbols represents the parsed semantic information and dependencies of a single Go file.
type FileSymbols struct {
	FilePath            string
	PackageName         string
	DeclaredSymbols     map[string]bool            // Top-level symbols (funcs, types, consts, vars) declared in this file
	ImportedPackages    map[string]string          // Qualifier alias -> full import path (e.g. "orders" -> "github.com/org/repo/pkg/orders")
	ImportPathToAlias   map[string]string          // Full import path -> qualifier alias
	UsedExternalSymbols map[string]map[string]bool // ImportPath -> set of referenced symbol names (e.g. pkg -> {"ProcessOrder": true})
	UnresolvedIdents    map[string]bool            // Identifiers referenced with no local definition (potential sibling file symbols)
}

// ParseGoSource parses a Go source code string and extracts imports, declared symbols,
// and referenced external / package-level identifiers.
func ParseGoSource(filePath, src string) (*FileSymbols, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filePath, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	res := &FileSymbols{
		FilePath:            filePath,
		PackageName:         f.Name.Name,
		DeclaredSymbols:     make(map[string]bool),
		ImportedPackages:    make(map[string]string),
		ImportPathToAlias:   make(map[string]string),
		UsedExternalSymbols: make(map[string]map[string]bool),
		UnresolvedIdents:    make(map[string]bool),
	}

	// 1. Extract imports and aliases
	for _, imp := range f.Imports {
		if imp.Path == nil {
			continue
		}
		rawPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			rawPath = strings.Trim(imp.Path.Value, "\"`")
		}

		var alias string
		if imp.Name != nil {
			alias = imp.Name.Name
		} else {
			alias = path.Base(rawPath)
		}

		if alias != "_" && alias != "." {
			res.ImportedPackages[alias] = rawPath
			res.ImportPathToAlias[rawPath] = alias
		}
	}

	// 2. Extract top-level declared symbols
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name != nil {
				res.DeclaredSymbols[d.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name != nil {
						res.DeclaredSymbols[s.Name.Name] = true
					}
				case *ast.ValueSpec:
					for _, name := range s.Names {
						if name != nil {
							res.DeclaredSymbols[name.Name] = true
						}
					}
				}
			}
		}
	}

	// 3. Inspect AST to discover referenced external symbols and unresolved package identifiers
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		if n == nil {
			return
		}

		switch node := n.(type) {
		case *ast.SelectorExpr:
			// If left side is an imported package alias: e.g. orders.CreateOrder
			if ident, ok := node.X.(*ast.Ident); ok {
				if pkgPath, exists := res.ImportedPackages[ident.Name]; exists {
					if res.UsedExternalSymbols[pkgPath] == nil {
						res.UsedExternalSymbols[pkgPath] = make(map[string]bool)
					}
					if node.Sel != nil {
						res.UsedExternalSymbols[pkgPath][node.Sel.Name] = true
					}
					return // Handled; do not treat Sel or X as bare identifiers
				}
			}
			// For non-package selectors (e.g. req.Header.Get()), walk the target expression
			// but do not treat the selector field (Get) as an unresolved package identifier.
			walk(node.X)
			return

		case *ast.KeyValueExpr:
			// In struct literals: Type{Field: Value}. Field is a struct member, not an unresolved func/type.
			walk(node.Value)
			return

		case *ast.Ident:
			if node.Obj == nil && !PredeclaredIdentifiers[node.Name] && node.Name != "_" {
				// If not an imported package alias, it's an unresolved identifier from this file's perspective
				if _, isAlias := res.ImportedPackages[node.Name]; !isAlias {
					res.UnresolvedIdents[node.Name] = true
				}
			}
			return

		default:
			// Inspect child nodes
			ast.Inspect(n, func(child ast.Node) bool {
				if child == n {
					return true
				}
				walk(child)
				return false
			})
		}
	}

	walk(f)

	return res, nil
}
