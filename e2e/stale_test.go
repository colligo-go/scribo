package e2e

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	cohortTable = `CREATE TABLE cohort (name TEXT UNIQUE, reads INTEGER)`
	staleHeader = "table\trecord_key\tfields\treason\tpath\n"
	oldFastq    = "ena/PRJEB0001/SRR0000002.fastq.gz"
	oldRoot     = "80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d"
	newFastq    = "4fab9da8/SRR0000002.fastq.gz"
)

func stale(t *testing.T, path string, args ...string) result {
	t.Helper()
	return runScribo(t, append([]string{"stale", "--db", path}, args...)...)
}

func requireStale(t *testing.T, got result, records int, lines ...string) {
	t.Helper()
	message := fmt.Sprintf("ERROR [stale_results]: %d records are stale\n", records)
	if records == 1 {
		message = "ERROR [stale_results]: 1 record is stale\n"
	}
	exit := 3
	if records == 0 {
		exit, message = 0, ""
	}
	want := staleHeader + strings.Join(append(lines, ""), "\n")
	if got.ExitCode != exit || got.Stdout != want || !strings.HasPrefix(got.Stderr, message) || (records == 0 && got.Stderr != "") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant exit %d, stderr %q, stdout:\n%s", got.ExitCode, got.Stderr, got.Stdout, exit, message, want)
	}
}

func write(t *testing.T, path, table string, args ...string) {
	t.Helper()
	got := runScribo(t, append([]string{"upsert", "--db", path, "--table", table}, args...)...)
	if got.ExitCode != 0 {
		t.Fatalf("upsert %v: %+v", args, got)
	}
}

func writtenStudy(t *testing.T, dump string, statements ...string) string {
	t.Helper()
	path := colligoStudy(t, dump, append([]string{studyTable, cohortTable}, statements...)...)
	write(t, path, "rnaseq_qc", "--sample", "SRR0000001", "Mapped_Reads=40", "note=ok",
		"--input", fastq(path, "SRR0000001_1.fastq.gz"), "--input", fastq(path, "SRR0000001_2.fastq.gz"))
	write(t, path, "rnaseq_qc", "--sample", "SRR0000002", "Mapped_Reads=30", "note=ok", "--input", fastq(path, "SRR0000002.fastq.gz"))
	write(t, path, "rnaseq_qc", "--sample", "SRR0000003", "Mapped_Reads=20", "--input", fastq(path, "SRR0000003.fastq.gz"))
	return path
}

func TestStaleFollowsAReplacedFastqThroughTheResultsBuiltOnIt(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "replaced.sql")
	write(t, path, "cohort", "--key", "name=all", "reads=90", "--input-result", "rnaseq_qc:sample=SRR0000001", "--input-result", "rnaseq_qc:sample=SRR0000002")
	write(t, path, "cohort", "--key", "name=report", "reads=1", "--input-result", "cohort:name=all")
	write(t, path, "cohort", "--key", "name=others", "reads=60", "--input-result", "rnaseq_qc:sample=SRR0000001")
	const s2 = `rnaseq_qc:[["sample","SRR0000002"]]`
	const all = `cohort:[["name","all"]]`
	before := snapshot(t, path, "rnaseq_qc", "cohort", "result_inputs", "tool_runs")

	requireStale(t, stale(t, path), 3,
		`cohort	[["name","all"]]	reads	file_superseded	`+s2+` → `+oldFastq,
		`cohort	[["name","report"]]	reads	file_superseded	`+all+` → `+s2+` → `+oldFastq,
		`rnaseq_qc	[["sample","SRR0000002"]]	Mapped_Reads,note	file_superseded	`+oldFastq)
	requireStale(t, stale(t, path, "--table", "rnaseq_qc"), 1,
		`rnaseq_qc	[["sample","SRR0000002"]]	Mapped_Reads,note	file_superseded	`+oldFastq)

	if after := snapshot(t, path, "rnaseq_qc", "cohort", "result_inputs", "tool_runs"); after != before {
		t.Errorf("stale wrote to the database:\nbefore %s\nafter  %s", before, after)
	}

	write(t, path, "rnaseq_qc", "--sample", "SRR0000002", "Mapped_Reads=31", "note=ok", "--input", fastq(path, newFastq))
	requireStale(t, stale(t, path), 2,
		`cohort	[["name","all"]]	reads	result_changed	`+s2,
		`cohort	[["name","report"]]	reads	result_changed	`+all+` → `+s2)

	write(t, path, "cohort", "--key", "name=all", "reads=91", "--input-result", "rnaseq_qc:sample=SRR0000001", "--input-result", "rnaseq_qc:sample=SRR0000002")
	requireStale(t, stale(t, path), 1, `cohort	[["name","report"]]	reads	result_changed	`+all)

	write(t, path, "cohort", "--key", "name=report", "reads=1", "--input-result", "cohort:name=all")
	requireStale(t, stale(t, path), 0)
}

