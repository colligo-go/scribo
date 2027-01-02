package reader

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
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

func sheetLines(sample string, fastqs []db.Fastq, invalidated func(root string) (db.InvalidFile, bool)) ([]SheetLine, exitcode.Text) {
	if strings.ContainsFunc(sample, unicode.IsSpace) {
		return nil, exitcode.Say("nf-core/rnaseq takes no sample name with a space")
	}
	if len(fastqs) == 0 {
		return nil, exitcode.Say("Colligo has no FASTQ of it")
	}
	var singles []SheetLine
	var pairs []string
	mates := map[string]*[2]string{}
	used := map[string]bool{}
	for _, fastq := range fastqs {
		if problem := unusable(fastq, invalidated); !problem.IsZero() {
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
			return nil, exitcode.Say("%s is one of a pair, and its name does not end in _1 or _2", exitcode.Name(fastq.Path))
		}
		pair, seen := mates[fastq.PairID]
		if !seen {
			pair = &[2]string{}
			mates[fastq.PairID] = pair
			pairs = append(pairs, fastq.PairID)
		}
		slot := &pair[read[1][0]-'1']
		if *slot != "" {
			return nil, exitcode.Say("%s and %s are both read %s of one pair", exitcode.Name(*slot), exitcode.Name(fastq.Path), exitcode.Public(read[1]))
		}
		*slot = fastq.Path
	}
	if len(pairs) == 0 {
		return singles, exitcode.Text{}
	}
	lines := make([]SheetLine, len(pairs))
	for i, id := range pairs {
		pair := mates[id]
		if pair[0] == "" || pair[1] == "" {
			return nil, exitcode.Say("%s is without the other FASTQ of its pair", exitcode.Name(pair[0]+pair[1]))
		}
		lines[i] = SheetLine{Sample: sample, Fastq1: pair[0], Fastq2: pair[1]}
	}
	if len(singles) == 0 {
		return lines, exitcode.Text{}
	}
	alone := make([]string, len(singles))
	for i, line := range singles {
		alone[i] = line.Fastq1
	}
	return lines, exitcode.Say("%s has no pair, and nf-core/rnaseq takes pairs or single files for one sample, not both", exitcode.List[exitcode.Name](alone))
}

func unusable(fastq db.Fastq, invalidated func(root string) (db.InvalidFile, bool)) exitcode.Text {
	if !db.UnderCustody(fastq.Status) {
		return exitcode.Say("%s is %s in Colligo", exitcode.Name(fastq.Path), exitcode.Public(fastq.Status))
	}
	if file, found := invalidated(fastq.Root); found {
		switch file.Reason {
		case db.ReasonSampleWithdrawn:
			return exitcode.Say("the source withdrew %s", exitcode.Name(file.Accession))
		case db.ReasonIdentityMismatch:
			return exitcode.Say("%s is of another individual (identity_mismatch)", exitcode.Name(fastq.Path))
		}
		return exitcode.Say("%s holds the same bytes as %s, which Colligo no longer trusts (%s)", exitcode.Name(fastq.Path), exitcode.Name(file.Path), exitcode.Public(file.Reason))
	}
	if !filepath.IsLocal(filepath.FromSlash(fastq.Path)) {
		return exitcode.Say("%s is outside the directory of the database", exitcode.Name(fastq.Path))
	}
	if !accepted.MatchString(path.Base(fastq.Path)) {
		return exitcode.Say("nf-core/rnaseq takes no FASTQ named %s", path.Base(fastq.Path))
	}
	return exitcode.Text{}
}
