package identity

import (
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/colligo-go/scribo/internal/exitcode"
)

func somalier(r io.Reader) (Comparison, error) { return ReadSomalier(r, OneIndividual, 400) }

func fixture(t *testing.T, name string) io.Reader {
	t.Helper()
	content, err := os.ReadFile("../../testdata/somalier/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReader(string(content))
}

func TestReadSomalierOfTwoVersions(t *testing.T) {
	for _, tt := range []struct {
		name                      string
		pairs, evaluated, matched int
		first                     Pair
	}{
		{"pairs.tsv", 561, 561, 1, Pair{Samples: [2]string{"sample_1004", "sample_1005"}, Measure: 0.479, Amount: 16027, Evaluated: true}},
		{"no-coverage.pairs.tsv", 1378, 1326, 0, Pair{Samples: [2]string{"CPG13045", "CPG68692"}, Measure: -0.159, Amount: 16211, Evaluated: true}},
	} {
		got, err := somalier(fixture(t, tt.name))
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		evaluated, matched := 0, 0
		for _, pair := range got.Pairs {
			if pair.Evaluated {
				evaluated++
			}
			if pair.Evaluated && pair.Same {
				matched++
			}
		}
		if len(got.Pairs) != tt.pairs || evaluated != tt.evaluated || matched != tt.matched || got.Pairs[0] != tt.first {
			t.Errorf("%s: %d pairs, %d evaluated, %d of one individual, first %+v\nwant %+v", tt.name, len(got.Pairs), evaluated, matched, got.Pairs[0], tt)
		}
	}
}

func TestReadSomalierDrawsTheLines(t *testing.T) {
	const header = "#sample_a\tsample_b\trelatedness\tn\n"
	for row, want := range map[string]Pair{
		"a\tb\t0.8\t400":     {Measure: 0.8, Amount: 400, Same: true, Evaluated: true},
		"a\tb\t0.799\t400":   {Measure: 0.799, Amount: 400, Evaluated: true},
		"a\tb\t1.000\t399":   {Measure: 1, Amount: 399, Same: true},
		"a\tb\t-nan\t0":      {},
		"a\tb\tnan\t5000":    {Amount: 5000},
		"a\tb\t-inf\t5000":   {Amount: 5000},
		"a\tb\t-0.000\t5000": {Amount: 5000, Evaluated: true},
	} {
		got, err := somalier(strings.NewReader(header + row + "\r\n\n"))
		want.Samples = [2]string{"a", "b"}
		if err != nil || len(got.Pairs) != 1 || got.Pairs[0] != want {
			t.Errorf("%q: %+v, %v\nwant %+v", row, got.Pairs, err, want)
		}
	}
}

func TestReadNGSCheckMateNamesTheSamplesOfTheVCFs(t *testing.T) {
	got, err := ReadNGSCheckMate(strings.NewReader("S1.vcf\tmatched\tS2.ngscheckmate.vcf\t0.9812\t23.5\n" +
		"S1.vcf\tunmatched\tdir.S3\t0.1\t0.51\nS2.ngscheckmate.vcf\tunmatched\tdir.S3\t0\t0.5\n" +
		"S1.vcf\tunmatched\tS4\tnan\t9\nS2.vcf\tunmatched\tS4\t-0.2\t9\ndir.S3\tunmatched\tS4\t0\t9\n"))
	want := []Pair{
		{Samples: [2]string{"S1", "S2"}, Measure: 0.9812, Amount: 23.5, Same: true, Evaluated: true},
		{Samples: [2]string{"S1", "dir.S3"}, Measure: 0.1, Amount: 0.51, Evaluated: true},
		{Samples: [2]string{"S2", "dir.S3"}, Amount: 0.5},
		{Samples: [2]string{"S1", "S4"}, Amount: 9},
		{Samples: [2]string{"S2", "S4"}, Measure: -0.2, Amount: 9, Evaluated: true},
		{Samples: [2]string{"dir.S3", "S4"}, Amount: 9, Evaluated: true},
	}
	if err != nil || !reflect.DeepEqual(got.Pairs, want) {
		t.Errorf("%+v, %v\nwant %+v", got.Pairs, err, want)
	}
	printed, err := ReadNGSCheckMate(strings.NewReader("S1.vcf\tmatched\t S2.vcf \t 0.9812 \t 23.5\n"))
	if err != nil || len(printed.Pairs) != 1 || printed.Pairs[0] != want[0] {
		t.Errorf("what NGSCheckMate prints is not read: %+v, %v", printed.Pairs, err)
	}
	if empty, err := ReadNGSCheckMate(strings.NewReader("")); err != nil || len(empty.Pairs) != 0 {
		t.Errorf("a study of one sample = %+v, %v", empty, err)
	}
}

func TestReadGroups(t *testing.T) {
	got, err := ReadGroups(strings.NewReader("a,b,c\r\n\n  d,e\t1  \nparent,child\t0.5\nalone\nf,g\t0.80\nh,i\t0.79\n"))
	want := [][]string{{"a", "b", "c"}, {"d", "e"}, {"alone"}, {"f", "g"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %v, %v, want %v", got, err, want)
	}
	written, err := ReadGroups(fixture(t, "groups.tsv"))
	if err != nil || !reflect.DeepEqual(written, [][]string{{"sample_1046-duplicate", "sample_1046"}}) {
		t.Errorf("groups of the real file = %v, %v", written, err)
	}
	if none, err := ReadGroups(strings.NewReader("")); err != nil || len(none) != 0 {
		t.Errorf("no groups = %v, %v", none, err)
	}
}

func TestWhatIsNotTheFileIsRefused(t *testing.T) {
	const header = "#sample_a\tsample_b\trelatedness\tn\n"
	checkmate := func(r io.Reader) error { _, err := ReadNGSCheckMate(r); return err }
	pairs := func(r io.Reader) error { _, err := somalier(r); return err }
	groups := func(r io.Reader) error { _, err := ReadGroups(r); return err }
	for _, tt := range []struct {
		read          func(io.Reader) error
		content, want string
	}{
		{pairs, "", "it is empty"},
		{pairs, "\n\n", "it is empty"},
		{pairs, "sample_a\tsample_b\tn\n", "line 1: it has no column relatedness"},
		{pairs, "a\tmatched\tb\t1\t20\n", "line 1: it has no column sample_a"},
		{pairs, header + "a\tb\t1\n", "line 2: it has 3 cells and the header has 4"},
		{pairs, header + "a\tb\tone\t500\n", `line 2: the relatedness "one" and the sites "500" must be numbers`},
		{pairs, header + "a\tb\t1\tnan\n", `line 2: the relatedness "1" and the sites "nan" must be numbers`},
		{pairs, header + "a\tb\t0x1p-2\t500\n", "must be numbers"},
		{pairs, header + "a\t\t1\t500\n", "line 2: a sample has no name"},
		{pairs, header + "a\t\xff\t1\t500\n", "line 2 is not UTF-8 text"},
		{pairs, header + strings.Repeat("a", 1<<16) + "\n", "line 2 is too long"},
		{checkmate, "a.vcf\tmatched\tb.vcf\t1\n", "line 1: it has 4 cells"},
		{checkmate, "a.vcf\tsame\tb.vcf\t1\t20\n", `line 1: its second cell is "same"`},
		{checkmate, ".vcf\tmatched\tb.vcf\t1\t20\n", "line 1: a sample has no name"},
		{checkmate, "a.vcf\tmatched\tb.vcf\t1\t20\na.vcf\tmatched\tc.vcf\t1\t20\n", "it has 2 of the 3 pairs of its 3 samples"},
		{groups, "a,b\none\ttwo\n", `line 2: "two" is not a relatedness`},
		{groups, "a,b\t1.1\n", `line 1: "1.1" is not a relatedness`},
		{groups, "a,b\t-0.1\n", `line 1: "-0.1" is not a relatedness`},
		{groups, "a,b\t1\t2\n", "line 1: "},
		{groups, "a,,b\n", "line 1: a sample has no name"},
	} {
		err := tt.read(strings.NewReader(tt.content))
		var domain *exitcode.Error
		if !errors.As(err, &domain) || domain.Code != exitcode.CodeInvalidFormat || domain.Status != exitcode.File || !strings.Contains(domain.Message.Shown(), tt.want) {
			t.Errorf("%.60q: %v, want invalid_format with %q", tt.content, err, tt.want)
		}
	}
	broken := errors.New("broken")
	for name, read := range map[string]func(io.Reader) error{"pairs": pairs, "_all.txt": checkmate, "groups": groups} {
		if err := read(iotest.ErrReader(broken)); !errors.Is(err, broken) {
			t.Errorf("%s: %v, want the failure of the reading", name, err)
		}
	}
}
