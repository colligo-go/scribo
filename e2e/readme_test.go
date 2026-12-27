package e2e

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

const illustrativeMoment = "2026-11-07T12:00:00Z"

func readmeQuickStart(t *testing.T) []string {
	t.Helper()
	return readmeSection(t, "Quick start")
}

func TestReadmeQuickStartRuns(t *testing.T) {
	t.Parallel()
	createTable := regexp.MustCompile(`^sqlite3 \S+ "(.+)"$`)
	var path string
	scriboLines := 0

	for _, line := range readmeQuickStart(t) {
		if match := createTable.FindStringSubmatch(line); match != nil {
			path = newDB(t, match[1])
			continue
		}
		if !strings.HasPrefix(line, "scribo ") {
			t.Fatalf("quick start line %q is neither the sqlite3 line nor a scribo command", line)
		}
		if path == "" {
			t.Fatal("the quick start runs scribo before creating the table")
		}
		args := strings.Fields(line)[1:]
		for i := range args {
			if args[i] == illustrativeMoment {
				args[i] = time.Now().UTC().Add(time.Second).Format(time.RFC3339)
			}
			if i > 0 && args[i-1] == "--db" {
				args[i] = path
			}
		}
		scriboLines++
		got := runScribo(t, args...)
		if got.ExitCode != 0 {
			t.Errorf("%q exited %d, stderr %q", line, got.ExitCode, got.Stderr)
		}
	}
	if scriboLines != 4 {
		t.Errorf("the quick start has %d scribo lines, want 4", scriboLines)
	}
	if got := scalar(t, path, "SELECT count(*) FROM rnaseq_qc_history"); got != "3" {
		t.Errorf("history rows = %s, want 3 (two fields, then one change)", got)
	}
}

func readmeSection(t *testing.T, heading string) []string {
	t.Helper()
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, afterHeading, found := strings.Cut(string(readme), "## "+heading)
	if !found {
		t.Fatalf("README.md has no %q section", heading)
	}
	_, afterFence, found := strings.Cut(afterHeading, "```sh\n")
	if !found {
		t.Fatalf("the %q section has no sh block", heading)
	}
	block, _, found := strings.Cut(afterFence, "```")
	if !found {
		t.Fatalf("the sh block of %q is not closed", heading)
	}
	return strings.Split(strings.TrimSpace(block), "\n")
}

func TestReadmeMultiQCRuns(t *testing.T) {
	t.Parallel()
	lines := readmeSection(t, "From a MultiQC report")
	if len(lines) != 4 {
		t.Fatalf("the MultiQC section has %d lines, want 4", len(lines))
	}
	command := func(line string) []string {
		args := strings.Fields(line)[1:]
		for i := range args {
			if args[i] == "multiqc_data.json" {
				args[i] = multiqcFixture
			}
		}
		return args
	}

	schemaLine, redirected, found := strings.Cut(lines[0], " > ")
	if !found || lines[1] != "sqlite3 study.db < "+redirected {
		t.Fatalf("lines %q and %q are not schema > FILE and sqlite3 < FILE", lines[0], lines[1])
	}
	ddl := runScribo(t, command(schemaLine)...)
	if ddl.ExitCode != 0 {
		t.Fatalf("%q exited %d, stderr %q", schemaLine, ddl.ExitCode, ddl.Stderr)
	}
	path := newDB(t, ddl.Stdout)

	var output string
	for _, line := range lines[2:] {
		args := command(line)
		for i := range args {
			if i > 0 && args[i-1] == "--db" {
				args[i] = path
			}
		}
		got := runScribo(t, args...)
		if got.ExitCode != 0 || got.Stderr != "" {
			t.Fatalf("%q exited %d, stderr %q", line, got.ExitCode, got.Stderr)
		}
		output = got.Stdout
	}
	if !strings.Contains(output, "HG001         0.23.4        619883908                     593374960") {
		t.Errorf("query output = %q", output)
	}
}

