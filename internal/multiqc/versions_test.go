package multiqc

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func versionsOf(t *testing.T, content string) SoftwareVersions {
	t.Helper()
	versions, err := ReadSoftwareVersions(strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	return versions
}

func TestSoftwareVersionsOfAnNfCoreRun(t *testing.T) {
	content, err := os.ReadFile("../../testdata/multiqc/nf-core-rnaseq/multiqc_software_versions.txt")
	if err != nil {
		t.Fatal(err)
	}
	versions := versionsOf(t, string(content))

	for module, want := range map[string][]string{
		"star":                     {"2.7.11b"},
		"STAR":                     {"2.7.11b"},
		"salmon":                   {"2.11.0"},
		"trim galore":              {"2.3.0"},
		"fastqc (raw)":             {"0.13.0"},
		"picard: mark duplicates":  {"3.5.0"},
		"rseqc: bam stat":          {"5.0.4"},
		"qualimap: rnaseq":         {"2.3"},
		"samtools: stats":          {"1.21", "1.25"},
		"bbtools: bbsplit":         nil,
		"custom content: dupradar": nil,
		"sample":                   nil,
		"":                         nil,
	} {
		if got := versions.Of(module); !slices.Equal(got, want) {
			t.Errorf("versions of %q = %q, want %q", module, got, want)
		}
	}
}

func TestSoftwareVersions(t *testing.T) {
	for _, tt := range []struct {
		name, content, module string
		want                  []string
	}{
		{"one group", "Sample\tstar\nSTAR_ALIGN\t2.7.11b\n", "star", []string{"2.7.11b"}},
		{"the same version in two groups", "Sample\tstar\nSTAR_ALIGN\t2.7.11b\nSTAR_INDEX\t2.7.11b\n", "star", []string{"2.7.11b"}},
		{"two versions in one cell", "Sample\tstar\nSTAR_ALIGN\t2.7.9a, 2.7.11b\n", "star", []string{"2.7.11b", "2.7.9a"}},
		{"two columns with one name", "Sample\tTrim Galore\ttrim_galore\nA\t0.6\t\nB\t\t0.7\n", "trim-galore", []string{"0.6", "0.7"}},
		{"an empty cell", "Sample\tstar\tsalmon\nA\t\t1.0\n", "star", nil},
		{"no row", "Sample\tstar\n", "star", nil},
		{"lines that end in CRLF", "Sample\tstar\r\nA\t2.7.11b\r\n", "star", []string{"2.7.11b"}},
		{"no line break at the end", "Sample\tstar\nA\t2.7.11b", "star", []string{"2.7.11b"}},
		{"a part of a name is not the name", "Sample\tstarfusion\nA\t1.0\n", "star", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionsOf(t, tt.content).Of(tt.module); !slices.Equal(got, tt.want) {
				t.Errorf("versions of %q = %q, want %q", tt.module, got, tt.want)
			}
		})
	}
}

func TestSoftwareVersionsRefusesAnotherFile(t *testing.T) {
	for name, content := range map[string]string{
		"empty":              "",
		"another header":     "Group\tstar\nA\t1\n",
		"a line too short":   "Sample\tstar\tsalmon\nA\t1\n",
		"a line too long":    "Sample\tstar\nA\t1\t2\n",
		"not text":           "Sample\tstar\nA\t\xff\n",
		"JSON with versions": `{"star": {"star": "2.7.11b"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadSoftwareVersions(strings.NewReader(content))
			requireCode(t, err, 4, "invalid_format")
		})
	}
	failure := errors.New("input/output error")
	if _, err := ReadSoftwareVersions(io.MultiReader(strings.NewReader("Sample\t"), iotest.ErrReader(failure))); !errors.Is(err, failure) {
		t.Errorf("error = %v, want the read failure itself", err)
	}
}
