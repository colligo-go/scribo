package identity

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

const (
	OneIndividual = 0.8
	lowestDepth   = 0.5
)

var divisionByZero = regexp.MustCompile(`^-?(nan|inf)$`)

type Comparison struct {
	Source    string
	Measure   string
	Amount    string
	TooLittle exitcode.Public
	Limits    map[string]float64
	Pairs     []Pair
}

type Pair struct {
	Samples   [2]string
	Measure   float64
	Amount    float64
	Same      bool
	Evaluated bool
}

func ReadSomalier(r io.Reader, relatednessMin float64, minSites int) (Comparison, error) {
	comparison := Comparison{
		Source: "somalier", Measure: "relatedness", Amount: "sites",
		TooLittle: exitcode.Public(fmt.Sprintf("fewer than %d sites in common or no relatedness", minSites)),
		Limits:    map[string]float64{"relatedness_min": relatednessMin, "min_sites": float64(minSites)},
	}
	columns := [4]string{"sample_a", "sample_b", "relatedness", "n"}
	var at [4]int
	width := 0
	err := eachLine(r, func(line string) error {
		cells := strings.Split(line, "\t")
		if width == 0 {
			width = len(cells)
			cells[0] = strings.TrimPrefix(cells[0], "#")
			for i, column := range columns {
				if at[i] = slices.Index(cells, column); at[i] < 0 {
					return invalid(exitcode.Say("it has no column %s", exitcode.Public(column)), "give the file of somalier relate that ends in .pairs.tsv")
				}
			}
			return nil
		}
		if len(cells) != width {
			return invalid(exitcode.Say("it has %d cells and the header has %d", len(cells), width), "")
		}
		pair, err := comparison.add(cells[at[0]], cells[at[1]], cells[at[2]], cells[at[3]])
		if err == nil {
			pair.Same, pair.Evaluated = pair.Measure >= relatednessMin, pair.Evaluated && pair.Amount >= float64(minSites)
		}
		return err
	})
	if err == nil && width == 0 {
		err = invalid(exitcode.Say("it is empty"), "give the file of somalier relate that ends in .pairs.tsv, which has a header")
	}
	return comparison, err
}

func ReadNGSCheckMate(r io.Reader) (Comparison, error) {
	comparison := Comparison{
		Source: "ngscheckmate", Measure: "correlation", Amount: "depth",
		TooLittle: "a mean depth of 0.5 or less",
	}
	samples := map[string]bool{}
	err := eachLine(r, func(line string) error {
		cells := strings.Split(line, "\t")
		if len(cells) != 5 {
			return invalid(exitcode.Say("it has %d cells, not a sample, matched or unmatched, a sample, a correlation and a depth", len(cells)),
				"give the file of NGSCheckMate that ends in _all.txt")
		}
		seen := strings.TrimSpace(cells[1])
		if seen != "matched" && seen != "unmatched" {
			return invalid(exitcode.Say("its second cell is %q, not matched or unmatched", seen), "give the file of NGSCheckMate that ends in _all.txt")
		}
		pair, err := comparison.add(sampleOfVCF(cells[0]), sampleOfVCF(cells[2]), cells[3], cells[4])
		if err == nil {
			pair.Same, pair.Evaluated = seen == "matched", pair.Evaluated && pair.Amount > lowestDepth
			samples[pair.Samples[0]], samples[pair.Samples[1]] = true, true
		}
		return err
	})
	if every := len(samples) * (len(samples) - 1) / 2; err == nil && len(comparison.Pairs) != every {
		err = invalid(exitcode.Say("it has %d of the %d pairs of its %d samples", len(comparison.Pairs), every, len(samples)),
			"give the file of NGSCheckMate that ends in _all.txt, which has every pair")
	}
	return comparison, err
}

func sampleOfVCF(name string) string {
	sample, _, _ := strings.Cut(strings.TrimSpace(name), ".vcf")
	return strings.TrimSuffix(sample, ".ngscheckmate")
}

func (c *Comparison) add(first, second, measure, amount string) (*Pair, error) {
	if first == "" || second == "" {
		return nil, invalid(exitcode.Say("a sample has no name"), "")
	}
	pair := Pair{Samples: [2]string{first, second}}
	var isNumber bool
	pair.Measure, pair.Evaluated = decimal(measure)
	pair.Amount, isNumber = decimal(amount)
	if !isNumber || !pair.Evaluated && !divisionByZero.MatchString(measure) {
		return nil, invalid(exitcode.Say("the %s %q and the %s %q must be numbers", exitcode.Public(c.Measure), measure, exitcode.Public(c.Amount), amount), "")
	}
	c.Pairs = append(c.Pairs, pair)
	return &c.Pairs[len(c.Pairs)-1], nil
}

func ReadGroups(r io.Reader) ([][]string, error) {
	var groups [][]string
	err := eachLine(r, func(line string) error {
		names, expected, hasExpected := strings.Cut(line, "\t")
		if hasExpected {
			relatedness, isNumber := decimal(expected)
			if !isNumber || relatedness < 0 || relatedness > 1 {
				return invalid(exitcode.Say("%q is not a relatedness, from 0 to 1", expected), "each line is SAMPLE,SAMPLE,... of one individual")
			}
			if relatedness < OneIndividual {
				return nil
			}
		}
		group := strings.Split(names, ",")
		if slices.Contains(group, "") {
			return invalid(exitcode.Say("a sample has no name"), "each line is SAMPLE,SAMPLE,... of one individual")
		}
		groups = append(groups, group)
		return nil
	})
	return groups, err
}

func eachLine(r io.Reader, visit func(line string) error) error {
	lines := bufio.NewScanner(r)
	number := 0
	for lines.Scan() {
		number++
		line := strings.TrimSpace(lines.Text())
		if line == "" {
			continue
		}
		if !utf8.ValidString(line) {
			return invalid(exitcode.Say("line %d is not UTF-8 text", number), "")
		}
		if err := visit(line); err != nil {
			return exitcode.In(exitcode.Say("line %d", number), err)
		}
	}
	if errors.Is(lines.Err(), bufio.ErrTooLong) {
		return invalid(exitcode.Say("line %d is too long", number+1), "")
	}
	return lines.Err()
}

func decimal(text string) (float64, bool) {
	value, err := db.Coerce(db.Column{Affinity: "REAL"}, db.Value{Raw: strings.TrimSpace(text)})
	number, isNumber := value.(float64)
	return number, err == nil && isNumber
}

func invalid(message exitcode.Text, context exitcode.Public) *exitcode.Error {
	return exitcode.New(exitcode.File, exitcode.CodeInvalidFormat, message, context)
}
