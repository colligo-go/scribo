package internal

import (
	"go/ast"
	"go/types"
	"os"
	"slices"
	"strings"
	"testing"
)

const reviewed = "testdata/shown-in-a-restricted-study.txt"

func TestWhatARestrictedStudyShowsWasReviewed(t *testing.T) {
	content, err := os.ReadFile(reviewed)
	if err != nil {
		t.Fatal(err)
	}
	known := strings.Split(strings.TrimSpace(string(content)), "\n")

	var shown []string
	eachSource(t, 0, func(source string, file *ast.File) {
		for _, declared := range file.Decls {
			where := source
			if function, ok := declared.(*ast.FuncDecl); ok {
				where += " " + function.Name.Name
			}
			ast.Inspect(declared, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok && makesPublic(call) {
					shown = append(shown, where+": "+types.ExprString(call.Args[0]))
				}
				return true
			})
		}
	})

	for _, line := range shown {
		if !slices.Contains(known, line) {
			t.Errorf("stderr shows this in a restricted study; if it can hold no name and no value, add it to internal/%s:\n%s", reviewed, line)
		}
	}
	for _, line := range known {
		if !slices.Contains(shown, line) {
			t.Errorf("internal/%s has a line that is no longer in the code:\n%s", reviewed, line)
		}
	}
}

func makesPublic(call *ast.CallExpr) bool {
	if !slices.Contains([]string{"Public", "exitcode.Public", "exitcode.List[exitcode.Public]"}, types.ExprString(call.Fun)) {
		return false
	}
	_, constant := call.Args[0].(*ast.BasicLit)
	return !constant
}
