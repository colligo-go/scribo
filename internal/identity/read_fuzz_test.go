package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func requireTypedError(t *testing.T, err error) {
	t.Helper()
	var domain *exitcode.Error
	if err != nil && !errors.As(err, &domain) {
		t.Fatalf("error %v is not an *exitcode.Error", err)
	}
}

func requireReadable(t *testing.T, comparison Comparison, groups [][]string) {
	t.Helper()
	for _, pair := range comparison.Pairs {
		if pair.Samples[0] == "" || pair.Samples[1] == "" || math.IsNaN(pair.Measure) || math.IsInf(pair.Measure, 0) || math.IsNaN(pair.Amount) || math.IsInf(pair.Amount, 0) {
			t.Fatalf("pair %+v was read", pair)
		}
	}
	judged, err := Judge(db.Study{}, comparison, groups)
	requireTypedError(t, err)
	if err != nil {
		return
	}
	for _, sample := range judged.Samples() {
		word, err := judged.Word(sample, "")
		requireTypedError(t, err)
		if word.Stands || (word.Signal != "") != judged.Speaks(sample) || word.Signal != "" && !json.Valid([]byte(word.Detail)) {
			t.Fatalf("word on %q = %+v, speaks %v", sample, word, judged.Speaks(sample))
		}
	}
}

func FuzzReadSomalier(f *testing.F) {
	for _, name := range []string{"pairs.tsv", "no-coverage.pairs.tsv"} {
		content, err := os.ReadFile("../../testdata/somalier/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(content[:4000], "sample_1004,sample_1005\nCPG13045,CPG68692\t1")
	}
	f.Add([]byte("sample_a\tsample_b\trelatedness\tn\na\tb\t0.9\t500\nb\ta\t0\t500\n"), "a,b")
	f.Fuzz(func(t *testing.T, content []byte, groups string) {
		comparison, err := ReadSomalier(bytes.NewReader(content), OneIndividual, 400)
		requireTypedError(t, err)
		declared, groupsErr := ReadGroups(strings.NewReader(groups))
		if err == nil && groupsErr == nil {
			requireReadable(t, comparison, declared)
		}
	})
}

func FuzzReadNGSCheckMate(f *testing.F) {
	f.Add([]byte("a.vcf\tmatched\tb.vcf\t0.98\t23.5\na.vcf\tunmatched\tc.vcf\t0.1\t0.5\nb.vcf\tunmatched\tc.vcf\tnan\t9\n"), "a,b")
	f.Add([]byte("a.ngscheckmate.vcf\tmatched\t b \t 1 \t 20\r\n"), "a\t0.9")
	f.Fuzz(func(t *testing.T, content []byte, groups string) {
		comparison, err := ReadNGSCheckMate(bytes.NewReader(content))
		requireTypedError(t, err)
		declared, groupsErr := ReadGroups(strings.NewReader(groups))
		if err == nil && groupsErr == nil {
			requireReadable(t, comparison, declared)
		}
	})
}

func FuzzReadGroups(f *testing.F) {
	for _, seed := range []string{"", "a,b\nb,c\n", "a,b\t0.48\n", "a,b\t1\r\n\n", "a,,b", "a\tb\tc", ",", "\xff"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		groups, err := ReadGroups(strings.NewReader(text))
		requireTypedError(t, err)
		if err != nil {
			return
		}
		individuals := individualsOf(groups)
		for _, group := range groups {
			for _, sample := range group {
				if sample == "" || strings.ContainsAny(sample, ",\t\n") || individuals[sample] != individuals[group[0]] {
					t.Fatalf("%q: group %q, individuals %v", text, group, individuals)
				}
			}
		}
	})
}
