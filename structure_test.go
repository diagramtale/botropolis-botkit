// Structural checks of the repository's Go files, tests included: each
// begins with its docstring and every exported item has one
// (docs/botkit-design.md, acceptance criterion 1); every variable's type is
// written; no name is a single letter or an abbreviation (AGENTS.md
// §Code Quality); and each internal package imports only those above it
// in internal/README.md.

package botkit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// modulePath is the module's import path.
const modulePath string = "github.com/diagramtale/botropolis-botkit"

// goFiles are the repository's Go files, tests included.
func goFiles(test *testing.T) []string {
	var found []string
	var visit fs.WalkDirFunc = func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".") && path != "." {
			return filepath.SkipDir
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".go") {
			found = append(found, path)
		}
		return nil
	}
	var err error = filepath.WalkDir(".", visit)
	if err != nil {
		test.Fatal(err)
	}
	return found
}

// parsed is a Go file parsed with its comments.
func parsed(test *testing.T, path string) *ast.File {
	var file *ast.File
	var err error
	if file, err = parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments); err != nil {
		test.Fatal(err)
	}
	return file
}

// TestEveryGoFileBeginsWithItsDocstring checks each file's first comment
// sits above its package clause and is not the package's documentation.
func TestEveryGoFileBeginsWithItsDocstring(test *testing.T) {
	var path string
	for _, path = range goFiles(test) {
		var file *ast.File = parsed(test, path)
		if len(file.Comments) == 0 || file.Comments[0].Pos() > file.Package || file.Comments[0] == file.Doc {
			test.Errorf("%s does not begin with its docstring above its package clause", path)
		}
	}
}

// TestEveryExportedItemHasADocstring checks exported functions, methods,
// types, constants and variables, in every file.
func TestEveryExportedItemHasADocstring(test *testing.T) {
	var path string
	for _, path = range goFiles(test) {
		var file *ast.File = parsed(test, path)
		var declaration ast.Decl
		for _, declaration = range file.Decls {
			// type inferred: a type switch's variable takes each case's type
			switch typed := declaration.(type) {
			case *ast.FuncDecl:
				if typed.Name.IsExported() && typed.Doc == nil {
					test.Errorf("%s: %s has no docstring", path, typed.Name.Name)
				}
			case *ast.GenDecl:
				var spec ast.Spec
				for _, spec = range typed.Specs {
					// type inferred: a type switch's variable takes each case's type
					switch named := spec.(type) {
					case *ast.TypeSpec:
						if named.Name.IsExported() && named.Doc == nil && typed.Doc == nil {
							test.Errorf("%s: %s has no docstring", path, named.Name.Name)
						}
					case *ast.ValueSpec:
						var name *ast.Ident
						for _, name = range named.Names {
							if name.IsExported() && named.Doc == nil && typed.Doc == nil {
								test.Errorf("%s: %s has no docstring", path, name.Name)
							}
						}
					}
				}
			}
		}
	}
}

