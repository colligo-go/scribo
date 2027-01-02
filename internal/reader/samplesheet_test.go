package reader

import (
	"fmt"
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
	adopted := file("clinic/S_2.fastq.gz", "S")
	adopted.Status = "adopted"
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
		{"an adopted mate", "S", []db.Fastq{one, adopted}, "[{S e/S_1.fastq.gz clinic/S_2.fastq.gz}]", ""},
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
		{"up and down again", "S", []db.Fastq{file("e/../S.fq", "")}, "[{S e/../S.fq }]", ""},
		{"above the study", "S", []db.Fastq{file("e/../../S.fq", "")}, "[]", "e/../../S.fq is outside the directory of the database"},
		{"an absolute path", "S", []db.Fastq{file("/data/S.fq", "")}, "[]", "/data/S.fq is outside the directory of the database"},
		{"a mate outside", "S", []db.Fastq{one, file("../S_2.fastq.gz", "S")}, "[]", "../S_2.fastq.gz is outside the directory of the database"},
		{"a sample with a space", "my S", []db.Fastq{one, two}, "[]", "takes no sample name with a space"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines, problem := sheetLines(tt.sample, tt.fastqs, func(root string) (db.InvalidFile, bool) {
				found, ok := invalid[root]
				return found, ok
			})
			if fmt.Sprint(lines) != tt.want {
				t.Errorf("lines = %v, want %s", lines, tt.want)
			}
			if !strings.Contains(problem.Shown(), tt.problem) || (tt.problem == "") != problem.IsZero() {
				t.Errorf("problem = %q, want %q", problem.Shown(), tt.problem)
			}
		})
	}
}
