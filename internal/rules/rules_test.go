package rules

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

const example = `# the reads that come out are never more than the ones that went in
[[rule]]
table = "rnaseq_qc"
check = "Mapped_Reads <= input.reads"

[[ rule ]] # another
check="Assigned_Reads<=Mapped_Reads"	# order does not matter
table = 'rnaseq_qc'
[[rule]]
table = "rnaseq_qc"
check = "Alignment_Rate in [0, 100.0]"
[[rule]]
table = "fastp \"qc\""
check = '"a <= ""b""" <= input.bases'
[[rule]]
table = "star"
check = "STAR.uniquely_mapped in [ -1.50 , 1e3 ]"
`

func TestParse(t *testing.T) {
	want := []Rule{
		{Table: "rnaseq_qc", Line: 2, Check: "Mapped_Reads <= input.reads", Field: "Mapped_Reads", Input: "reads"},
		{Table: "rnaseq_qc", Line: 6, Check: "Assigned_Reads <= Mapped_Reads", Field: "Assigned_Reads", Other: "Mapped_Reads"},
		{Table: "rnaseq_qc", Line: 9, Check: "Alignment_Rate in [0, 100]", Field: "Alignment_Rate", Min: "0", Max: "100"},
		{Table: `fastp "qc"`, Line: 12, Check: `"a <= ""b""" <= input.bases`, Field: `a <= "b"`, Input: "bases"},
		{Table: "star", Line: 15, Check: "STAR.uniquely_mapped in [-1.5, 1000]", Field: "STAR.uniquely_mapped", Min: "-1.5", Max: "1000"},
	}
	for name, content := range map[string]string{
		"LF": example, "CRLF": strings.ReplaceAll(example, "\n", "\r\n"), "no final newline": strings.TrimSuffix(example, "\n"),
	} {
		got, err := Parse([]byte(content))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: %d rules, want %d", name, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: rule %d = %+v\nwant %+v", name, i, got[i], want[i])
			}
		}
	}
	for _, empty := range []string{"", "# nothing yet\n\n"} {
		if got, err := Parse([]byte(empty)); len(got) != 0 || err != nil {
			t.Errorf("Parse(%q) = %v, %v", empty, got, err)
		}
	}
}

func TestParseRefusals(t *testing.T) {
	rule := func(check string) string { return "[[rule]]\ntable = 'qc'\ncheck = '" + check + "'\n" }
	tests := []struct{ name, content, want string }{
		{"not UTF-8", "[[rule]]\ntable = '\xff'", "not valid UTF-8"},
		{"one bracket", "[rule]", `line 1: only [[rule]] is known here, not "[rule]"`},
		{"another table", "\n[[rules]]", "line 2: only [[rule]] is known here"},
		{"text after the header", "[[rule]] x", "line 1: only [[rule]] is known here"},
		{"outside a rule", `table = "qc"`, "line 1: table is outside a rule"},
		{"another key", "[[rule]]\nseverity = 'x'", `line 2: a rule has no "severity"`},
		{"twice", "[[rule]]\ntable = 'a'\ntable = 'b'", "line 3: table is given twice"},
		{"no table", "\n[[rule]]\ncheck = 'a <= b'", "line 2: the rule has no table"},
		{"no check", "[[rule]]\ntable = 'a'", "line 1: the rule has no check"},
		{"not a string", "[[rule]]\ntable = 3", "line 2: the value of table must be a string in quotes"},
		{"no value", "[[rule]]\ntable =", "line 2: the value of table must be a string in quotes"},
		{"no closing quote", "[[rule]]\ntable = \"a\\\"", "line 2: the string of table has no closing quote"},
		{"text after a string", "[[rule]]\ntable = 'a' b", "line 2: text after the string of table"},
		{"control character", "[[rule]]\ntable = 'a\x01'", "line 2: the string of table holds a control character"},
		{"another escape", "[[rule]]\ntable = \"a\\n\"", `line 2: only \" and \\ are escapes here`},
		{"not an assignment", "[[rule]]\nqc", `line 2: "qc" is not an assignment`},
		{"no key", "[[rule]]\n= 'a'", "is not an assignment"},
		{"nothing known", rule("a < b"), `line 1: check "a < b": it is none of the known rules`},
		{"only a field", rule("a"), "it is none of the known rules"},
		{"no field", rule("<= b"), "a field name is missing"},
		{"no limit", rule("a <="), "a field name is missing"},
		{"empty name", rule(`"" <= b`), "a field name is empty"},
		{"open name", rule(`"a <= b`), "a field name has no closing quote"},
		{"two limits", rule("a <= b <= c"), "text after b"},
		{"itself", rule("a <= a"), "it compares a field with itself"},
		{"a number", rule("a <= 100"), "goes in an interval"},
		{"input on the left", rule("input.reads <= a"), "the inputs go on the right side"},
		{"another input", rule("a <= input.length"), "input.length is not known"},
		{"one number", rule("a in [0]"), "an interval has two numbers"},
		{"three numbers", rule("a in [0, 1, 2]"), "an interval has two numbers"},
		{"not numbers", rule("a in [zero, one]"), "an interval has two numbers"},
		{"not finite", rule("a in [0, 1e999999999]"), "an interval has two numbers"},
		{"NaN", rule("a in [NaN, 1]"), "an interval has two numbers"},
		{"open interval", rule("a in [0, 1"), "it is none of the known rules"},
		{"empty interval", rule("a in [2, 1]"), "the interval is empty: 2 is greater than 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.content))
			var domain *exitcode.Error
			if !errors.As(err, &domain) || domain.Status != exitcode.File || domain.Code != "invalid_rules" || !strings.Contains(domain.Message.Shown(), tt.want) {
				t.Errorf("error = %v, want invalid_rules with %q", err, tt.want)
			}
		})
	}
}

