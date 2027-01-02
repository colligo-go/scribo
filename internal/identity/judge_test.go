package identity

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func compared(t *testing.T, rows ...string) Comparison {
	t.Helper()
	comparison, err := somalier(strings.NewReader("#sample_a\tsample_b\trelatedness\tn\n" + strings.ReplaceAll(strings.Join(rows, "\n"), " ", "\t")))
	if err != nil {
		t.Fatal(err)
	}
	return comparison
}

func judged(t *testing.T, groups string, rows ...string) Judgement {
	t.Helper()
	return judgedIn(t, db.Study{}, groups, rows...)
}

func judgedIn(t *testing.T, study db.Study, groups string, rows ...string) Judgement {
	t.Helper()
	declared, err := ReadGroups(strings.NewReader(strings.ReplaceAll(groups, " ", "\n")))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Judge(study, compared(t, rows...), declared)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func names(pairs []Pair) string {
	var all []string
	for _, pair := range pairs {
		all = append(all, pair.Samples[0]+"-"+pair.Samples[1])
	}
	return strings.Join(all, " ")
}

func TestJudgeTellsASwap(t *testing.T) {
	for _, tt := range []struct {
		name, groups  string
		rows          []string
		contradicting string
		speaking      string
	}{
		{"as declared", "a1,a2 b1,b2", []string{"a1 a2 0.99 9000", "a1 b1 0.01 9000", "a1 b2 0.01 9000", "a2 b1 0.01 9000", "a2 b2 0.01 9000", "b1 b2 0.99 9000"}, "", "a1 a2 b1 b2"},
		{"a2 and b1 swapped", "a1,a2 b1,b2", []string{"a1 a2 0.01 9000", "a1 b1 0.99 9000", "a1 b2 0.01 9000", "a2 b1 0.01 9000", "a2 b2 0.99 9000", "b1 b2 0.01 9000"}, "a1-a2 a1-b1 a2-b2 b1-b2", "a1 a2 b1 b2"},
		{"one tube loaded twice", "", []string{"a1 b1 0.99 9000", "a1 c1 0.01 9000", "b1 c1 0.01 9000"}, "a1-b1", "a1 b1"},
		{"brothers", "", []string{"a1 b1 0.52 9000"}, "", ""},
		{"two samples swapped of two individuals with one each", "", []string{"a1 b1 0.01 9000"}, "", ""},
		{"nothing to see", "a1,a2", []string{"a1 a2 0 10", "a1 b1 0.99 399"}, "", ""},
		{"declared in two lines", "a1,a2 a3,a2", []string{"a1 a2 0.99 9000", "a2 a3 0.99 9000", "a1 a3 0.99 9000"}, "", "a1 a2 a3"},
	} {
		got := judged(t, tt.groups, tt.rows...)
		var speaking []string
		for _, sample := range got.Samples() {
			if got.Speaks(sample) {
				speaking = append(speaking, sample)
			}
		}
		if names(got.Contradictions) != tt.contradicting || strings.Join(speaking, " ") != tt.speaking {
			t.Errorf("%s: contradicting %q, speaking %q\nwant %q, %q", tt.name, names(got.Contradictions), speaking, tt.contradicting, tt.speaking)
		}
	}
}

func TestIndividualsJoinTheLinesThatShareASample(t *testing.T) {
	got := individualsOf([][]string{{"a", "b"}, {"c", "d"}, {"e"}, {"d", "x"}, {"b", "x"}, {"f", "f"}})
	for _, same := range []string{"b", "c", "d", "x"} {
		if got[same] != got["a"] {
			t.Errorf("%s is not of the individual of a: %v", same, got)
		}
	}
	if got["e"] == got["a"] || got["f"] == got["a"] || got["e"] == got["f"] || len(got) != 7 {
		t.Errorf("individuals = %v", got)
	}
}

func TestJudgeOfTheRealFile(t *testing.T) {
	comparison, err := somalier(fixture(t, "pairs.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := ReadGroups(fixture(t, "groups.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	for groups, want := range map[string]string{"declared": "", "none": "sample_1046-duplicate-sample_1046", "wrong": "sample_1046-duplicate-sample_1046 sample_1046-sample_1047"} {
		lines := map[string][][]string{"declared": declared, "none": nil, "wrong": {{"sample_1047", "sample_1046"}}}[groups]
		got, err := Judge(db.Study{}, comparison, lines)
		if err != nil || names(got.Contradictions) != want || len(got.Unevaluated) != 0 {
			t.Errorf("%s: contradictions %q, %d not evaluated, %v, want %q", groups, names(got.Contradictions), len(got.Unevaluated), err, want)
		}
	}
}

func TestJudgeSaysWhatWasNotCompared(t *testing.T) {
	got := judged(t, "a,b c,d gone alone,away", "a b 0 3", "a c 0.01 9000", "b c 0.01 100", "c d 0.99 9000", "d e 0 0", "a d 0.1 9000")
	if names(got.Unevaluated) != "a-b b-c d-e" || strings.Join(got.Absent, " ") != "alone away gone" {
		t.Errorf("not evaluated %q, absent %q", names(got.Unevaluated), got.Absent)
	}
	if want := "declared the same individual: a and b; with no pair evaluated: b, e"; got.Unseen().Shown() != want {
		t.Errorf("Unseen = %q, want %q", got.Unseen().Shown(), want)
	}
	if got := judged(t, "", "a b 0 3", "a c 0 9000", "b c 0 9000"); got.Unseen().Shown() != "" {
		t.Errorf("Unseen = %q, want nothing to add", got.Unseen().Shown())
	}
}

func TestJudgeRefusesAFileThatCannotBeWhole(t *testing.T) {
	for _, tt := range []struct {
		groups string
		rows   []string
		want   string
	}{
		{"", []string{"a a 1 9000"}, "it compares a with itself"},
		{"", []string{"a b 1 9000", "b a 1 9000"}, "it compares a and b twice"},
		{"b,x,a", []string{"a c 0.1 9000", "b c 0.1 9000"}, "it does not compare a and b, which are declared the same individual"},
	} {
		groups, err := ReadGroups(strings.NewReader(tt.groups))
		if err != nil {
			t.Fatal(err)
		}
		_, err = Judge(db.Study{}, compared(t, tt.rows...), groups)
		var domain *exitcode.Error
		if !errors.As(err, &domain) || domain.Code != exitcode.CodeInvalidFormat || domain.Message.Shown() != tt.want {
			t.Errorf("%v: %v, want %q", tt.rows, err, tt.want)
		}
	}
}

func TestDescribeSaysWhatWasDeclaredAndWhatWasSeen(t *testing.T) {
	got := judged(t, "a,b", "a b 0.012 9012", "a c 0.990 16000", "b c -0.000 500")
	want := []string{
		"a and b are declared the same individual, and somalier sees two: relatedness 0.012, sites 9012",
		"a and c are declared different individuals, and somalier sees one: relatedness 0.99, sites 16000",
	}
	var described []string
	for _, pair := range got.Contradictions {
		described = append(described, got.Describe(pair).Shown())
	}
	if !slices.Equal(described, want) {
		t.Errorf("described %q\nwant %q", described, want)
	}
}

const limits = `"min_sites":400,"pairs":[%s],"relatedness_min":0.8`

func detail(entries ...string) string {
	return "{" + fmt.Sprintf(limits, strings.Join(entries, ",")) + "}"
}

func TestWordTakesAMismatchBackOnlyWithTheSamePairs(t *testing.T) {
	const (
		withB    = `{"declared":"same","relatedness":0.01,"sample":"b","sites":9000}`
		withBNow = `{"declared":"same","relatedness":0.99,"sample":"b","sites":9000}`
		withC    = `{"declared":"different","relatedness":0.99,"sample":"c","sites":9000}`
		withCNow = `{"declared":"different","relatedness":-0.02,"sample":"c","sites":9000}`
		foreign  = `{"declared":"different","kept":[1,"<&>"],"relatedness":0.990,"sample":"c","sites":9000}`
	)
	for _, tt := range []struct {
		name, groups string
		rows         []string
		before       string
		want         Word
	}{
		{"nothing compared before, one individual by himself", "", []string{"a c 0.01 9000"}, "", Word{}},
		{"a partner agrees", "a,b", []string{"a b 0.99 9000", "a c 0.01 9000", "b c 0.01 9000"}, "", Word{Signal: db.SignalIdentityConfirmed, Detail: detail(withBNow)}},
		{"a pair contradicts", "a,b", []string{"a b 0.01 9000", "a c 0.99 9000"}, "", Word{Signal: db.SignalIdentityMismatch, Detail: detail(withB, withC)}},
		{"a partner agrees and another pair contradicts", "a,b", []string{"a b 0.99 9000", "a c 0.99 9000"}, "", Word{Signal: db.SignalIdentityMismatch, Detail: detail(withC)}},

		{"the pair is right now", "a,b", []string{"a b 0.99 9000"}, detail(withB), Word{Signal: db.SignalIdentityConfirmed, Detail: detail(withBNow)}},
		{"the pair of others is right now", "", []string{"a c -0.02 9000"}, detail(withC), Word{Signal: db.SignalIdentityConfirmed, Detail: detail(withCNow)}},
		{"both are right now", "a,b", []string{"a b 0.99 9000", "a c -0.02 9000"}, detail(withB, withC), Word{Signal: db.SignalIdentityConfirmed, Detail: detail(withBNow, withCNow)}},
		{"the declaration was wrong", "a,c", []string{"a c 0.99 9000"}, detail(withC),
			Word{Signal: db.SignalIdentityConfirmed, Detail: detail(strings.Replace(withC, "different", "same", 1))}},

		{"the pair is not in the file", "a,b", []string{"a b 0.99 9000"}, detail(withC), Word{Stands: true}},
		{"the pair has too little data", "a,b", []string{"a b 0.99 9000", "a c 0.01 10"}, detail(withC), Word{Stands: true}},
		{"one of two pairs is right now", "a,b", []string{"a b 0.99 9000"}, detail(withB, withC), Word{Stands: true}},
		{"another pair contradicts now", "a,b", []string{"a b 0.01 9000"}, detail(foreign),
			Word{Signal: db.SignalIdentityMismatch, Detail: detail(foreign, withB)}},
		{"the same pair contradicts again", "a,b", []string{"a b 0.01 9000"}, detail(withB), Word{Signal: db.SignalIdentityMismatch, Detail: detail(withB)}},

		{"a detail without pairs", "a,b", []string{"a b 0.99 9000"}, "{}", Word{Stands: true}},
		{"a detail that is no JSON", "a,b", []string{"a b 0.99 9000"}, "by hand", Word{Stands: true}},
		{"a pair without a sample", "a,b", []string{"a b 0.99 9000"}, `{"pairs":[{"sample":7}]}`, Word{Stands: true}},
	} {
		got, err := judged(t, tt.groups, tt.rows...).Word("a", tt.before)
		if err != nil || got != tt.want {
			t.Errorf("%s:\n%+v, %v\nwant\n%+v", tt.name, got, err, tt.want)
		}
	}
}

func TestWordInARestrictedStudyHasItsIdsAndFollowsThem(t *testing.T) {
	study := db.NewStudy([]byte("restricted"), make([]byte, 32))
	word := func(before string, rows ...string) Word {
		t.Helper()
		got, err := judgedIn(t, study, "", rows...).Word("patient-7", before)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	entry := func(sample, relatedness string) string {
		return `{"declared":"different","relatedness":` + relatedness + `,"sample":"` + study.Name(sample) + `","sites":9000}`
	}

	swapped := word("", "patient-7 patient-8 0.99 9000", "patient-7 patient-9 0.01 9000")
	if want := (Word{Signal: db.SignalIdentityMismatch, Detail: detail(entry("patient-8", "0.99"))}); swapped != want {
		t.Errorf("%+v, want %+v", swapped, want)
	}
	if got, want := word(swapped.Detail, "patient-7 patient-9 0.99 9000"), (Word{Signal: db.SignalIdentityMismatch,
		Detail: detail(entry("patient-8", "0.99"), entry("patient-9", "0.99"))}); got != want {
		t.Errorf("beside another contradiction: %+v, want %+v", got, want)
	}
	if got := word(swapped.Detail, "patient-7 patient-9 0.01 9000"); got != (Word{Stands: true}) {
		t.Errorf("without the pair: %+v, want the mismatch to stand", got)
	}
	if got, want := word(swapped.Detail, "patient-7 patient-8 0.01 9000"), (Word{Signal: db.SignalIdentityConfirmed, Detail: detail(entry("patient-8", "0.01"))}); got != want {
		t.Errorf("with the pair right: %+v, want %+v", got, want)
	}
}

func TestWordOfNGSCheckMateHasItsOwnNumbers(t *testing.T) {
	comparison, err := ReadNGSCheckMate(strings.NewReader("a.vcf\tunmatched\tb.vcf\t0.2310\t23.5\n"))
	if err != nil {
		t.Fatal(err)
	}
	judged, err := Judge(db.Study{}, comparison, [][]string{{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := judged.Word("b", "")
	if want := (Word{Signal: db.SignalIdentityMismatch, Detail: `{"pairs":[{"correlation":0.231,"declared":"same","depth":23.5,"sample":"a"}]}`}); err != nil || got != want {
		t.Errorf("%+v, %v, want %+v", got, err, want)
	}
}
