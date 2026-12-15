// The contract's one rule about its own code: it imports the standard
// library only, so a bot depends on no harness by depending on it
// (docs/botkit-design.md, acceptance criterion 21).

package agent_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestTheContractImportsTheStandardLibraryOnly reads the package's own
// files, tests aside, and refuses any import whose path's first element
// names a host, as a module outside the standard library's does.
func TestTheContractImportsTheStandardLibraryOnly(test *testing.T) {
	var paths []string
	var err error
	paths, err = filepath.Glob("*.go")
	if err != nil {
		test.Fatal(err)
	}
	var path string
	for _, path = range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		var file *ast.File
		file, err = parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			test.Fatal(err)
		}
		var imported *ast.ImportSpec
		for _, imported = range file.Imports {
			var importPath string
			importPath, err = strconv.Unquote(imported.Path.Value)
			if err != nil {
				test.Fatal(err)
			}
			if strings.Contains(strings.Split(importPath, "/")[0], ".") {
				test.Errorf("%s imports %s, outside the standard library", path, importPath)
			}
		}
	}
}
