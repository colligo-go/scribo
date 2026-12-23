package samplesheet

import (
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/format"
)

const Rnaseq = "nfcore-rnaseq"

type Line struct {
	Sample string
	Fastq1 string
	Fastq2 string
}

var (
	accepted = regexp.MustCompile(`^[^\s/]+\.f(ast)?q(\.gz)?$`)
	mate     = regexp.MustCompile(`_([12])\.f(ast)?q(\.gz)?$`)
)

func LinesOf(sample string, fastqs []db.Fastq, invalidated func(root string) (db.InvalidFile, bool)) ([]Line, string) {
	if strings.ContainsFunc(sample, unicode.IsSpace) {
		return nil, "nf-core/rnaseq takes no sample name with a space"
	}
	if len(fastqs) == 0 {
		return nil, "Colligo has no FASTQ of it"
	}
	var singles []Line
	var pairs []string
	mates := map[string]*[2]string{}
	used := map[string]bool{}
	for _, fastq := range fastqs {
		if problem := unusable(fastq, invalidated); problem != "" {
			return nil, problem
		}
		if used[fastq.Root] {
			continue
		}
		used[fastq.Root] = true
		if fastq.PairID == "" {
			singles = append(singles, Line{Sample: sample, Fastq1: fastq.Path})
			continue
		}
		read := mate.FindStringSubmatch(fastq.Path)
		if read == nil {
			return nil, fastq.Path + " is one of a pair, and its name does not end in _1 or _2"
		}
		pair, seen := mates[fastq.PairID]
		if !seen {
			pair = &[2]string{}
			mates[fastq.PairID] = pair
			pairs = append(pairs, fastq.PairID)
		}
		slot := &pair[read[1][0]-'1']
		if *slot != "" {
			return nil, fmt.Sprintf("%s and %s are both read %s of one pair", *slot, fastq.Path, read[1])
		}
		*slot = fastq.Path
	}
	if len(pairs) == 0 {
		return singles, ""
	}
	lines := make([]Line, len(pairs))
	for i, id := range pairs {
		pair := mates[id]
		if pair[0] == "" || pair[1] == "" {
			return nil, pair[0] + pair[1] + " is without the other FASTQ of its pair"
		}
		lines[i] = Line{Sample: sample, Fastq1: pair[0], Fastq2: pair[1]}
	}
	if len(singles) == 0 {
		return lines, ""
	}
	alone := make([]string, len(singles))
	for i, line := range singles {
		alone[i] = line.Fastq1
	}
	return lines, strings.Join(alone, ", ") + " has no pair, and nf-core/rnaseq takes pairs or single files for one sample, not both"
}

func unusable(fastq db.Fastq, invalidated func(root string) (db.InvalidFile, bool)) string {
	if fastq.Status != "done" {
		return fmt.Sprintf("%s is %s in Colligo", fastq.Path, fastq.Status)
	}
	if file, found := invalidated(fastq.Root); found {
		switch file.Reason {
		case db.ReasonSampleWithdrawn:
			return "the source withdrew " + file.Accession
		case db.ReasonIdentityMismatch:
			return fastq.Path + " is of another individual (identity_mismatch)"
		}
		return fmt.Sprintf("%s holds the same bytes as %s, which Colligo no longer trusts (%s)", fastq.Path, file.Path, file.Reason)
	}
	if !accepted.MatchString(path.Base(fastq.Path)) {
		return "nf-core/rnaseq takes no FASTQ named " + path.Base(fastq.Path)
	}
	return ""
}

func WriteRnaseq(w io.Writer, directory string, lines []Line) error {
	rows := make([][]db.Value, len(lines))
	for i, line := range lines {
		second := db.Value{IsNull: true}
		if line.Fastq2 != "" {
			second = db.Value{Raw: filepath.Join(directory, filepath.FromSlash(line.Fastq2))}
		}
		rows[i] = []db.Value{
			{Raw: line.Sample}, {Raw: filepath.Join(directory, filepath.FromSlash(line.Fastq1))}, second, {Raw: "auto"},
		}
	}
	return format.CSV(w, []string{"sample", "fastq_1", "fastq_2", "strandedness"}, rows)
}
