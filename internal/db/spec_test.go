package db

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func membersByType(t *testing.T, name string, source any) map[string][]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		declared, ok := node.(*ast.TypeSpec)
		if !ok {
			return true
		}
		fields := []*ast.Field{{Type: declared.Type}}
		switch shape := declared.Type.(type) {
		case *ast.InterfaceType:
			fields = shape.Methods.List
		case *ast.StructType:
			fields = shape.Fields.List
		}
		members := []string{}
		for _, field := range fields {
			kind := types.ExprString(field.Type)
			if field.Names == nil {
				members = append(members, kind)
			}
			for _, member := range field.Names {
				if member.IsExported() {
					members = append(members, member.Name+" "+kind)
				}
			}
		}
		slices.Sort(members)
		found[declared.Name.Name] = members
		return false
	})
	return found
}

func TestTheTypesOfTheSpecAreTheOnesOfTheCode(t *testing.T) {
	spec, err := os.ReadFile("../../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	section := regexp.MustCompile(`(?s)\n## 2\. .*?\n## 3\. `).FindString(string(spec))
	shown := "package db\n"
	for _, block := range regexp.MustCompile("(?s)```go\n(.*?)```").FindAllStringSubmatch(section, -1) {
		shown += block[1]
	}
	inSpec, inCode := membersByType(t, "SPEC.md", shown), map[string][]string{}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range sources {
		maps.Copy(inCode, membersByType(t, source, nil))
	}

	if inSpec["Backend"] == nil || inSpec["Tx"] == nil {
		t.Fatal("SPEC §2 does not show the interface")
	}
	for name, members := range inSpec {
		if !slices.Equal(members, inCode[name]) {
			t.Errorf("%s is, in SPEC §2,\n\t%s\nand in the code\n\t%s", name, strings.Join(members, "\n\t"), strings.Join(inCode[name], "\n\t"))
		}
	}
}
