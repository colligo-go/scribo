package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	thirdRoot  = "ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c"
	oneAndTwo  = "SRR0000001,SRR0000002\n"
	restricted = "UPDATE study_meta SET value = CAST('restricted' AS BLOB) WHERE key = 'classification'"
)

func somalierPairs(t *testing.T, rows ...string) string {
	t.Helper()
	content := "#sample_a\tsample_b\trelatedness\tibs0\tn\texpected_relatedness\n"
	for _, row := range rows {
		cells := strings.Fields(row)
		content += strings.Join([]string{"SRR000000" + cells[0], "SRR000000" + cells[1], cells[2], "7", cells[3], "-1.0"}, "\t") + "\n"
	}
	return writeTemp(t, "somalier.pairs.tsv", content)
}

func ingestSomalier(t *testing.T, path, groups, file string, args ...string) result {
	t.Helper()
	return runScribo(t, append([]string{"ingest", "somalier", "--db", path, "--groups", writeTemp(t, "individuals.txt", groups), file}, args...)...)
}

func identities(t *testing.T, path string, after int) string {
	t.Helper()
	var lines []string
	for _, row := range query(t, path, "SELECT input_root, source, signal, detail FROM input_signals WHERE id > ? ORDER BY id", after) {
		lines = append(lines, strings.Join(row, " "))
	}
	return strings.Join(lines, "\n")
}

func said(root, source, signal, limits string, pairs ...string) string {
	return root + " " + source + " " + signal + ` {` + strings.Replace(limits, "PAIRS", `"pairs":[`+strings.Join(pairs, ",")+`]`, 1) + "}"
}

func somalierSaid(root, signal string, pairs ...string) string {
	return said(root, "somalier", signal, `"min_sites":400,PAIRS,"relatedness_min":0.8`, pairs...)
}

func somalierPair(other int, declared, relatedness string) string {
	return fmt.Sprintf(`{"declared":"%s","relatedness":%s,"sample":"SRR000000%d","sites":9000}`, declared, relatedness, other)
}

func TestASwapMarksBothSamplesUntilItIsCorrected(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "study.sql")

	got := ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.012 9000", "1 3 0.990 9000", "2 3 0.020 9000"))

	want := `WARNING [identity_mismatch]: SRR0000001 and SRR0000002 are declared the same individual, and somalier sees two: relatedness 0.012, sites 9000
→ the FASTQs of both are marked, and scribo stale lists the results made from them
WARNING [identity_mismatch]: SRR0000001 and SRR0000003 are declared different individuals, and somalier sees one: relatedness 0.99, sites 9000
→ the FASTQs of both are marked, and scribo stale lists the results made from them
`
	if got.ExitCode != 0 || got.Stdout != "" || got.Stderr != want {
		t.Errorf("%+v\nwant a success with\n%s", got, want)
	}
	both := []string{somalierPair(2, "same", "0.012"), somalierPair(3, "different", "0.99")}
	marks := []string{
		somalierSaid(mateOne, "identity_mismatch", both...), somalierSaid(mateTwo, "identity_mismatch", both...),
		somalierSaid(oldRoot, "identity_mismatch", somalierPair(1, "same", "0.012")),
		somalierSaid(thirdRoot, "identity_mismatch", somalierPair(1, "different", "0.99")),
	}
	if got := identities(t, path, 0); got != strings.Join(marks, "\n") {
		t.Errorf("signals:\n%s\nwant:\n%s", got, strings.Join(marks, "\n"))
	}
	run := query(t, path, "SELECT exit_code, argv_shape, id = (SELECT max(run_id) FROM input_signals) FROM tool_runs ORDER BY id DESC LIMIT 1")
	if got, want := fmt.Sprint(run), `[[0 {"command":"scribo ingest somalier","flags":["db","groups"],"args":1} 1]]`; got != want {
		t.Errorf("run = %s, want %s", got, want)
	}
	requireStale(t, stale(t, path), 3,
		`rnaseq_qc	[["sample","SRR0000001"]]	Mapped_Reads,note	identity_mismatch	ena/PRJEB0001/SRR0000001_1.fastq.gz`,
		`rnaseq_qc	[["sample","SRR0000002"]]	Mapped_Reads,note	identity_mismatch	`+oldFastq,
		`rnaseq_qc	[["sample","SRR0000003"]]	Mapped_Reads	identity_mismatch	ena/PRJEB0001/SRR0000003.fastq.gz`)

	requireSuccess(t, ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.985 9000", "1 3 0.030 9000", "2 3 0.020 9000")))

	right := []string{somalierPair(2, "same", "0.985"), somalierPair(3, "different", "0.03")}
	cleared := []string{
		somalierSaid(mateOne, "identity_confirmed", right...), somalierSaid(mateTwo, "identity_confirmed", right...),
		somalierSaid(oldRoot, "identity_confirmed", somalierPair(1, "same", "0.985")),
		somalierSaid(thirdRoot, "identity_confirmed", somalierPair(1, "different", "0.03")),
	}
	if got := identities(t, path, len(marks)); got != strings.Join(cleared, "\n") {
		t.Errorf("signals of the corrected file:\n%s\nwant:\n%s", got, strings.Join(cleared, "\n"))
	}
	requireStale(t, stale(t, path), 0)
}