func TestStaleAsJSON(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "replaced.sql", "UPDATE samples SET source_status = 'suppressed' WHERE accession = 'SRR0000003'")
	write(t, path, "cohort", "--key", "name=<all>", "reads=90", "--input-result", "rnaseq_qc:sample=SRR0000002")

	got := stale(t, path, "--format", "json")

	want := `{"table":"cohort","record_key":[["name","<all>"]],"fields":["reads"],"reason":"file_superseded","path":[{"table":"rnaseq_qc","record_key":[["sample","SRR0000002"]]},{"file":"` + oldFastq + `","root":"` + oldRoot + `"}]}
{"table":"rnaseq_qc","record_key":[["sample","SRR0000002"]],"fields":["Mapped_Reads","note"],"reason":"file_superseded","path":[{"file":"` + oldFastq + `","root":"` + oldRoot + `"}]}
{"table":"rnaseq_qc","record_key":[["sample","SRR0000003"]],"fields":["Mapped_Reads"],"reason":"sample_withdrawn","path":[{"file":"ena/PRJEB0001/SRR0000003.fastq.gz","root":"ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c"},{"accession":"SRR0000003"}]}
`
	if got.ExitCode != 3 || got.Stdout != want {
		t.Errorf("exit %d, stdout:\n%s\nwant:\n%s", got.ExitCode, got.Stdout, want)
	}
	requireStale(t, stale(t, path, "--table", "rnaseq_qc"), 2,
		`rnaseq_qc	[["sample","SRR0000002"]]	Mapped_Reads,note	file_superseded	`+oldFastq,
		`rnaseq_qc	[["sample","SRR0000003"]]	Mapped_Reads	sample_withdrawn	ena/PRJEB0001/SRR0000003.fastq.gz → SRR0000003`)
}

func TestAFieldIsStaleByItsOwnInputs(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "replaced.sql")
	write(t, path, "rnaseq_qc", "--sample", "SRR0000002", "Mapped_Reads=31", "--input", fastq(path, newFastq))
	line := `rnaseq_qc	[["sample","SRR0000002"]]	note	file_superseded	` + oldFastq
	requireStale(t, stale(t, path), 1, line)

	mustExec(t, path, `INSERT INTO input_signals (run_id, input_root, signal, source, detail, created_at)
		VALUES (5, 'ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c', 'identity_mismatch', 'somalier', '{}', '2026-12-23T00:00:00.000Z')`)
	requireStale(t, stale(t, path), 2, line, `rnaseq_qc	[["sample","SRR0000003"]]	Mapped_Reads	identity_mismatch	ena/PRJEB0001/SRR0000003.fastq.gz`)
}

