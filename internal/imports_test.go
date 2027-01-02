package internal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/colligo-go/scribo/internal/"

var onlyFrom = map[string][]string{
	"database/sql":       {"db", "db/sqlite", "db/dbtest"},
	"modernc.org/sqlite": {"db/sqlite", "db/dbtest"},
	"net":                {},
	"net/http":           {},
	"os/exec":            {},
	module + "db/sqlite": {"cli"},
	module + "cli":       {},
	module + "writer":    {"cli"},
	module + "reader":    {"cli"},
	module + "multiqc":   {"cli", "schema"},
	module + "identity":  {"cli", "writer"},
	module + "place":     {"cli", "db/sqlite"},
}

func eachSource(t *testing.T, mode parser.Mode, visit func(path string, file *ast.File)) {
	t.Helper()
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, mode)
		if err == nil {
			visit(filepath.ToSlash(path), file)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestImportsFollowTheArchitecture(t *testing.T) {
	eachSource(t, parser.ImportsOnly, func(source string, file *ast.File) {
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if allowed, limited := onlyFrom[imported]; limited && !slices.Contains(allowed, path.Dir(source)) {
				t.Errorf("%s imports %s, which only %v may import", source, imported, allowed)
			}
		}
	})
}
