package internal

import (
	"go/parser"
	"go/token"
	"io/fs"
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

func TestImportsFollowTheArchitecture(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		from := filepath.ToSlash(filepath.Dir(path))
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if allowed, limited := onlyFrom[imported]; limited && !slices.Contains(allowed, from) {
				t.Errorf("%s imports %s, which only %v may import", path, imported, allowed)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