// TestEveryVariableHasItsTypeWritten refuses `:=` but in a type switch,
// which Go writes no other way and whose switch carries a `// type
// inferred: <why>` comment on the line before it, and a `var` or `const`
// with no type.
func TestEveryVariableHasItsTypeWritten(test *testing.T) {
	var path string
	for _, path = range goFiles(test) {
		var files *token.FileSet = token.NewFileSet()
		var file *ast.File
		var err error
		if file, err = parser.ParseFile(files, path, nil, parser.ParseComments); err != nil {
			test.Fatal(err)
		}
		var reasoned map[int]bool = map[int]bool{}
		var group *ast.CommentGroup
		for _, group = range file.Comments {
			var comment *ast.Comment
			for _, comment = range group.List {
				if strings.HasPrefix(comment.Text, "// type inferred: ") {
					reasoned[files.Position(comment.Slash).Line] = true
				}
			}
		}
		var typeSwitchBindings map[ast.Node]bool = map[ast.Node]bool{}
		var inspect func(node ast.Node) bool = func(node ast.Node) bool {
			var typeSwitch *ast.TypeSwitchStmt
			var isTypeSwitch bool
			if typeSwitch, isTypeSwitch = node.(*ast.TypeSwitchStmt); isTypeSwitch {
				typeSwitchBindings[typeSwitch.Assign] = true
				var binding *ast.AssignStmt
				var binds bool
				binding, binds = typeSwitch.Assign.(*ast.AssignStmt)
				var line int = files.Position(typeSwitch.Switch).Line
				if binds && binding.Tok == token.DEFINE && !reasoned[line-1] {
					test.Errorf("%s:%d: a type switch's variable with no // type inferred: comment on the line before", path, line)
				}
			}
			var assignment *ast.AssignStmt
			var isAssignment bool
			if assignment, isAssignment = node.(*ast.AssignStmt); isAssignment && assignment.Tok == token.DEFINE && !typeSwitchBindings[assignment] {
				test.Errorf("%s: %s declared with := and no type", path, nameOf(assignment.Lhs[0]))
			}
			var declared *ast.ValueSpec
			var isDeclaration bool
			if declared, isDeclaration = node.(*ast.ValueSpec); isDeclaration && declared.Type == nil {
				test.Errorf("%s: %s declared with no type", path, declared.Names[0].Name)
			}
			var ranged *ast.RangeStmt
			var isRange bool
			if ranged, isRange = node.(*ast.RangeStmt); isRange && ranged.Tok == token.DEFINE {
				test.Errorf("%s: a range declares its variables with := and no type", path)
			}
			return true
		}
		ast.Inspect(file, inspect)
	}
}

// nameOf is an expression's name, for a message.
func nameOf(expression ast.Expr) string {
	var identifier *ast.Ident
	var isIdentifier bool
	if identifier, isIdentifier = expression.(*ast.Ident); isIdentifier {
		return identifier.Name
	}
	return "a variable"
}

// abbreviations are names AGENTS.md §Code Quality refuses; `err` is the
// one allowed.
var abbreviations map[string]bool = map[string]bool{
	"ctx": true, "cfg": true, "req": true, "res": true, "resp": true, "msg": true, "buf": true,
	"stdout": true, "stderr": true, "cmd": true, "args": true, "params": true, "conf": true, "tmp": true,
	"str": true, "num": true, "idx": true, "val": true, "fn": true, "cb": true,
}

// TestNoNameIsALetterOrAnAbbreviation checks every name declared, the
// blank identifier aside.
func TestNoNameIsALetterOrAnAbbreviation(test *testing.T) {
	var clipped *regexp.Regexp = regexp.MustCompile(`(?i)(Ctx|Cfg|Req|Resp|Msg|Buf|Err)$`)
	var initialism *regexp.Regexp = regexp.MustCompile(`(^|[a-z])(ID|URL|API|HTTP|Id|Url|Api|Http)([A-Z]|$)|^(id|url|api|http)([A-Z]|$)`)
	var path string
	for _, path = range goFiles(test) {
		var file *ast.File = parsed(test, path)
		var check func(name *ast.Ident) = func(name *ast.Ident) {
			if name == nil || name.Name == "_" || name.Name == "err" {
				return
			}
			if len(name.Name) == 1 || abbreviations[name.Name] || (len(name.Name) > 3 && clipped.MatchString(name.Name)) || initialism.MatchString(name.Name) {
				test.Errorf("%s: the name %q", path, name.Name)
			}
		}
		var inspect func(node ast.Node) bool = func(node ast.Node) bool {
			// type inferred: a type switch's variable takes each case's type
			switch typed := node.(type) {
			case *ast.ValueSpec:
				var name *ast.Ident
				for _, name = range typed.Names {
					check(name)
				}
			case *ast.Field:
				var name *ast.Ident
				for _, name = range typed.Names {
					check(name)
				}
			case *ast.FuncDecl:
				check(typed.Name)
				if typed.Recv != nil {
					var name *ast.Ident
					for _, name = range typed.Recv.List[0].Names {
						check(name)
					}
				}
			case *ast.TypeSpec:
				check(typed.Name)
			case *ast.TypeSwitchStmt:
				var assignment *ast.AssignStmt
				var isAssignment bool
				if assignment, isAssignment = typed.Assign.(*ast.AssignStmt); isAssignment {
					check(assignment.Lhs[0].(*ast.Ident))
				}
			}
			return true
		}
		ast.Inspect(file, inspect)
	}
}