func TestAMismatchIsTakenBackByTheToolAndThePairThatSaidIt(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "study.sql")
	twoAndThree := []string{
		`rnaseq_qc	[["sample","SRR0000002"]]	Mapped_Reads,note	identity_mismatch	` + oldFastq,
		`rnaseq_qc	[["sample","SRR0000003"]]	Mapped_Reads	identity_mismatch	ena/PRJEB0001/SRR0000003.fastq.gz`,
	}
	requireWarnings(t, ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.99 9000", "1 3 0.01 9000", "2 3 0.97 9000")), "identity_mismatch")
	requireStale(t, stale(t, path), 2, twoAndThree...)

	right := writeTemp(t, "output_all.txt", "SRR0000001.vcf\tmatched\tSRR0000002.vcf\t0.98\t20\nSRR0000001.vcf\tunmatched\tSRR0000003.vcf\t0.2\t20\nSRR0000002.vcf\tunmatched\tSRR0000003.vcf\t0.2\t20\n")
	requireSuccess(t, runScribo(t, "ingest", "ngscheckmate", "--db", path, "--groups", writeTemp(t, "individuals.txt", oneAndTwo), right))
	requireStale(t, stale(t, path), 2, twoAndThree...)

	for name, rows := range map[string][]string{"without the pair": {"1 2 0.99 9000", "1 3 0.01 9000"}, "with too little data": {"1 2 0.99 9000", "1 3 0.01 9000", "2 3 0.01 399"}} {
		file := somalierPairs(t, rows...)
		got := ingestSomalier(t, path, oneAndTwo, file)
		stays := "SRR0000002, SRR0000003: the identity_mismatch of before stays, because " + file + " does not evaluate every pair behind it again"
		if got.ExitCode != 0 || !strings.Contains(got.Stderr, "WARNING [not_evaluated]: "+stays+"\n") {
			t.Errorf("%s: %+v, want the warning %q", name, got, stays)
		}
		requireStale(t, stale(t, path), 2, twoAndThree...)
	}

	requireSuccess(t, ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.99 9000", "1 3 0.01 9000", "2 3 0.01 400")))
	requireStale(t, stale(t, path), 0)
	last := scalar(t, path, "SELECT max(id) FROM input_signals")
	requireSuccess(t, ingestSomalier(t, path, "", somalierPairs(t, "1 3 0.01 9000")))
	if got := scalar(t, path, "SELECT max(id) FROM input_signals"); got != last {
		t.Error("a file with nothing to say of what was confirmed stored a signal")
	}
}

func TestAConfirmationAsksNothingOfTheNextFile(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "study.sql")
	requireSuccess(t, ingestSomalier(t, path, "SRR0000001,SRR0000002,SRR0000003\n", somalierPairs(t, "1 2 0.99 9000", "1 3 0.99 9000", "2 3 0.99 9000")))

	requireSuccess(t, ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.99 9000")))

	if got := scalar(t, path, "SELECT count(*) FROM input_signals WHERE signal = 'identity_confirmed'"); got != "7" {
		t.Errorf("%s confirmations, want the 4 of the first file and the 3 of the second", got)
	}
}

func TestASampleThatIsGivenUpClearsTheOneBesideIt(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "study.sql")
	file := somalierPairs(t, "1 2 0.01 9000", "1 3 0.02 9000", "2 3 0.01 9000")
	requireWarnings(t, ingestSomalier(t, path, oneAndTwo, file), "identity_mismatch")

	requireSuccess(t, ingestSomalier(t, path, "SRR0000001\n", file))

	requireStale(t, stale(t, path), 0)
}

