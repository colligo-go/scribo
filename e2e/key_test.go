package e2e

import (
	"fmt"
	"strings"
	"testing"
)

func TestUpsertPartialKeyIsRefusedAndWritesNothing(t *testing.T) {
	t.Parallel()
	path := seeded(t)
	before := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "tool_runs")

	got := upsert(t, path, "--key", "sample=S1", "note=changed")

	requireFailure(t, got, 2, "key_mismatch")
	if !strings.Contains(got.Stderr, "replicate is missing") {
		t.Errorf("stderr = %q, want it to name the missing column", got.Stderr)
	}
	if after := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "tool_runs"); after != before {
		t.Errorf("state changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestUpsertPartialKeyWritesNoRunOnAFreshDatabase(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable)

	requireFailure(t, upsert(t, path, "--key", "sample=S1", "note=x"), 2, "key_mismatch")

	if got := scalar(t, path, "SELECT count(*) FROM sqlite_schema WHERE name IN ('tool_runs', 'rnaseq_qc_history')"); got != "0" {
		t.Errorf("tables created by a refused key = %s, want 0", got)
	}
}

func TestPartialKeyDoesNotSplitTheHistory(t *testing.T) {
	t.Parallel()
	path := seeded(t)

	requireFailure(t, upsert(t, path, "--key", "sample=S1", "note=changed"), 2, "key_mismatch")

	if got := scalar(t, path, "SELECT count(DISTINCT record_key) FROM rnaseq_qc_history"); got != "1" {
		t.Errorf("record keys in the history = %s, want 1", got)
	}
	if got := scalar(t, path, "SELECT note FROM rnaseq_qc"); got != "ok" {
		t.Errorf("note = %s, want the value of the full-key write", got)
	}
	requireSuccess(t, upsertS1(t, path, "note=again"))
	if got := scalar(t, path, "SELECT count(*) FROM rnaseq_qc_history WHERE source = 'reconciled'"); got != "0" {
		t.Errorf("reconciled rows = %s, want 0", got)
	}
}

func TestLogPartialKeyIsRefused(t *testing.T) {
	t.Parallel()
	path := seeded(t)

	got := runScribo(t, "log", "--db", path, "--table", "rnaseq_qc", "--key", "sample=S1")

	requireFailure(t, got, 2, "key_mismatch")
}

func TestKeyOnATableWithoutUniqueKeyIsRefused(t *testing.T) {
	t.Parallel()
	path := newDB(t, `CREATE TABLE rnaseq_qc (sample TEXT, replicate INTEGER, note TEXT)`)

	requireFailure(t, upsertS1(t, path, "note=a"), 2, "no_unique_key")
	requireFailure(t, runScribo(t, "log", "--db", path, "--table", "rnaseq_qc", "--key", "sample=S1", "--key", "replicate=1"), 2, "no_unique_key")

	if got := scalar(t, path, "SELECT count(*) FROM sqlite_schema WHERE name IN ('tool_runs', 'rnaseq_qc_history')"); got != "0" {
		t.Errorf("tables created by a refused key = %s, want 0", got)
	}
}

const twoKeyTable = `CREATE TABLE qc (id INTEGER PRIMARY KEY, sample TEXT UNIQUE, reads INTEGER)`

func requireOtherKeyRefused(t *testing.T, path, used, refused string) {
	t.Helper()
	before := snapshot(t, path, "qc", "result_inputs")
	for name, args := range map[string][]string{
		"upsert":       {"upsert", "--db", path, "--table", "qc", "--key", refused, "reads=99"},
		"dry run":      {"upsert", "--db", path, "--table", "qc", "--key", refused, "reads=99", "--dry-run"},
		"log":          {"log", "--db", path, "--table", "qc", "--key", refused},
		"input result": {"upsert", "--db", path, "--table", "rnaseq_qc", "--key", "sample=all", "note=x", "--input-result", "qc:" + refused},
	} {
		got := runScribo(t, args...)
		want := fmt.Sprintf("the records of qc are kept by (%s), not by (%s)\n", strings.Split(used, "=")[0], strings.Split(refused, "=")[0])
		if got.ExitCode != 2 || got.Stdout != "" || !strings.Contains(got.Stderr, "ERROR [key_mismatch]: "+want) {
			t.Errorf("%s by %s: %+v, want exit 2 [key_mismatch] %q", name, refused, got, want)
		}
	}
	if after := snapshot(t, path, "qc", "result_inputs"); after != before {
		t.Errorf("a refused key changed the database:\nbefore %s\nafter  %s", before, after)
	}
}

func TestATableIsKeptByTheFirstUniqueKeyUsed(t *testing.T) {
	t.Parallel()
	for used, refused := range map[string]string{"sample=S1": "id=1", "id=1": "sample=S1"} {
		t.Run(used, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, twoKeyTable, studyTable, "INSERT INTO qc VALUES (1, 'S1', 5)")
			write(t, path, "qc", "--key", used, "reads=10")

			requireOtherKeyRefused(t, path, used, refused)

			write(t, path, "qc", "--key", used, "reads=11")
			if got := scalar(t, path, "SELECT count(DISTINCT record_key) FROM qc_history"); got != "1" {
				t.Errorf("record keys of the one row = %s, want 1", got)
			}
		})
	}
}

