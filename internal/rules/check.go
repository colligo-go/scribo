package rules

import (
	"math/big"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

const inputPrefix = "input."

type Rule struct {
	Table string
	Check string
	Line  int
	Field string
	Other string
	Input string
	Min   string
	Max   string
}

func (r Rule) Fields() []string {
	if r.Other != "" {
		return []string{r.Field, r.Other}
	}
	return []string{r.Field}
}

func parseCheck(text string) (Rule, string) {
	left, rest, problem := name(text)
	if problem != "" {
		return Rule{}, problem
	}
	if left.input {
		return Rule{}, "the inputs go on the right side"
	}
	rule := Rule{Field: left.text}
	rest = strings.TrimLeft(rest, " \t")
	if bound, ok := strings.CutPrefix(rest, "<="); ok {
		right, rest, problem := name(bound)
		if problem != "" {
			return Rule{}, problem
		}
		if strings.Trim(rest, " \t") != "" {
			return Rule{}, "text after " + right.text
		}
		if _, isNumber := number(db.Value{Raw: right.text}); isNumber && !right.quoted {
			return Rule{}, "a limit that is a number goes in an interval: FIELD in [MIN, MAX]"
		}
		switch {
		case !right.input:
			rule.Other = right.text
		case right.text == "input.reads" || right.text == "input.bases":
			rule.Input = strings.TrimPrefix(right.text, inputPrefix)
		default:
			return Rule{}, right.text + " is not known: the inputs have input.reads and input.bases"
		}
		if rule.Other == rule.Field {
			return Rule{}, "it compares a field with itself"
		}
		rule.Check = quoted(rule.Field) + " <= " + right.canonical()
		return rule, ""
	}

	interval, ok := strings.CutPrefix(rest, "in")
	interval = strings.Trim(interval, " \t")
	if !ok || !strings.HasPrefix(interval, "[") || !strings.HasSuffix(interval, "]") {
		return Rule{}, "it is none of the known rules"
	}
	minimum, maximum, ok := strings.Cut(interval[1:len(interval)-1], ",")
	low, lowOK := number(db.Value{Raw: strings.Trim(minimum, " \t")})
	high, highOK := number(db.Value{Raw: strings.Trim(maximum, " \t")})
	if !ok || !lowOK || !highOK {
		return Rule{}, "an interval has two numbers"
	}
	if low.exact.Cmp(high.exact) > 0 {
		return Rule{}, "the interval is empty: " + low.text + " is greater than " + high.text
	}
	rule.Min, rule.Max = low.text, high.text
	rule.Check = quoted(rule.Field) + " in [" + rule.Min + ", " + rule.Max + "]"
	return rule, ""
}

type operand struct {
	text   string
	quoted bool
	input  bool
}

func (o operand) canonical() string {
	if o.input {
		return o.text
	}
	return quoted(o.text)
}

const notInName = " \t<>=[],\""

func name(text string) (operand, string, string) {
	text = strings.TrimLeft(text, " \t")
	if !strings.HasPrefix(text, `"`) {
		end := strings.IndexAny(text, notInName)
		if end < 0 {
			end = len(text)
		}
		if end == 0 {
			return operand{}, "", "a field name is missing"
		}
		return operand{text: text[:end], input: strings.HasPrefix(text, inputPrefix)}, text[end:], ""
	}
	var out strings.Builder
	for i := 1; i < len(text); i++ {
		if text[i] != '"' {
			out.WriteByte(text[i])
			continue
		}
		if i+1 < len(text) && text[i+1] == '"' {
			out.WriteByte('"')
			i++
			continue
		}
		if out.Len() == 0 {
			return operand{}, "", "a field name is empty"
		}
		return operand{text: out.String(), quoted: true}, text[i+1:], ""
	}
	return operand{}, "", "a field name has no closing quote"
}

func quoted(field string) string {
	_, isNumber := number(db.Value{Raw: field})
	if strings.ContainsAny(field, notInName) || strings.HasPrefix(field, inputPrefix) || isNumber {
		return `"` + strings.ReplaceAll(field, `"`, `""`) + `"`
	}
	return field
}

type quantity struct {
	text  string
	exact *big.Rat
}

var numericColumn = db.Column{DeclaredType: "NUMERIC", Affinity: "NUMERIC", Declared: true}

func number(value db.Value) (quantity, bool) {
	if value.IsNull {
		return quantity{}, false
	}
	bound, err := db.Coerce(numericColumn, value)
	if err != nil {
		return quantity{}, false
	}
	exact := new(big.Rat)
	switch v := bound.(type) {
	case int64:
		exact.SetInt64(v)
	case float64:
		exact.SetFloat64(v)
	}
	rendered, err := db.Render(bound)
	return quantity{text: rendered.Raw, exact: exact}, err == nil
}

type Inputs struct {
	Reads       int64
	Bases       int64
	Unavailable exitcode.Text
}

type Outcome struct {
	Violated    bool
	Below       bool
	Unavailable exitcode.Text
	Value       string
	Limit       string
}

func (r Rule) Evaluate(row db.Row, inputs Inputs) Outcome {
	if row[r.Field].IsNull {
		return Outcome{}
	}
	value, ok := number(row[r.Field])
	if !ok {
		return Outcome{Unavailable: notANumber(r.Field)}
	}
	switch {
	case r.Input != "":
		if !inputs.Unavailable.IsZero() {
			return Outcome{Unavailable: inputs.Unavailable}
		}
		total := inputs.Reads
		if r.Input == "bases" {
			total = inputs.Bases
		}
		return atMost(value, quantity{text: big.NewInt(total).String(), exact: new(big.Rat).SetInt64(total)})
	case r.Other != "":
		if row[r.Other].IsNull {
			return Outcome{Unavailable: exitcode.Say("%s is NULL", exitcode.Public(r.Other))}
		}
		limit, ok := number(row[r.Other])
		if !ok {
			return Outcome{Unavailable: notANumber(r.Other)}
		}
		return atMost(value, limit)
	}
	low, _ := number(db.Value{Raw: r.Min})
	high, _ := number(db.Value{Raw: r.Max})
	if value.exact.Cmp(low.exact) < 0 {
		return Outcome{Violated: true, Below: true, Value: value.text, Limit: low.text}
	}
	return atMost(value, high)
}

func notANumber(field string) exitcode.Text {
	return exitcode.Say("%s does not hold a number", exitcode.Public(field))
}

func atMost(value, limit quantity) Outcome {
	return Outcome{Violated: value.exact.Cmp(limit.exact) > 0, Value: value.text, Limit: limit.text}
}