func TestIngestNGSCheckMateReadsTheNamesOfSarek(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql")
	file := writeTemp(t, "output_all.txt", "SRR0000001.ngscheckmate.vcf\tunmatched\tSRR0000002.ngscheckmate.vcf\t0.231\t23.5\n"+
		"SRR0000001.ngscheckmate.vcf\tmatched\tSRR0000003.ngscheckmate.vcf\t0.9\t0.5\nSRR0000002.ngscheckmate.vcf\tunmatched\tSRR0000003.ngscheckmate.vcf\t0\t0.02\n")

	got := runScribo(t, "ingest", "ngscheckmate", "--db", path, "--groups", writeTemp(t, "individuals.txt", oneAndTwo), file)

	requireWarnings(t, got, "identity_mismatch", "not_evaluated")
	for _, want := range []string{
		"SRR0000001 and SRR0000002 are declared the same individual, and ngscheckmate sees two: correlation 0.231, depth 23.5\n",
		file + ": 2 of its 3 pairs not evaluated, a mean depth of 0.5 or less\n→ with no pair evaluated: SRR0000003\n",
	} {
		if !strings.Contains(got.Stderr, want) {
			t.Errorf("stderr = %q, want %q", got.Stderr, want)
		}
	}
	mark := func(root string, other int) string {
		return said(root, "ngscheckmate", "identity_mismatch", "PAIRS", fmt.Sprintf(`{"correlation":0.231,"declared":"same","depth":23.5,"sample":"SRR000000%d"}`, other))
	}
	if got, want := identities(t, path, 0), strings.Join([]string{mark(mateOne, 2), mark(mateTwo, 2), mark(oldRoot, 1)}, "\n"); got != want {
		t.Errorf("signals:\n%s\nwant:\n%s", got, want)
	}
}