func TestStaleListsOnlyRecordsThatAreInTheirTable(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "replaced.sql", `CREATE TABLE gone (sample TEXT UNIQUE, n INTEGER)`)
	write(t, path, "gone", "--sample", "SRR0000002", "n=1", "--input", fastq(path, "SRR0000002.fastq.gz"))
	write(t, path, "cohort", "--key", "name=all", "reads=90", "--input-result", "rnaseq_qc:sample=SRR0000002")
	mustExec(t, path, "DROP TABLE gone")
	mustExec(t, path, "DELETE FROM rnaseq_qc WHERE sample = 'SRR0000002'")

	requireStale(t, stale(t, path), 1, `cohort	[["name","all"]]	reads	result_changed	rnaseq_qc:[["sample","SRR0000002"]]`)
}

func TestStaleSeesAUsedResultThatChangedOutsideScribo(t *testing.T) {
	t.Parallel()
	const all, report = `cohort	[["name","all"]]	reads	result_changed	`, `cohort	[["name","report"]]	reads	result_changed	`
	const s1 = `rnaseq_qc:[["sample","SRR0000001"]]`
	for _, tt := range []struct {
		name       string
		statements []string
		stale      bool
	}{
		{"an edit", []string{"UPDATE rnaseq_qc SET Mapped_Reads = 41 WHERE sample = 'SRR0000001'"}, true},
		{"a value erased", []string{"UPDATE rnaseq_qc SET note = NULL WHERE sample = 'SRR0000001'"}, true},
		{"the record deleted", []string{"DELETE FROM rnaseq_qc WHERE sample = 'SRR0000001'"}, true},
		{"the table dropped", []string{"DROP TABLE rnaseq_qc"}, true},
		{"the key column renamed", []string{"ALTER TABLE rnaseq_qc RENAME COLUMN sample TO name"}, true},
		{"an edit that was undone", []string{"UPDATE rnaseq_qc SET Mapped_Reads = 41", "UPDATE rnaseq_qc SET Mapped_Reads = 40 WHERE sample = 'SRR0000001'"}, false},
		{"an edit of another record", []string{"UPDATE rnaseq_qc SET Mapped_Reads = 41 WHERE sample = 'SRR0000003'"}, false},
		{"a field Scribo never wrote", []string{"UPDATE rnaseq_qc SET Assigned_Reads = 5"}, false},
		{"a column dropped", []string{"ALTER TABLE rnaseq_qc DROP COLUMN note"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writtenStudy(t, "study.sql")
			write(t, path, "cohort", "--key", "name=all", "reads=40", "--input-result", "rnaseq_qc:sample=SRR0000001")
			write(t, path, "cohort", "--key", "name=report", "reads=1", "--input-result", "cohort:name=all")
			requireStale(t, stale(t, path), 0)

			for _, statement := range tt.statements {
				mustExec(t, path, statement)
			}

			flag := "0"
			if tt.stale {
				flag = "1"
				requireStale(t, stale(t, path), 2, all+s1, report+`cohort:[["name","all"]] → `+s1)
			} else {
				requireStale(t, stale(t, path), 0)
			}
			want := "name\t_stale\nall\t" + flag + "\nreport\t" + flag + "\n"
			if got := requireOutput(t, runScribo(t, "query", "--db", path, "--table", "cohort", "--fields", "name", "--with-staleness")); got != want {
				t.Errorf("query = %q, want %q", got, want)
			}
		})
	}
}

func TestAResultChangedOutsideScriboIsCurrentAgainOnceItIsUsedAgain(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "study.sql")
	useIt := []string{"--key", "name=all", "reads=40", "--input-result", "rnaseq_qc:sample=SRR0000001"}
	write(t, path, "cohort", useIt...)
	mustExec(t, path, "UPDATE rnaseq_qc SET Mapped_Reads = 41 WHERE sample = 'SRR0000001'")
	line := `cohort	[["name","all"]]	reads	result_changed	rnaseq_qc:[["sample","SRR0000001"]]`
	requireStale(t, stale(t, path), 1, line)

	write(t, path, "rnaseq_qc", "--sample", "SRR0000001", "note=ok")
	requireStale(t, stale(t, path), 1, line)

	write(t, path, "cohort", useIt...)
	requireStale(t, stale(t, path), 0)
}

