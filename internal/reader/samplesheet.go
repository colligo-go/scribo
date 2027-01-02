package reader

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/colligo-go/scribo/internal/db"
)

type SheetLine struct {
	Sample string
	Fastq1 string
	Fastq2 string
}

var (
	accepted = regexp.MustCompile(`^[^\s/]+\.f(ast)?q(\.gz)?$`)
	mate     = regexp.MustCompile(`_([12])\.f(ast)?q(\.gz)?$`)
)

func sheetLines(sample string, fastqs []db.Fastq, invalidated func(root string) (db.InvalidFile, bool)) ([]SheetLine, string) {
	if strings.ContainsFunc(sample, unicode.IsSpace) {
		return nil, "nf-core/rnaseq takes no sample name with a space"
	}
	if len(fastqs) == 0 {
		return nil, "Colligo has no FASTQ of it"
	}
	var singles []SheetLine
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
			singles = append(singles, SheetLine{Sample: sample, Fastq1: fastq.Path})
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
	lines := make([]SheetLine, len(pairs))
	for i, id := range pairs {
		pair := mates[id]
		if pair[0] == "" || pair[1] == "" {
			return nil, pair[0] + pair[1] + " is without the other FASTQ of its pair"
		}
		lines[i] = SheetLine{Sample: sample, Fastq1: pair[0], Fastq2: pair[1]}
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
	if !db.UnderCustody(fastq.Status) {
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
	if !filepath.IsLocal(filepath.FromSlash(fastq.Path)) {
		return fastq.Path + " is outside the directory of the database"
	}
	if !accepted.MatchString(path.Base(fastq.Path)) {
		return "nf-core/rnaseq takes no FASTQ named " + path.Base(fastq.Path)
	}
	return ""
}