func TestAnyUseOfATableFixesItsKey(t *testing.T) {
	t.Parallel()
	bam := writeTemp(t, "S1.bam", "abc")
	for name, use := range map[string][]string{
		"the inputs of a value that did not change": {"qc", "--key", "sample=S1", "reads=10", "--input", bam},
		"a record used as an input":                 {"rnaseq_qc", "--key", "sample=all", "note=x", "--input-result", "qc:sample=S1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, twoKeyTable, studyTable, "INSERT INTO qc VALUES (1, 'S1', 10)", "INSERT INTO rnaseq_qc (sample, note) VALUES ('all', 'x')")
			write(t, path, use[0], use[1:]...)

			requireOtherKeyRefused(t, path, "sample=S1", "id=1")
		})
	}
}

func TestOneWriteCannotNameATableByTwoKeys(t *testing.T) {
	t.Parallel()
	for name, args := range map[string][]string{
		"two inputs":             {"--table", "rnaseq_qc", "--key", "sample=all", "note=x", "--input-result", "qc:sample=S1", "--input-result", "qc:id=2"},
		"a record and its input": {"--table", "qc", "--key", "sample=S1", "reads=11", "--input-result", "qc:id=2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, twoKeyTable, studyTable, "INSERT INTO qc VALUES (1, 'S1', 10), (2, 'S2', 20)")
			before := snapshot(t, path, "qc", "rnaseq_qc")

			got := runScribo(t, append([]string{"upsert", "--db", path}, args...)...)

			requireFailure(t, got, 2, "key_mismatch")
			if !strings.Contains(got.Stderr, "the records of qc are kept by (sample), not by (id)") {
				t.Errorf("stderr = %q", got.Stderr)
			}
			if after := snapshot(t, path, "qc", "rnaseq_qc"); after != before || count(t, path, "result_inputs") != "0" {
				t.Errorf("a refused write changed the database:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

func TestATableRebuiltWithOtherKeysIsNotLockedByTheOldOne(t *testing.T) {
	t.Parallel()
	path := newDB(t, twoKeyTable, studyTable)
	write(t, path, "qc", "--key", "id=1", "sample=S1", "reads=10")
	for _, statement := range []string{
		"CREATE TABLE rebuilt (code TEXT UNIQUE, sample TEXT UNIQUE, reads INTEGER)",
		"INSERT INTO rebuilt SELECT 'C1', sample, reads FROM qc",
		"DROP TABLE qc",
		"ALTER TABLE rebuilt RENAME TO qc",
	} {
		mustExec(t, path, statement)
	}

	write(t, path, "qc", "--key", "sample=S1", "reads=11")

	requireOtherKeyRefused(t, path, "sample=S1", "code=C1")
}

func TestKeyOfACaseInsensitiveColumnIsOneRecord(t *testing.T) {
	t.Parallel()
	path := newDB(t, `CREATE TABLE rnaseq_qc (sample TEXT COLLATE NOCASE, note TEXT, UNIQUE(sample))`)

	requireSuccess(t, upsert(t, path, "--key", "sample=Srr1", "note=a"))
	requireSuccess(t, upsert(t, path, "--key", "sample=SRR1", "note=b"))

	if got := fmt.Sprint(query(t, path, "SELECT sample, note FROM rnaseq_qc")); got != "[[Srr1 b]]" {
		t.Errorf("rows = %s, want the one row with its first spelling", got)
	}
	want := `[[[["sample","SRR1"]] NULL a scribo] [[["sample","SRR1"]] a b scribo]]`
	if got := fmt.Sprint(query(t, path, "SELECT record_key, old_value, new_value, source FROM rnaseq_qc_history ORDER BY id")); got != want {
		t.Errorf("history = %s, want %s", got, want)
	}
	got := runScribo(t, "log", "--db", path, "--table", "rnaseq_qc", "--key", "sample=srr1")
	if lines := requireData(t, got); len(lines) != 3 {
		t.Errorf("log printed %q, want the header and both writes", lines)
	}
}

func TestKeyThatSQLiteWouldTurnIntoAnotherNumberIsRefused(t *testing.T) {
	t.Parallel()
	path := newDB(t, `CREATE TABLE rnaseq_qc (sample STRING, note TEXT, UNIQUE(sample))`)
	requireSuccess(t, upsert(t, path, "--key", "sample=12", "note=a"))
	before := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "tool_runs")

	for given, message := range map[string]string{
		"0012":   `sample is STRING, and SQLite would store "0012" as the number 12`,
		"12E456": `sample is STRING, and SQLite reads "12E456" as a number too large to store`,
	} {
		for _, args := range [][]string{
			{"upsert", "--db", path, "--table", "rnaseq_qc", "--key", "sample=" + given, "note=b"},
			{"log", "--db", path, "--table", "rnaseq_qc", "--key", "sample=" + given},
		} {
			got := runScribo(t, args...)
			requireFailure(t, got, 3, "invalid_value")
			if !strings.Contains(got.Stderr, message+"\n→ declare the column TEXT") {
				t.Errorf("%s: stderr = %q, want %q and the fix", args[0], got.Stderr, message)
			}
		}
	}
	if after := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "tool_runs"); after != before {
		t.Errorf("state changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestRefusedNumbersExplainTheFix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		field string
		value string
		want  string
	}{
		{"percent into real", "Alignment_Rate", "94.3%", "→ drop the % sign: 94.3\n"},
		{"percent into integer", "Mapped_Reads", "12%", "→ drop the % sign: 12\n"},
		{"decimal percent into integer", "Mapped_Reads", "94.3%", "→ drop the % sign\n"},
		{"thousands by commas", "Alignment_Rate", "12,000,000", "→ drop the thousands separators: 12000000\n"},
		{"thousands by spaces", "Alignment_Rate", "12 000 000", "→ drop the thousands separators: 12000000\n"},
		{"ambiguous", "Alignment_Rate", "1,234", "→ use a dot as the decimal separator (1.234) or drop the thousands separator (1234)\n"},
		{"comma as decimal point", "Alignment_Rate", "94,3", "→ use a dot as the decimal separator: 94.3\n"},
		{"negative comma as decimal point", "Alignment_Rate", "-0,5", "→ use a dot as the decimal separator: -0.5\n"},
		{"word has no hint", "Alignment_Rate", "abc", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, qcTable)

			got := upsertS1(t, path, tt.field+"="+tt.value)

			requireFailure(t, got, 3, "invalid_value")
			lines := strings.SplitN(got.Stderr, "\n", 2)
			if lines[1] != tt.want {
				t.Errorf("context lines = %q, want %q", lines[1], tt.want)
			}
		})
	}
}

func TestMissingTableSuggestsANearbyOne(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable)

	got := runScribo(t, "upsert", "--db", path, "--table", "rnaseqqc", "--key", "sample=S1", "--key", "replicate=1", "note=x")

	requireFailure(t, got, 2, "table_not_found")
	if !strings.Contains(got.Stderr, `→ did you mean "rnaseq_qc"?`) {
		t.Errorf("stderr = %q, want the suggestion", got.Stderr)
	}
	if strings.Contains(got.Stderr, "schema") {
		t.Errorf("stderr = %q, a near match needs no hint about creating a table", got.Stderr)
	}
}

func TestTableNameInAnotherCaseIsRefusedByEveryCommand(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable)
	key := []string{"--key", "sample=S1", "--key", "replicate=1"}

	for name, args := range map[string][]string{
		"upsert":   append([]string{"upsert", "--db", path, "--table", "RNASEQ_QC", "note=x"}, key...),
		"dry-run":  append([]string{"upsert", "--db", path, "--table", "RNASEQ_QC", "note=x", "--dry-run"}, key...),
		"log":      append([]string{"log", "--db", path, "--table", "RNASEQ_QC"}, key...),
		"query":    {"query", "--db", path, "--table", "RNASEQ_QC"},
		"export":   {"export", "--db", path, "--table", "RNASEQ_QC"},
		"diff":     {"diff", "--db", path, "--table", "RNASEQ_QC", "--run", "1", "--run", "2"},
		"outliers": {"outliers", "--db", path, "--table", "RNASEQ_QC", "--field", "Alignment_Rate"},
		"ingest":   {"ingest", "multiqc", "--db", path, "--table", "RNASEQ_QC", multiqcFixture},
	} {
		got := runScribo(t, args...)
		if got.ExitCode != 2 || !strings.Contains(got.Stderr, "ERROR [table_not_found]") || !strings.Contains(got.Stderr, `→ did you mean "rnaseq_qc"?`) {
			t.Errorf("%s: exit %d, stderr %q, want exit 2 table_not_found naming rnaseq_qc", name, got.ExitCode, got.Stderr)
		}
	}
	if got := scalar(t, path, "SELECT count(*) FROM sqlite_schema WHERE name LIKE '%history%' OR name = 'tool_runs'"); got != "0" {
		t.Errorf("tables created by a refused name = %s, want 0", got)
	}
}

