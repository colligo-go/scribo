package validate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/colligo-go/scribo/internal/exitcode"
)

const (
	maxSuggestionDistance = 2
	maxListedColumns      = 20
)

func Suggestion(name string, columns []string) exitcode.Public {
	return suggestFrom("columns", name, columns)
}

const schemaHint = "scribo schema prints the CREATE TABLE of a new one"

func TableSuggestion(name string, tables []string) exitcode.Public {
	if len(tables) == 0 {
		return "the database has no data table yet; " + schemaHint
	}
	suggestion := suggestFrom("tables", name, tables)
	if strings.HasPrefix(string(suggestion), "did you mean") {
		return suggestion
	}
	return suggestion + "; " + schemaHint
}

func suggestFrom(label, name string, candidates []string) exitcode.Public {
	sorted := append([]string(nil), candidates...)
	sort.Strings(sorted)

	best := ""
	bestDistance := maxSuggestionDistance + 1
	for _, candidate := range sorted {
		distance := editDistance(strings.ToLower(name), strings.ToLower(candidate))
		if distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	if best == "" {
		best = onlyPrefixMatch(name, sorted)
	}
	if best != "" {
		return exitcode.Public(fmt.Sprintf("did you mean %q?", best))
	}

	if len(sorted) > maxListedColumns {
		sorted = sorted[:maxListedColumns]
	}
	return exitcode.Public(label + ": " + strings.Join(sorted, ", "))
}

func onlyPrefixMatch(name string, candidates []string) string {
	if name == "" {
		return ""
	}
	prefix := strings.ToLower(name)
	match := ""
	for _, candidate := range candidates {
		if !strings.HasPrefix(strings.ToLower(candidate), prefix) {
			continue
		}
		if match != "" {
			return ""
		}
		match = candidate
	}
	return match
}

func editDistance(a, b string) int {
	left, right := []rune(a), []rune(b)
	previous := make([]int, len(right)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(left); i++ {
		current := make([]int, len(right)+1)
		current[0] = i
		for j := 1; j <= len(right); j++ {
			cost := 1
			if left[i-1] == right[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous = current
	}
	return previous[len(right)]
}
