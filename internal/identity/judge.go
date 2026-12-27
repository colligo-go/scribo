package identity

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
)

type Judgement struct {
	Comparison
	Contradictions []Pair
	Unevaluated    []Pair
	Absent         []string
	pairs          map[[2]string]Pair
	individuals    map[string]int
	bySample       map[string]*seen
}

type seen struct {
	contradicts []Pair
	confirms    []Pair
	evaluated   bool
}

func Judge(comparison Comparison, groups [][]string) (Judgement, error) {
	judged := Judgement{
		Comparison: comparison, individuals: individualsOf(groups),
		pairs: make(map[[2]string]Pair, len(comparison.Pairs)), bySample: map[string]*seen{},
	}
	for _, pair := range comparison.Pairs {
		key := keyOf(pair.Samples[0], pair.Samples[1])
		if key[0] == key[1] {
			return Judgement{}, invalid("it compares "+key[0]+" with itself", "")
		}
		if _, again := judged.pairs[key]; again {
			return Judgement{}, invalid("it compares "+key[0]+" and "+key[1]+" twice", "")
		}
		judged.pairs[key] = pair
		judged.count(pair, judged.of(pair.Samples[0]), judged.of(pair.Samples[1]))
	}
	return judged, judged.requireDeclared()
}

func (j *Judgement) count(pair Pair, first, second *seen) {
	if !pair.Evaluated {
		j.Unevaluated = append(j.Unevaluated, pair)
		return
	}
	first.evaluated, second.evaluated = true, true
	switch declared := j.declaredSame(pair); {
	case pair.Same != declared:
		j.Contradictions = append(j.Contradictions, pair)
		first.contradicts, second.contradicts = append(first.contradicts, pair), append(second.contradicts, pair)
	case declared:
		first.confirms, second.confirms = append(first.confirms, pair), append(second.confirms, pair)
	}
}

func (j *Judgement) of(sample string) *seen {
	if j.bySample[sample] == nil {
		j.bySample[sample] = &seen{}
	}
	return j.bySample[sample]
}

func (j *Judgement) requireDeclared() error {
	declared := slices.Sorted(maps.Keys(j.individuals))
	for i, first := range declared {
		if j.bySample[first] == nil {
			j.Absent = append(j.Absent, first)
			continue
		}
		for _, second := range declared[i+1:] {
			if j.individuals[first] != j.individuals[second] || j.bySample[second] == nil {
				continue
			}
			if _, compared := j.pairs[keyOf(first, second)]; !compared {
				return invalid(fmt.Sprintf("it does not compare %s and %s, which are declared the same individual", first, second),
					"in a large cohort somalier leaves out the pairs that look unrelated and were not declared to it: run somalier relate again with the same --groups")
			}
		}
	}
	return nil
}

func (j Judgement) declaredSame(pair Pair) bool {
	first, known := j.individuals[pair.Samples[0]]
	second, alsoKnown := j.individuals[pair.Samples[1]]
	return known && alsoKnown && first == second
}

func (j Judgement) Samples() []string {
	return slices.Sorted(maps.Keys(j.bySample))
}

func (j Judgement) Speaks(sample string) bool {
	seen := j.bySample[sample]
	return len(seen.contradicts) > 0 || len(seen.confirms) > 0
}

type Word struct {
	Signal string
	Detail string
	Stands bool
}

func (j Judgement) Word(sample, mismatch string) (Word, error) {
	seen := j.bySample[sample]
	standing, taken, readable := j.standing(sample, mismatch)
	word, evidence := Word{Signal: db.SignalIdentityConfirmed}, append(j.entries(sample, seen.confirms), taken...)
	switch {
	case len(seen.contradicts) > 0:
		word.Signal, evidence = db.SignalIdentityMismatch, append(standing, j.entries(sample, seen.contradicts)...)
	case len(standing) > 0 || !readable:
		return Word{Stands: true}, nil
	case len(evidence) == 0:
		return Word{}, nil
	}
	detail := map[string]any{"pairs": evidence}
	for name, limit := range j.Limits {
		detail[name] = number(limit)
	}
	var err error
	word.Detail, err = db.CanonicalJSON(detail)
	return word, err
}

func (j Judgement) standing(sample, mismatch string) (standing, taken []map[string]any, readable bool) {
	if mismatch == "" {
		return nil, nil, true
	}
	var before struct{ Pairs []map[string]any }
	decoder := json.NewDecoder(strings.NewReader(mismatch))
	decoder.UseNumber()
	if decoder.Decode(&before) != nil || len(before.Pairs) == 0 {
		return nil, nil, false
	}
	for _, entry := range before.Pairs {
		other, _ := entry["sample"].(string)
		pair, compared := j.pairs[keyOf(sample, other)]
		switch {
		case !compared || !pair.Evaluated:
			standing = append(standing, entry)
		case !j.declaredSame(pair):
			taken = append(taken, j.entry(sample, pair))
		}
	}
	return standing, taken, true
}

func (j Judgement) entries(sample string, pairs []Pair) []map[string]any {
	entries := make([]map[string]any, len(pairs))
	for i, pair := range pairs {
		entries[i] = j.entry(sample, pair)
	}
	return entries
}

func (j Judgement) entry(sample string, pair Pair) map[string]any {
	other, declared := pair.Samples[0], "different"
	if other == sample {
		other = pair.Samples[1]
	}
	if j.declaredSame(pair) {
		declared = "same"
	}
	return map[string]any{"sample": other, "declared": declared, j.Measure: number(pair.Measure), j.Amount: number(pair.Amount)}
}

func (j Judgement) Describe(pair Pair) string {
	said := "are declared different individuals, and " + j.Source + " sees one"
	if j.declaredSame(pair) {
		said = "are declared the same individual, and " + j.Source + " sees two"
	}
	return fmt.Sprintf("%s and %s %s: %s %s, %s %s", pair.Samples[0], pair.Samples[1], said, j.Measure, number(pair.Measure), j.Amount, number(pair.Amount))
}

func number(value float64) json.Number {
	rendered, _ := db.Render(value)
	return json.Number(rendered.Raw)
}

func keyOf(first, second string) [2]string {
	return [2]string{min(first, second), max(first, second)}
}

func individualsOf(groups [][]string) map[string]int {
	individuals := map[string]int{}
	for i, group := range groups {
		for _, sample := range group {
			joined, known := individuals[sample]
			individuals[sample] = i
			if !known {
				continue
			}
			for other, individual := range individuals {
				if individual == joined {
					individuals[other] = i
				}
			}
		}
	}
	return individuals
}

func (j Judgement) Unseen() string {
	var declared, unseen, parts []string
	for _, pair := range j.Unevaluated {
		if j.declaredSame(pair) {
			declared = append(declared, pair.Samples[0]+" and "+pair.Samples[1])
		}
	}
	for _, sample := range j.Samples() {
		if !j.bySample[sample].evaluated {
			unseen = append(unseen, sample)
		}
	}
	if len(declared) > 0 {
		parts = append(parts, "declared the same individual: "+strings.Join(declared, ", "))
	}
	if len(unseen) > 0 {
		parts = append(parts, "with no pair evaluated: "+strings.Join(unseen, ", "))
	}
	return strings.Join(parts, "; ")
}