func TestHistoryTableCreatedInAnotherCaseStillWorks(t *testing.T) {
	t.Parallel()
	path := seeded(t)
	mustExec(t, path, "ALTER TABLE rnaseq_qc_history RENAME TO renamed")
	mustExec(t, path, "ALTER TABLE renamed RENAME TO RNASEQ_QC_history")
	mustExec(t, path, "UPDATE rnaseq_qc SET note = 'edited'")

	requireReconcileWarning(t, upsertS1(t, path, "note=again"), "note")

	requireChain(t, path)
	if lines := requireData(t, logS1(t, path, "--field", "note")); len(lines) != 4 {
		t.Errorf("log printed %q, want the header and three changes", lines)
	}
	if got := logS1(t, path, "--field", "note", "--at", "run:1"); got.ExitCode != 0 || !strings.Contains(got.Stdout, "note\tok\t") {
		t.Errorf("log --at run:1: exit %d, stdout %q, stderr %q, want the value of the first run", got.ExitCode, got.Stdout, got.Stderr)
	}
	if lines := requireData(t, runScribo(t, "diff", "--db", path, "--table", "rnaseq_qc", "--run", "1", "--run", "2")); len(lines) != 2 {
		t.Errorf("diff printed %q, want the header and the note", lines)
	}
}

