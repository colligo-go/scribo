package samplesheet

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
)

func file(path, pair string) db.Fastq {
	return db.Fastq{Root: "root of " + path, Path: path, Status: "done", PairID: pair}
}

func TestLinesOf(t *testing.T) {
	one, two := file("e/S_1.fastq.gz", "S"), file("e/S_2.fastq.gz", "S")
	pending := file("e/S_2.fastq.gz", "S")
	pending.Status, pending.Root = "pending", ""
	copied := file("other/S_1.fastq.gz", "S")
	copied.Root = one.Root
	invalid := map[string]db.InvalidFile{
		"root of w.fq":  {Reason: db.ReasonSampleWithdrawn, Accession: "S"},
		"root of i.fq":  {Reason: db.ReasonIdentityMismatch, Path: "i.fq"},
		"root of tw.fq": {Reason: db.ReasonFileInvalid, Path: "twin.fq"},
	}
	tests := []struct {
		name    string
		sample  string
		fastqs  []db.Fastq
		want    string
		problem string
	}{
		{"single", "S", []db.Fastq{file("e/S.fastq.gz", "")}, "[{S e/S.fastq.gz }]", ""},
		{"pair in any order", "S", []db.Fastq{two, one}, "[{S e/S_1.fastq.gz e/S_2.fastq.gz}]", ""},
		{"a mate in a directory of its own", "S", []db.Fastq{file("e/9f/S_1.fastq.gz", "S"), two}, "[{S e/9f/S_1.fastq.gz e/S_2.fastq.gz}]", ""},
		{"two pairs", "S", []db.Fastq{one, two, file("e/T_1.fq", "T"), file("e/T_2.fq", "T")}, "[{S e/S_1.fastq.gz e/S_2.fastq.gz} {S e/T_1.fq e/T_2.fq}]", ""},
		{"two single files", "S", []db.Fastq{file("a.fq", ""), file("b.fq.gz", "")}, "[{S a.fq } {S b.fq.gz }]", ""},
		{"the same bytes twice count once", "S", []db.Fastq{one, two, copied}, "[{S e/S_1.fastq.gz e/S_2.fastq.gz}]", ""},
		{"a pair and a file without one", "S", []db.Fastq{file("e/S.fastq.gz", ""), one, two}, "[{S e/S_1.fastq.gz e/S_2.fastq.gz}]", "e/S.fastq.gz has no pair, and"},
		{"no FASTQ", "S", nil, "[]", "Colligo has no FASTQ of it"},
		{"a mate still to come", "S", []db.Fastq{one, pending}, "[]", "e/S_2.fastq.gz is pending in Colligo"},
		{"a mate missing", "S", []db.Fastq{two}, "[]", "e/S_2.fastq.gz is without the other FASTQ of its pair"},
		{"two of the same mate", "S", []db.Fastq{one, file("f/S_1.fastq.gz", "S")}, "[]", "e/S_1.fastq.gz and f/S_1.fastq.gz are both read 1 of one pair"},
		{"a pair without mates in the names", "S", []db.Fastq{file("e/S_R1.fastq.gz", "S")}, "[]", "does not end in _1 or _2"},
		{"withdrawn", "S", []db.Fastq{file("w.fq", "")}, "[]", "the source withdrew S"},
		{"identity", "S", []db.Fastq{file("i.fq", "")}, "[]", "i.fq is of another individual"},
		{"bytes in doubt elsewhere", "S", []db.Fastq{file("tw.fq", "")}, "[]", "tw.fq holds the same bytes as twin.fq, which Colligo no longer trusts (file_invalid)"},
		{"a name with a space", "S", []db.Fastq{file("e/a b.fq", "")}, "[]", "takes no FASTQ named a b.fq"},
		{"another extension", "S", []db.Fastq{file("e/a.fastq.bz2", "")}, "[]", "takes no FASTQ named a.fastq.bz2"},
		{"a sample with a space", "my S", []db.Fastq{one, two}, "[]", "takes no sample name with a space"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines, problem := LinesOf(tt.sample, tt.fastqs, func(root string) (db.InvalidFile, bool) {
				found, ok := invalid[root]
				return found, ok
			})
			if fmt.Sprint(lines) != tt.want {
				t.Errorf("lines = %v, want %s", lines, tt.want)
			}
			if !strings.Contains(problem, tt.problem) || (tt.problem == "") != (problem == "") {
				t.Errorf("problem = %q, want %q", problem, tt.problem)
			}
		})
	}
}

func TestWriteRnaseqQuotesWhatACommaWouldSplit(t *testing.T) {
	var out bytes.Buffer
	directory := filepath.FromSlash("/data, new")
	if err := WriteRnaseq(&out, directory, []Line{{"S", "e/S_1.fq", "e/S_2.fq"}, {"T", "T.fq", ""}}); err != nil {
		t.Fatal(err)
	}
	want := "sample,fastq_1,fastq_2,strandedness\n" + `S,"/data, new/e/S_1.fq","/data, new/e/S_2.fq",auto` + "\n" + `T,"/data, new/T.fq",,auto` + "\n"
	if out.String() != want {
		t.Errorf("samplesheet:\n%s\nwant:\n%s", out.String(), want)
	}
}