// packageOrder reads internal/README.md's list of packages, in its order.
func packageOrder(test *testing.T) []string {
	var read []byte
	var err error
	if read, err = os.ReadFile("internal/README.md"); err != nil {
		test.Fatal(err)
	}
	var row *regexp.Regexp = regexp.MustCompile("(?m)^- \\*\\*`([a-z]+)`")
	var order []string
	var match []string
	for _, match = range row.FindAllStringSubmatch(string(read), -1) {
		order = append(order, match[1])
	}
	return order
}

// TestPackagesImportOnlyThoseAboveThem checks each internal package's
// imports of the module's own packages, tests aside, against the order
// internal/README.md gives.
func TestPackagesImportOnlyThoseAboveThem(test *testing.T) {
	var order []string = packageOrder(test)
	if len(order) == 0 {
		test.Fatal("internal/README.md lists no packages")
	}
	var path string
	for _, path = range goFiles(test) {
		if !strings.HasPrefix(path, "internal/") || strings.HasSuffix(path, "_test.go") {
			continue
		}
		var importer string = strings.Split(path, "/")[1]
		var place int = slices.Index(order, importer)
		if place < 0 {
			test.Errorf("internal/%s is not listed in internal/README.md", importer)
			continue
		}
		var file *ast.File = parsed(test, path)
		var imported *ast.ImportSpec
		for _, imported = range file.Imports {
			var importPath string
			var err error
			if importPath, err = strconv.Unquote(imported.Path.Value); err != nil || !strings.HasPrefix(importPath, modulePath+"/internal/") {
				continue
			}
			var dependency string = strings.TrimPrefix(importPath, modulePath+"/internal/")
			if slices.Index(order, dependency) >= place || slices.Index(order, dependency) < 0 {
				test.Errorf("%s imports internal/%s, not above it in internal/README.md", path, dependency)
			}
		}
	}
}

// TestEveryLongClosureIsNamed refuses a function literal spanning more
// than one line where it is written (AGENTS.md §Code Quality, named
// closures): passed, returned, called in place or started with `go` or
// `defer`. Named is bound by a `var` or an assignment, the value of a key
// in a composite literal, or a subtest registered under its string name
// (`test.Run("name", ...)`).
func TestEveryLongClosureIsNamed(test *testing.T) {
	var path string
	for _, path = range goFiles(test) {
		var files *token.FileSet = token.NewFileSet()
		var file *ast.File
		var err error
		if file, err = parser.ParseFile(files, path, nil, 0); err != nil {
			test.Fatal(err)
		}
		var parents []ast.Node
		var inspect func(node ast.Node) bool = func(node ast.Node) bool {
			if node == nil {
				parents = parents[:len(parents)-1]
				return true
			}
			var literal *ast.FuncLit
			var isLiteral bool
			if literal, isLiteral = node.(*ast.FuncLit); isLiteral && len(parents) > 0 {
				var first int = files.Position(literal.Pos()).Line
				var last int = files.Position(literal.End()).Line
				if first != last && !namedBy(parents[len(parents)-1], literal) {
					test.Errorf("%s:%d: a closure of %d lines used where it is written: bind it to a name stating its intent", path, first, last-first+1)
				}
			}
			parents = append(parents, node)
			return true
		}
		ast.Inspect(file, inspect)
	}
}

// namedBy says whether parent names literal: a `var` or an assignment
// binding it, a composite literal's key, or a subtest's string name.
func namedBy(parent ast.Node, literal *ast.FuncLit) bool {
	// type inferred: a type switch's variable takes each case's type
	switch named := parent.(type) {
	case *ast.ValueSpec:
		return true
	case *ast.AssignStmt:
		var value ast.Expr
		for _, value = range named.Rhs {
			if value == literal {
				return true
			}
		}
	case *ast.KeyValueExpr:
		return named.Value == literal
	case *ast.CallExpr:
		var selector *ast.SelectorExpr
		var isSelector bool
		selector, isSelector = named.Fun.(*ast.SelectorExpr)
		if isSelector && selector.Sel.Name == "Run" && len(named.Args) == 2 && named.Args[1] == literal {
			var label *ast.BasicLit
			var isLabel bool
			label, isLabel = named.Args[0].(*ast.BasicLit)
			return isLabel && label.Kind == token.STRING
		}
	}
	return false
}
