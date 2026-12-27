package cli

import (
	"reflect"
	"runtime"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
)

func TestArgvShape(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		flags      []string
		positional int
		want       db.CommandShape
	}{
		{"flags are sorted", "scribo upsert", []string{"table", "db", "null"}, 2, db.CommandShape{Command: "scribo upsert", Flags: []string{"db", "null", "table"}, Args: 2}},
		{"repeated flags appear once", "scribo upsert", []string{"null", "db", "null", "null"}, 0, db.CommandShape{Command: "scribo upsert", Flags: []string{"db", "null"}}},
		{"zero flags", "scribo log", nil, 1, db.CommandShape{Command: "scribo log", Flags: []string{}, Args: 1}},
		{"empty flag list", "scribo log", []string{}, 1, db.CommandShape{Command: "scribo log", Flags: []string{}, Args: 1}},
		{"zero args", "scribo", []string{"help"}, 0, db.CommandShape{Command: "scribo", Flags: []string{"help"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shapeOf(tt.path, tt.flags, tt.positional); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestArgvShapeDoesNotReorderTheCallersSlice(t *testing.T) {
	flags := []string{"b", "a"}
	shapeOf("scribo x", flags, 0)
	if flags[0] != "b" || flags[1] != "a" {
		t.Errorf("caller's slice was reordered: %v", flags)
	}
}

func TestMeta(t *testing.T) {
	meta := runMeta(db.CommandShape{Command: "scribo x"}, "align")

	if meta.GoVersion != runtime.Version() {
		t.Errorf("GoVersion = %q, want %q", meta.GoVersion, runtime.Version())
	}
	if meta.GitSHA == "" {
		t.Error("GitSHA is empty, want a revision or \"unknown\"")
	}
	if meta.ToolVersion == "" {
		t.Error("ToolVersion is empty")
	}
	if meta.Step != "align" || meta.ArgvShape.Command != "scribo x" {
		t.Errorf("Step or ArgvShape not carried over: %+v", meta)
	}
}