func TestStaleSeesAUsedResultWrittenByTheOtherKeyOfItsTable(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", twoKeyTable, cohortTable)
	write(t, path, "qc", "--key", "sample=S1", "reads=10")
	write(t, path, "cohort", "--key", "name=all", "reads=10", "--input-result", "qc:sample=S1")
	mustExec(t, path, `INSERT INTO qc_history (run_id, record_key, field, old_value, old_is_null, new_value, new_is_null, source, changed_at)
		SELECT run_id, '[["id","1"]]', field, '10', 0, '99', 0, 'scribo', changed_at FROM qc_history`)
	mustExec(t, path, "UPDATE qc SET reads = 99")

	requireStale(t, stale(t, path), 1, `cohort	[["name","all"]]	reads	result_changed	qc:[["sample","S1"]]`)
}

func TestStaleFindsARecordByItsCanonicalKey(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "replaced.sql",
		`CREATE TABLE lanes (sample TEXT COLLATE NOCASE, lane INTEGER, n INTEGER, id INTEGER PRIMARY KEY, UNIQUE(sample, lane))`)
	write(t, path, "lanes", "--key", "sample=s2", "--key", "lane=01", "n=1", "--input", fastq(path, "SRR0000002.fastq.gz"))
	mustExec(t, path, "UPDATE lanes SET sample = 'S2'")

	got := stale(t, path)

	if got.ExitCode != 3 || strings.Count(got.Stdout, "\n") != 2 || !strings.Contains(got.Stdout, `["lane","1"]`) {
		t.Errorf("stale = %+v, want the one record", got)
	}
}