func TestMissingTableListsTheDataTablesOnly(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable, `CREATE TABLE samples_extra (a TEXT, UNIQUE(a))`, `CREATE TABLE samples (id TEXT)`)

	got := runScribo(t, "log", "--db", path, "--table", "zzzzzzzzzz", "--key", "a=1")

	requireFailure(t, got, 2, "table_not_found")
	if !strings.Contains(got.Stderr, "→ tables: rnaseq_qc, samples_extra; scribo schema prints the CREATE TABLE of a new one\n") {
		t.Errorf("stderr = %q, want the data tables without the reserved samples", got.Stderr)
	}
}

func TestMissingTableOnAnEmptyDatabase(t *testing.T) {
	t.Parallel()
	path := newDB(t, `CREATE TABLE gone (a TEXT)`, `DROP TABLE gone`)

	got := runScribo(t, "log", "--db", path, "--table", "x", "--key", "a=1")

	requireFailure(t, got, 2, "table_not_found")
	if !strings.Contains(got.Stderr, "→ the database has no data table yet; scribo schema prints the CREATE TABLE of a new one\n") {
		t.Errorf("stderr = %q", got.Stderr)
	}
}

func TestUpsertWithoutKeyExplainsWhereItGoes(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable)

	got := upsert(t, path, "sample=S1", "Alignment_Rate=94.3")

	requireFailure(t, got, 1, "usage")
	want := "ERROR [usage]: --key is required\n→ the record key goes in --key, for example --key sample=S1\n"
	if got.Stderr != want {
		t.Errorf("stderr = %q, want %q", got.Stderr, want)
	}
}

func TestUpsertWithoutKeyOrArgumentsIsPlainUsage(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable)

	got := upsert(t, path)

	requireFailure(t, got, 1, "usage")
	if !strings.HasPrefix(got.Stderr, "ERROR [usage]: --key is required\n→ run 'scribo upsert --help'") {
		t.Errorf("stderr = %q", got.Stderr)
	}
}

func TestMissingTableSuggestsByPrefix(t *testing.T) {
	t.Parallel()
	path := newDB(t, qcTable)

	got := runScribo(t, "upsert", "--db", path, "--table", "rnaseq", "--key", "sample=S1", "--key", "replicate=1", "note=x")

	requireFailure(t, got, 2, "table_not_found")
	if !strings.Contains(got.Stderr, `→ did you mean "rnaseq_qc"?`) {
		t.Errorf("stderr = %q, want the suggestion by prefix", got.Stderr)
	}
}

func TestKeyMismatchListsSeveralColumnsInPlural(t *testing.T) {
	t.Parallel()
	path := seeded(t)

	got := upsert(t, path, "--key", "note=x", "--key", "run_date=y", "Mapped_Reads=1")

	requireFailure(t, got, 2, "key_mismatch")
	want := "the key of rnaseq_qc is (replicate, sample); replicate, sample are missing; note, run_date are not part of it"
	if !strings.Contains(got.Stderr, want) {
		t.Errorf("stderr = %q, want it to contain %q", got.Stderr, want)
	}
}