func TestReadmeDiffRuns(t *testing.T) {
	t.Parallel()
	lines := readmeSection(t, "What changed between two runs, and why")
	if len(lines) != 1 {
		t.Fatalf("the section has %d lines, want 1", len(lines))
	}
	path := newDB(t, golden(t, fastpGolden))
	requireSuccess(t, ingest(t, path, "fastp_qc", multiqcFixture, "--module", "fastp"))
	changed := alteredFixture(t, "fastp", "HG001", "after_filtering_q30_rate", "0.5")
	requireSuccess(t, ingest(t, path, "fastp_qc", changed, "--module", "fastp"))
	args := strings.Fields(lines[0])[1:]
	for i := range args {
		if i > 0 && args[i-1] == "--db" {
			args[i] = path
		}
	}

	got := requireOutput(t, runScribo(t, args...))

	if !strings.HasPrefix(got, diffHeader+"[[\"sample\",\"HG001\"]]\tafter_filtering_q30_rate\t") || strings.Count(got, "\n") != 2 {
		t.Errorf("output = %q, want the one value that changed", got)
	}
}

func TestReadmeOutliersRuns(t *testing.T) {
	t.Parallel()
	lines := readmeSection(t, "The sample that does not look like the others")
	if len(lines) != 2 {
		t.Fatalf("the section has %d lines, want 2", len(lines))
	}
	path := colligoStudy(t, "study.sql", golden(t, fastpGolden),
		"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 9) INSERT INTO fastp_qc (sample, after_filtering_q30_rate) SELECT 'S' || i, 0.9 + i / 1000.0 FROM n")
	requireSuccess(t, runScribo(t, "upsert", "--db", path, "--table", "fastp_qc", "--sample", "SRR0000001", "after_filtering_q30_rate=0.05",
		"--input", fastq(path, "SRR0000001_1.fastq.gz"), "--input", fastq(path, "SRR0000001_2.fastq.gz")))
	for _, line := range lines {
		if got := signals(t, path); got != "" {
			t.Errorf("signals before %q: %s", line, got)
		}
		args := strings.Fields(line)[1:]
		for i := range args {
			if i > 0 && args[i-1] == "--db" {
				args[i] = path
			}
		}

		got := requireOutput(t, runScribo(t, args...))

		if !strings.HasPrefix(got, outliersHeader+"[[\"sample\",\"SRR0000001\"]]\tafter_filtering_q30_rate\t0.05\t") || strings.Count(got, "\n") != 2 {
			t.Errorf("%q printed %q, want the one sample", line, got)
		}
	}
	if got := signals(t, path); !strings.Contains(got, mateOne+" suspect") || !strings.Contains(got, mateTwo+" suspect") {
		t.Errorf("signals = %s, want both FASTQs", got)
	}
}

func TestReadmeIdentityRuns(t *testing.T) {
	t.Parallel()
	lines := readmeSection(t, "Samples that were swapped")
	if len(lines) != 3 {
		t.Fatalf("the section has %d lines, want 3", len(lines))
	}
	path := writtenStudy(t, "study.sql")
	files := map[string]string{
		"study.db":           path,
		"individuals.txt":    writeTemp(t, "individuals.txt", oneAndTwo),
		"somalier.pairs.tsv": somalierPairs(t, "1 2 0.01 9000"),
		"output_all.txt":     writeTemp(t, "output_all.txt", "SRR0000001.vcf\tunmatched\tSRR0000002.vcf\t0.2\t20\n"),
	}
	var got result
	for i, line := range lines {
		args := strings.Fields(line)[1:]
		for i := range args {
			if file, given := files[args[i]]; given {
				args[i] = file
			}
		}
		if got = runScribo(t, args...); i < 2 {
			requireWarnings(t, got, "identity_mismatch")
		}
	}
	requireStale(t, got, 2,
		`rnaseq_qc	[["sample","SRR0000001"]]	Mapped_Reads,note	identity_mismatch	ena/PRJEB0001/SRR0000001_1.fastq.gz`,
		`rnaseq_qc	[["sample","SRR0000002"]]	Mapped_Reads,note	identity_mismatch	`+oldFastq)
}