func told(outcome Outcome) string {
	return fmt.Sprintf("violated %t, below %t, value %q, limit %q, unavailable %q",
		outcome.Violated, outcome.Below, outcome.Value, outcome.Limit, outcome.Unavailable.Shown())
}

func TestEvaluate(t *testing.T) {
	inputs, noFastq := Inputs{Reads: 80, Bases: 4000}, exitcode.Say("no FASTQ")
	null := db.Value{IsNull: true}
	tests := []struct {
		name, check, value string
		other              db.Value
		inputs             Inputs
		want               Outcome
	}{
		{"equal to the reads", "a <= input.reads", "80", null, inputs, Outcome{Value: "80", Limit: "80"}},
		{"above the reads", "a <= input.reads", "81", null, inputs, Outcome{Violated: true, Value: "81", Limit: "80"}},
		{"bases", "a <= input.bases", "81", null, inputs, Outcome{Value: "81", Limit: "4000"}},
		{"above the bases", "a <= input.bases", "4000.5", null, inputs, Outcome{Violated: true, Value: "4000.5", Limit: "4000"}},
		{"no inputs", "a <= input.reads", "1", null, Inputs{Unavailable: noFastq}, Outcome{Unavailable: noFastq}},
		{"another field", "a <= b", "3", db.Value{Raw: "10"}, inputs, Outcome{Value: "3", Limit: "10"}},
		{"above another field", "a <= b", "10", db.Value{Raw: "9.5"}, inputs, Outcome{Violated: true, Value: "10", Limit: "9.5"}},
		{"beyond a float", "a <= b", "9007199254740993", db.Value{Raw: "9007199254740992"}, inputs, Outcome{Violated: true, Value: "9007199254740993", Limit: "9007199254740992"}},
		{"the other is NULL", "a <= b", "1", null, inputs, Outcome{Unavailable: exitcode.Say("b is NULL")}},
		{"the other is text", "a <= b", "1", db.Value{Raw: "NA"}, inputs, Outcome{Unavailable: exitcode.Say("b does not hold a number")}},
		{"text", "a <= b", "NA", db.Value{Raw: "1"}, inputs, Outcome{Unavailable: exitcode.Say("a does not hold a number")}},
		{"infinite", "a <= b", "+Inf", db.Value{Raw: "1"}, inputs, Outcome{Unavailable: exitcode.Say("a does not hold a number")}},
		{"lowest", "a in [0.1, 100]", "0.1", null, inputs, Outcome{Value: "0.1", Limit: "100"}},
		{"highest", "a in [0, 100]", "100", null, inputs, Outcome{Value: "100", Limit: "100"}},
		{"below", "a in [0, 100]", "-0.5", null, inputs, Outcome{Violated: true, Below: true, Value: "-0.5", Limit: "0"}},
		{"above", "a in [0, 100]", "100.1", null, inputs, Outcome{Violated: true, Value: "100.1", Limit: "100"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rule, problem := parseCheck(tt.check)
			if problem != "" {
				t.Fatal(problem)
			}
			if got := told(rule.Evaluate(db.Row{"a": {Raw: tt.value}, "b": tt.other}, tt.inputs)); got != told(tt.want) {
				t.Errorf("Evaluate = %s, want %s", got, told(tt.want))
			}
			if got := told(rule.Evaluate(db.Row{"a": null, "b": tt.other}, tt.inputs)); got != told(Outcome{}) {
				t.Errorf("Evaluate of a NULL = %s, want nothing to say", got)
			}
		})
	}
}

func TestHashIsOfWhatTheRulesSay(t *testing.T) {
	hash := func(content string) string {
		parsed, err := Parse([]byte(content))
		if err != nil {
			t.Fatal(err)
		}
		sum, err := Hash(parsed)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	const one, two = "[[rule]]\ntable = 'qc'\ncheck = 'a <= b'\n", "[[rule]]\ntable = 'qc'\ncheck = 'a in [0, 1]'\n"
	if got := hash(one + two); got != hash("# comment\n"+two+one+strings.Replace(two, "[0, 1]", "[0.0,1]", 1)) {
		t.Error("order, comments, repetition or spelling change the hash")
	}
	if hash(one) == hash(two) || hash(one) == hash(strings.Replace(one, "qc", "qd", 1)) {
		t.Error("different rules have the same hash")
	}
	if got := hash(""); got != "" {
		t.Errorf("no rules = %q, want no hash", got)
	}
	if got, want := hash(one), "7f35f29fdfae99cf7c6518e880a210b80ac9740515a7e79a60530bfd6d349072"; got != want {
		t.Errorf("hash = %s, want %s: it is stored for good in tool_runs", got, want)
	}
}

func FuzzParseRules(f *testing.F) {
	for _, seed := range []string{example, "", "[[rule]]", "[[rule]]\ntable='a'\ncheck='\"\"\"\" <= b'", "[[rule]]\ntable=\"\\\\\"\ncheck=\"a in [1,2]\"", "= ''", "a=\"\\"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		parsed, err := Parse([]byte(content))
		if err != nil {
			var domain *exitcode.Error
			if !errors.As(err, &domain) || domain.Code != "invalid_rules" {
				t.Fatalf("%q: error %v is not invalid_rules", content, err)
			}
			return
		}
		for _, rule := range parsed {
			again, problem := parseCheck(rule.Check)
			again.Table, again.Line = rule.Table, rule.Line
			if problem != "" || again != rule {
				t.Fatalf("%q: check %q reads back as %+v, %s, want %+v", content, rule.Check, again, problem, rule)
			}
		}
	})
}