func TestIdentitySaysWhatWasNotCompared(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql")

	few := somalierPairs(t, "1 2 -nan 0")
	got := ingestSomalier(t, path, oneAndTwo+"SRR0000003\n", few)
	requireStale(t, stale(t, path), 0)
	if want := "WARNING [not_evaluated]: " + few + ": 1 of its 1 pairs not evaluated, fewer than 400 sites in common or no relatedness\n" +
		"→ declared the same individual: SRR0000001 and SRR0000002; with no pair evaluated: SRR0000001, SRR0000002\n" +
		"WARNING [not_evaluated]: SRR0000003: declared in --groups and not in " + few + "\n"; got.ExitCode != 0 || got.Stderr != want {
		t.Errorf("%+v\nwant\n%s", got, want)
	}
	requireSuccess(t, ingestSomalier(t, path, "", somalierPairs(t, "1 2 0.5 9000")))
	requireSuccess(t, ingestSomalier(t, path, "", somalierPairs(t, "1 2 0.79 9000")))
	requireSuccess(t, ingestSomalier(t, path, "SRR0000001,SRR0000002\t0.5\n", somalierPairs(t, "1 2 0.45 9000")))
	empty := somalierPairs(t)
	if got := ingestSomalier(t, path, "", empty); got.ExitCode != 0 || got.Stderr != "WARNING [not_evaluated]: "+empty+" compares no samples\n" {
		t.Errorf("a file without pairs: %+v", got)
	}
	if got := identities(t, path, 0); got != "" {
		t.Errorf("signals = %s, want none", got)
	}
	if got := scriboRuns(t, path); got != "5" {
		t.Errorf("%s runs, want one for each import", got)
	}

	requireWarnings(t, ingestSomalier(t, path, "", somalierPairs(t, "1 2 0.5 9000"), "--relatedness-min", "0.5"), "identity_mismatch")
	requireWarnings(t, ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.5 20"), "--min-sites", "20"), "identity_mismatch")
	if got := identities(t, path, 3); !strings.Contains(got, `{"min_sites":20,"pairs":[{"declared":"same","relatedness":0.5,"sample":"SRR0000002","sites":20}],"relatedness_min":0.8}`) {
		t.Errorf("signals = %s, want the limits that were given", got)
	}
}

func TestIdentityIsAboutTheBytesOfToday(t *testing.T) {
	t.Parallel()
	const id = "401001d2dc26449c51c603c25f864482"
	path := colligoStudy(t, "study.sql", "UPDATE files SET status = 'adopted' WHERE path LIKE '%SRR0000002.fastq.gz'")
	if err := os.WriteFile(fastq(path, "SRR0000002.fastq.gz"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := writeTemp(t, "somalier.pairs.tsv", "#sample_a\tsample_b\trelatedness\tn\n"+id+"\tSRR0000001\t0.99\t9000\n")

	got := ingestSomalier(t, path, "", file)

	requireWarnings(t, got, "input_unverified", "identity_mismatch")
	if got := identities(t, path, 0); !strings.HasSuffix(got, "\n"+somalierSaid(abcRoot, "identity_mismatch", somalierPair(1, "different", "0.99"))) {
		t.Errorf("signals = %s, want the root of the bytes that are there now, and accessions", got)
	}
}

func TestTheSameBytesOfTwoSamplesKeepTheMismatchOfOne(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", "UPDATE files SET blake3_root = '"+thirdRoot+"' WHERE path LIKE '%SRR0000002.fastq.gz'")

	got := ingestSomalier(t, path, "SRR0000001,SRR0000003\nSRR0000002\n", somalierPairs(t, "1 3 0.99 9000", "1 2 0.97 9000", "2 3 0.01 9000"))

	requireWarnings(t, got, "identity_mismatch")
	if got := query(t, path, "SELECT signal FROM input_signals WHERE input_root = ? ORDER BY id", thirdRoot); fmt.Sprint(got) != "[[identity_confirmed] [identity_mismatch]]" {
		t.Errorf("signals = %v, want the mismatch to be the last word", got)
	}
}

const withoutFastq = `INSERT INTO samples SELECT 'fourth', experiment_id, 'SRR0000004', role, replicate, paired, confidence, source_status, source_checked_at
	FROM samples WHERE accession = 'SRR0000001'`

func TestTheFastqsOfASampleWithNothingToMarkAreNotLookedAt(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", withoutFastq, "UPDATE files SET status = 'stale' WHERE path LIKE '%SRR0000003.fastq.gz'")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(fastq(path, "SRR0000003.fastq.gz"), later, later); err != nil {
		t.Fatal(err)
	}

	requireSuccess(t, ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 2 0.99 9000", "1 3 0.01 9000", "2 3 0.01 9000", "1 4 0.01 9000", "2 4 0.01 9000", "3 4 0.01 9000")))

	if got := scalar(t, path, "SELECT count(*) FROM input_signals WHERE signal = 'identity_confirmed'"); got != "3" {
		t.Errorf("%s files confirmed, want the 3 of the two samples that match", got)
	}
}

func TestIdentityRefusals(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable, withoutFastq)
	closed := colligoStudy(t, "study.sql", restricted)
	alone := newDB(t, studyTable)
	right := somalierPairs(t, "1 2 0.99 9000")
	old := somalierPairs(t, "1 2 0.99 9000")
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	groups := writeTemp(t, "individuals.txt", oneAndTwo)
	other := writeTemp(t, "other.tsv", "sample\tn\n")
	badGroups := writeTemp(t, "bad.txt", "SRR0000001,,SRR0000002\n")

	for _, tt := range []struct {
		name       string
		got        result
		exit       int
		code, want string
	}{
		{"a restricted study without its salt", ingestSomalier(t, closed, oneAndTwo, right), 2, "restricted_study", "this restricted study has no salt to make the ids of its samples"},
		{"a public study that the user calls restricted", ingestSomalier(t, path, oneAndTwo, right, "--restricted"), 2, "restricted_study", "with a public one, leave --restricted out"},
		{"no study of Colligo", ingestSomalier(t, alone, oneAndTwo, right), 2, "colligo_required", ""},
		{"an unknown sample", ingestSomalier(t, path, "", somalierPairs(t, "1 9 0.01 9000")), 3, "unknown_sample", `somalier.pairs.tsv: no sample of the Colligo study has the accession or the id "SRR0000009"`},
		{"an unknown sample in --groups", ingestSomalier(t, path, "SRR0000001,SRR1", right), 3, "unknown_sample", `--groups: no sample of the Colligo study has the accession or the id "SRR1"`},
		{"a FASTQ newer than the file", ingestSomalier(t, path, oneAndTwo, old), 3, "stale_results", "SRR0000001: " + fastq(path, "SRR0000001_1.fastq.gz") + " is newer than the results"},
		{"a sample without a FASTQ", ingestSomalier(t, path, "", somalierPairs(t, "1 4 0.99 9000")), 4, "input_not_found", "SRR0000004: Colligo holds no FASTQ of this sample"},
		{"a declared pair left out", ingestSomalier(t, path, oneAndTwo, somalierPairs(t, "1 3 0.01 9000", "2 3 0.01 9000")), 4, "invalid_format", "it does not compare SRR0000001 and SRR0000002, which are declared the same individual"},
		{"one sample by two names", ingestSomalier(t, path, "", writeTemp(t, "two.tsv", "#sample_a\tsample_b\trelatedness\tn\nSRR0000001\tf4cab35ccc55bec4c9d1606a9ea71d76\t1\t9000\n")), 4, "invalid_format", "two.tsv: it compares SRR0000001 with itself"},
		{"another file", ingestSomalier(t, path, oneAndTwo, other), 4, "invalid_format", other + ": line 1: it has no column sample_a"},
		{"another file for NGSCheckMate", runScribo(t, "ingest", "ngscheckmate", "--db", path, "--groups", groups, right), 4, "invalid_format", right + ": line 1: it has 6 cells"},
		{"groups that cannot be read", runScribo(t, "ingest", "somalier", "--db", path, "--groups", badGroups, right), 4, "invalid_format", badGroups + ": line 1: a sample has no name"},
		{"no groups file", runScribo(t, "ingest", "somalier", "--db", path, "--groups", missing, right), 4, "file_not_found", missing + " does not exist"},
		{"no file", ingestSomalier(t, path, oneAndTwo, missing), 4, "file_not_found", missing + " does not exist"},
		{"a directory", ingestSomalier(t, path, oneAndTwo, t.TempDir()), 5, "io_error", "is a directory"},
		{"no --groups", runScribo(t, "ingest", "somalier", "--db", path, right), 1, "usage", "--groups is required"},
		{"no --db", runScribo(t, "ingest", "somalier", "--groups", groups, right), 1, "usage", "--db is required"},
		{"a table", ingestSomalier(t, path, oneAndTwo, right, "--table", "rnaseq_qc"), 1, "usage", "--table is not for this command"},
		{"a relatedness of zero", ingestSomalier(t, path, oneAndTwo, right, "--relatedness-min", "0"), 1, "usage", "--relatedness-min must be greater than 0 and at most 1, not 0"},
		{"a relatedness above one", ingestSomalier(t, path, oneAndTwo, right, "--relatedness-min", "1.1"), 1, "usage", "--relatedness-min must be"},
		{"a relatedness that is no number", ingestSomalier(t, path, oneAndTwo, right, "--relatedness-min", "NaN"), 1, "usage", "--relatedness-min must be"},
		{"no sites", ingestSomalier(t, path, oneAndTwo, right, "--min-sites", "0"), 1, "usage", "--min-sites must be at least 1, not 0"},
		{"two files", ingestSomalier(t, path, oneAndTwo, right, right), 1, "usage", ""},
	} {
		requireFailure(t, tt.got, tt.exit, tt.code)
		if !strings.Contains(tt.got.Stderr, tt.want) {
			t.Errorf("%s: stderr = %q, want %q", tt.name, tt.got.Stderr, tt.want)
		}
	}
	for _, path := range []string{path, closed} {
		if runs := scriboRuns(t, path); runs != "0" || scalar(t, path, "SELECT count(*) FROM sqlite_schema WHERE name = 'input_signals'") != "0" {
			t.Errorf("%s: a refused import wrote to the database: %s runs", path, runs)
		}
	}
}

func TestConcurrentImportsOfIdentityNeverTakeBackWhatTheyDidNotCompare(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql")
	contradicting, partial := somalierPairs(t, "2 3 0.99 9000"), somalierPairs(t, "1 2 0.99 9000")
	groups := writeTemp(t, "individuals.txt", oneAndTwo)

	var running sync.WaitGroup
	outcomes := make([]result, 16)
	for i := range outcomes {
		file := []string{contradicting, partial}[i%2]
		running.Go(func() {
			outcomes[i] = runScriboNoFatal("ingest", "somalier", "--db", path, "--groups", groups, "--busy-timeout", "60000", file)
		})
	}
	running.Wait()

	for i, got := range outcomes {
		if got.ExitCode != 0 || got.Stdout != "" {
			t.Errorf("import %d: %+v", i, got)
		}
	}
	const second = "input_root = '" + oldRoot + "'"
	if got := scalar(t, path, "SELECT count(*) FROM input_signals WHERE signal = 'identity_mismatch' AND "+second); got != "8" {
		t.Errorf("%s mismatches, want one for each import that saw it", got)
	}
	if got := scalar(t, path, `SELECT count(*) FROM input_signals WHERE signal = 'identity_confirmed' AND `+second+`
		AND id > (SELECT min(id) FROM input_signals WHERE signal = 'identity_mismatch' AND `+second+`)`); got != "0" {
		t.Errorf("%s imports took back a mismatch whose pair they did not compare", got)
	}
	requireIntegrity(t, path)
}
