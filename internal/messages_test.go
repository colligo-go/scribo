package internal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	verb     = regexp.MustCompile(`%.?`)
	formatAt = map[string]int{"Say": 0, "usageFor": 1}
)

func TestEveryMessageHasOneArgumentForEachVerb(t *testing.T) {
	files := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, isCall := node.(*ast.CallExpr)
			if !isCall || call.Ellipsis.IsValid() {
				return true
			}
			at, writes := formatAt[calledName(call)]
			if !writes {
				return true
			}
			checked++
			literal, isLiteral := call.Args[at].(*ast.BasicLit)
			if !isLiteral {
				t.Errorf("%s: the format of a message must be a literal, so that no name enters it", files.Position(call.Pos()))
				return true
			}
			format, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Errorf("%s: %v", files.Position(call.Pos()), err)
			}
			wanted := 0
			for _, found := range verb.FindAllString(format, -1) {
				switch found {
				case "%%":
				case "%s", "%q", "%d", "%v":
					wanted++
				default:
					t.Errorf("%s: %q in a message is not %%s, %%q, %%d, %%v or %%%%", files.Position(call.Pos()), found)
				}
			}
			if given := len(call.Args) - at - 1; given != wanted {
				t.Errorf("%s: %d arguments for the %d verbs of %q", files.Position(call.Pos()), given, wanted, format)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 100 {
		t.Errorf("only %d messages were found: the test no longer sees them", checked)
	}
}

func calledName(call *ast.CallExpr) string {
	switch called := call.Fun.(type) {
	case *ast.Ident:
		return called.Name
	case *ast.SelectorExpr:
		return called.Sel.Name
	}
	return ""
}
