package provenance

import (
	"fmt"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
)

func files(roots ...string) []db.Input {
	inputs := make([]db.Input, len(roots))
	for i, root := range roots {
		inputs[i] = db.Input{Kind: db.InputFile, Root: root}
	}
	return inputs
}

func TestCauseOf(t *testing.T) {
	const (
		first  = "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11"
		second = "54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948"
	)
	whole := Origin{Inputs: files(first), Version: "1.0"}
	noInput := Origin{Version: "1.0", Missing: []string{"run 3 recorded no input"}}
	noVersion := Origin{Inputs: files(first), Missing: []string{"run 3 recorded no tool_version"}}
	nothing := Origin{Missing: []string{"run 5 recorded no input", "qc has no tool_version column"}}
	outside := Origin{FoundBy: 7}

	for _, tt := range []struct {
		name          string
		from, to      Origin
		cause, detail string
	}{
		{"the same input and version", whole, whole, "none", "same input 3709d7e9a7a8, same tool_version 1.0"},
		{"the same inputs in another order", Origin{Inputs: files(first, second), Version: "1.0"}, Origin{Inputs: files(second, first), Version: "1.0"},
			"none", "same input 3709d7e9a7a8, 54ae40e72f89, same tool_version 1.0"},
		{"another input", whole, Origin{Inputs: files(second), Version: "1.0"}, "input", "input 3709d7e9a7a8 → 54ae40e72f89"},
		{"one input more", whole, Origin{Inputs: files(first, second), Version: "1.0"}, "input", "input added 54ae40e72f89"},
		{"one input less", Origin{Inputs: files(first, second), Version: "1.0"}, whole, "input", "input removed 54ae40e72f89"},
		{"another version", whole, Origin{Inputs: files(first), Version: "1.1"}, "tool", "tool_version 1.0 → 1.1"},
		{"another input and version", whole, Origin{Inputs: files(second), Version: "1.1"},
			"input,tool", "input 3709d7e9a7a8 → 54ae40e72f89; tool_version 1.0 → 1.1"},
		{"another input, and one version not known", whole, Origin{Inputs: files(second), Missing: noVersion.Missing},
			"input", "input 3709d7e9a7a8 → 54ae40e72f89; run 3 recorded no tool_version"},
		{"another version, and one input not known", noInput, Origin{Inputs: files(first), Version: "1.1"},
			"tool", "tool_version 1.0 → 1.1; run 3 recorded no input"},
		{"the same version, and one input not known", noInput, whole, "unknown", "run 3 recorded no input"},
		{"the same input, and one version not known", whole, noVersion, "unknown", "run 3 recorded no tool_version"},
		{"nothing known of either", nothing, nothing, "unknown", "run 5 recorded no input; qc has no tool_version column"},
		{"changed outside Scribo", whole, outside, "outside", "changed outside Scribo, found by run 7"},
		{"changed back", outside, whole, "outside", "changed outside Scribo, found by run 7"},
		{"changed outside Scribo twice", outside, Origin{FoundBy: 9}, "outside",
			"changed outside Scribo, found by run 7; changed outside Scribo, found by run 9"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cause, detail := CauseOf(tt.from, tt.to)
			if cause != tt.cause || detail != tt.detail {
				t.Errorf("cause %q, detail %q, want %q, %q", cause, detail, tt.cause, tt.detail)
			}
		})
	}
}

func TestCauseOfNamesAResultAndTheRowItWasUsedAt(t *testing.T) {
	used := func(last int) []db.Input {
		return []db.Input{{Kind: db.InputResult, Root: fmt.Sprintf(`["qc",[["sample","S1"]],%d]`, last)}}
	}

	cause, detail := CauseOf(Origin{Inputs: used(4), Version: "1"}, Origin{Inputs: used(9), Version: "1"})

	if want := `input qc:[["sample","S1"]] at row 4 → qc:[["sample","S1"]] at row 9`; cause != "input" || detail != want {
		t.Errorf("cause %q, detail %q, want input, %q", cause, detail, want)
	}
}

func TestCauseOfNamesOnlySomeOfManyInputs(t *testing.T) {
	var before, after []string
	for i := range 40 {
		before = append(before, fmt.Sprintf("%064x", i))
		after = append(after, fmt.Sprintf("%064x", i+36))
	}
	short := func(i int) string { return fmt.Sprintf("%064x", i)[:12] }

	_, detail := CauseOf(Origin{Inputs: files(before...), Version: "1"}, Origin{Inputs: files(after...), Version: "1"})

	want := fmt.Sprintf("input %s, %s, %s and 33 more → %s, %s, %s and 33 more", short(0), short(1), short(2), short(40), short(41), short(42))
	if detail != want {
		t.Errorf("detail = %q, want %q", detail, want)
	}
}