func TestQueryAndExportWithStaleness(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "replaced.sql", "INSERT INTO rnaseq_qc (sample, Mapped_Reads) VALUES ('by hand', 7)", "CREATE TABLE odd (_stale TEXT UNIQUE, note TEXT)", "CREATE TABLE keyless (note TEXT)", "INSERT INTO keyless VALUES ('a')")

	want := "Mapped_Reads\t_stale\n40\t0\n30\t1\n20\t0\n7\t\\N\n"
	if got := requireOutput(t, queryQC(t, path, "--fields", "Mapped_Reads", "--with-staleness")); got != want {
		t.Errorf("query = %q, want %q", got, want)
	}
	out := filepath.Join(t.TempDir(), "out.csv")
	requireSuccess(t, runScribo(t, "export", "--db", path, "--table", "rnaseq_qc", "--where", "Mapped_Reads<35", "--with-staleness", "--format", "json", "--out", out))
	exported, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"sample":"SRR0000002","Mapped_Reads":"30","Assigned_Reads":null,"Alignment_Rate":null,"note":"ok","_stale":"1"}` + "\n"; !strings.HasPrefix(string(exported), want) || strings.Count(string(exported), "\n") != 3 {
		t.Errorf("export = %s\nwant it to start with %s", exported, want)
	}
	if got := requireOutput(t, runScribo(t, "query", "--db", path, "--table", "keyless", "--with-staleness")); got != "note\t_stale\na\t\\N\n" {
		t.Errorf("without a unique key = %q", got)
	}
	requireFailure(t, runScribo(t, "query", "--db", path, "--table", "odd", "--with-staleness"), 1, "usage")
	if got := requireOutput(t, runScribo(t, "query", "--db", path, "--table", "odd", "--fields", "note", "--with-staleness")); got != "note\t_stale\n" {
		t.Errorf("query without the column of that name = %q", got)
	}
}

func TestStalenessNeedsAColligoStudy(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	for _, args := range [][]string{
		{"stale", "--db", path},
		{"query", "--db", path, "--table", "rnaseq_qc", "--with-staleness"},
	} {
		got := runScribo(t, args...)
		requireFailure(t, got, 2, "colligo_required")
		if !strings.Contains(got.Stderr, "staleness cannot be told: the database has no Colligo study") {
			t.Errorf("stderr = %q", got.Stderr)
		}
	}
}

func TestStaleRefusals(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable)
	taken := filepath.Join(t.TempDir(), "taken.csv")
	if err := os.WriteFile(taken, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		exit int
		code string
		want string
	}{
		{"unknown table", []string{"--table", "rnaseq"}, 2, "table_not_found", `did you mean "rnaseq_qc"?`},
		{"reserved table", []string{"--table", "files"}, 2, "reserved_table", "files"},
		{"empty table", []string{"--table", ""}, 1, "usage", "--table needs a name"},
		{"format", []string{"--format", "csv"}, 1, "usage", "--format must be tsv or json"},
		{"no template", []string{"--samplesheet", "a.csv"}, 1, "usage", "--samplesheet needs --template nfcore-rnaseq"},
		{"another template", []string{"--samplesheet", "a.csv", "--template", "nfcore-chipseq"}, 1, "usage", `not "nfcore-chipseq"`},
		{"template alone", []string{"--template", "nfcore-rnaseq"}, 1, "usage", "--samplesheet, which is missing"},
		{"overwrite alone", []string{"--overwrite"}, 1, "usage", "--samplesheet, which is missing"},
		{"empty samplesheet", []string{"--samplesheet", "", "--template", "nfcore-rnaseq"}, 1, "usage", "--samplesheet needs a path"},
		{"samplesheet that exists", []string{"--samplesheet", taken, "--template", "nfcore-rnaseq"}, 4, "file_exists", "--overwrite"},
		{"samplesheet nowhere", []string{"--samplesheet", filepath.Join(taken, "a", "b.csv"), "--template", "nfcore-rnaseq"}, 5, "io_error", "cannot write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stale(t, path, tt.args...)
			requireFailure(t, got, tt.exit, tt.code)
			if !strings.Contains(got.Stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", got.Stderr, tt.want)
			}
		})
	}
	requireFailure(t, runScribo(t, "stale"), 1, "usage")
	if content, err := os.ReadFile(taken); err != nil || string(content) != "mine" {
		t.Errorf("the file that was there now holds %q, %v", content, err)
	}
}

func readSheet(t *testing.T, path string) [][]string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func requireRnaseqAccepts(t *testing.T, rows [][]string) {
	t.Helper()
	content, err := os.ReadFile("../testdata/nf-core/rnaseq-3.28.0-schema_input.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Items struct {
			Properties map[string]struct {
				Pattern string
				Enum    []string
				Exists  bool
			}
			Required []string
		}
	}
	if err := json.Unmarshal(content, &schema); err != nil {
		t.Fatal(err)
	}
	if len(schema.Items.Required) == 0 {
		t.Fatal("the schema requires nothing: it was not read")
	}
	for _, name := range schema.Items.Required {
		if !slices.Contains(rows[0], name) {
			t.Errorf("the samplesheet has no column %s", name)
		}
	}
	for _, row := range rows[1:] {
		for i, value := range row {
			property, known := schema.Items.Properties[rows[0][i]]
			switch {
			case !known:
				t.Errorf("the schema has no column %s", rows[0][i])
			case value == "" && slices.Contains(schema.Items.Required, rows[0][i]):
				t.Errorf("%v: %s is required", row, rows[0][i])
			case value == "":
			case !regexp.MustCompile(property.Pattern).MatchString(value):
				t.Errorf("%s %q does not match %s", rows[0][i], value, property.Pattern)
			case property.Enum != nil && !slices.Contains(property.Enum, value):
				t.Errorf("%s %q is not one of %v", rows[0][i], value, property.Enum)
			case property.Exists:
				if _, err := os.Stat(value); err != nil {
					t.Error(err)
				}
			}
		}
	}
}

func TestStaleWritesTheSamplesheetOfTheSamplesToRunAgain(t *testing.T) {
	t.Parallel()
	again := `INSERT INTO files SELECT 'again', sample_id, origin, url, 0, 'ena/PRJEB0001/again/SRR0000001_1.fastq.gz', NULL, format, format_confidence,
		size_expected, md5_expected, sha256_expected, reads_expected, bases_expected, 'another root', outboard_path, etag, last_modified, pair_id, id, 'done', attempts,
		last_verified_at, verified_size, verified_mtime, verified_inode, created_at, updated_at FROM files WHERE path LIKE '%SRR0000001_1.fastq.gz'`
	path := writtenStudy(t, "replaced.sql", again, "UPDATE files SET status = 'superseded' WHERE path = 'ena/PRJEB0001/SRR0000001_1.fastq.gz'")
	if err := os.Mkdir(fastq(path, "again"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fastq(path, "again/SRR0000001_1.fastq.gz"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	sheet := filepath.Join(t.TempDir(), "again.csv")

	got := stale(t, path, "--samplesheet", sheet, "--template", "nfcore-rnaseq")

	if got.ExitCode != 3 || strings.Contains(got.Stderr, "WARNING") || strings.Count(got.Stdout, "\n") != 3 {
		t.Errorf("stale = %+v", got)
	}
	rows := readSheet(t, sheet)
	want := [][]string{
		{"sample", "fastq_1", "fastq_2", "strandedness"},
		{"SRR0000001", fastq(path, "again/SRR0000001_1.fastq.gz"), fastq(path, "SRR0000001_2.fastq.gz"), "auto"},
		{"SRR0000002", fastq(path, newFastq), "", "auto"},
	}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Errorf("samplesheet = %v\nwant %v", rows, want)
	}
	requireRnaseqAccepts(t, rows)

	requireFailure(t, stale(t, path, "--samplesheet", sheet, "--template", "nfcore-rnaseq"), 4, "file_exists")
	write(t, path, "rnaseq_qc", "--sample", "SRR0000002", "Mapped_Reads=31", "note=ok", "--input", fastq(path, newFastq))
	if got := stale(t, path, "--samplesheet", sheet, "--template", "nfcore-rnaseq", "--overwrite"); got.ExitCode != 3 {
		t.Errorf("stale --overwrite = %+v", got)
	}
	if rows := readSheet(t, sheet); fmt.Sprint(rows) != fmt.Sprint(want[:2]) {
		t.Errorf("samplesheet after one sample was written again = %v, want %v", rows, want[:2])
	}
}

func TestASampleThatRunningAgainWouldNotClearIsLeftOutOfTheSamplesheet(t *testing.T) {
	t.Parallel()
	path := writtenStudy(t, "study.sql", "UPDATE files SET status = 'invalid' WHERE path LIKE '%SRR0000001_2%'",
		"UPDATE samples SET source_status = 'suppressed' WHERE accession = 'SRR0000003'")
	sheet := filepath.Join(t.TempDir(), "again.csv")

	got := stale(t, path, "--samplesheet", sheet, "--template", "nfcore-rnaseq")

	for _, want := range []string{
		"WARNING [sheet_incomplete]: sample SRR0000001 is not in the samplesheet\n→ ena/PRJEB0001/SRR0000001_2.fastq.gz is invalid in Colligo\n",
		"WARNING [sheet_incomplete]: sample SRR0000003 is not in the samplesheet\n→ the source withdrew SRR0000003\n",
		"ERROR [stale_results]: 2 records are stale\n",
	} {
		if !strings.Contains(got.Stderr, want) {
			t.Errorf("stderr = %q, want %q", got.Stderr, want)
		}
	}
	if content, err := os.ReadFile(sheet); err != nil || string(content) != "sample,fastq_1,fastq_2,strandedness\n" {
		t.Errorf("samplesheet = %q, %v, want only the header", content, err)
	}
}
