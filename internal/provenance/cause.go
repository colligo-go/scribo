package provenance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/history"
)

const (
	CauseInput   = "input"
	CauseTool    = "tool"
	CauseOutside = "outside"
	CauseNone    = "none"
	CauseUnknown = "unknown"
)

type Origin struct {
	FoundBy int64
	Inputs  []db.Input
	Version string
	Missing []string
}

func CauseOf(from, to Origin) (cause, detail string) {
	var details []string
	for _, end := range []Origin{from, to} {
		if end.FoundBy != 0 {
			details = append(details, fmt.Sprintf("changed outside Scribo, found by run %d", end.FoundBy))
		}
	}
	if len(details) > 0 {
		return CauseOutside, strings.Join(details, "; ")
	}

	var causes []string
	removed, added := without(from.Inputs, to.Inputs), without(to.Inputs, from.Inputs)
	if from.Inputs != nil && to.Inputs != nil && len(removed)+len(added) > 0 {
		causes = append(causes, CauseInput)
		details = append(details, inputChange(removed, added))
	}
	if from.Version != "" && to.Version != "" && from.Version != to.Version {
		causes = append(causes, CauseTool)
		details = append(details, fmt.Sprintf("%s %s → %s", db.VersionColumn, from.Version, to.Version))
	}
	for _, missing := range append(slices.Clone(from.Missing), to.Missing...) {
		if !slices.Contains(details, missing) {
			details = append(details, missing)
		}
	}
	switch {
	case len(causes) > 0:
		return strings.Join(causes, ","), strings.Join(details, "; ")
	case len(details) > 0:
		return CauseUnknown, strings.Join(details, "; ")
	}
	return CauseNone, fmt.Sprintf("same input %s, same %s %s", named(from.Inputs), db.VersionColumn, from.Version)
}

func without(inputs, others []db.Input) []db.Input {
	known := make(map[db.Input]bool, len(others))
	for _, other := range others {
		known[other] = true
	}
	var rest []db.Input
	for _, input := range inputs {
		if !known[input] {
			rest = append(rest, input)
		}
	}
	return rest
}

func inputChange(removed, added []db.Input) string {
	switch {
	case len(removed) == 0:
		return "input added " + named(added)
	case len(added) == 0:
		return "input removed " + named(removed)
	}
	return "input " + named(removed) + " → " + named(added)
}

const (
	namedInputs    = 3
	namedRootChars = 12
)

func named(inputs []db.Input) string {
	shown := inputs[:min(len(inputs), namedInputs)]
	names := make([]string, len(shown))
	for i, input := range shown {
		names[i] = input.Root
		if input.Kind == db.InputFile {
			names[i] = input.Root[:min(len(input.Root), namedRootChars)]
		} else if table, recordKey, lastID, err := history.ParseResultRoot(input.Root); err == nil {
			names[i] = fmt.Sprintf("%s:%s at row %d", table, recordKey, lastID)
		}
	}
	text := strings.Join(names, ", ")
	if more := len(inputs) - len(shown); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}
