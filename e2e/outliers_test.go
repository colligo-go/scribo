package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	starTable      = `CREATE TABLE star_qc (sample TEXT, tissue TEXT, rate REAL, note TEXT, UNIQUE(sample))`
	outliersHeader = "record_key\tfield\tvalue\tgroup\tgroup_size\tmedian\tmad\tz\n"
	nearNinety     = `INSERT INTO star_qc (sample, tissue, rate) VALUES ('S1','liver',90.1), ('S2','liver',89.7), ('S3','liver',90.4),
		('S4','liver',89.9), ('S5','liver',90.2), ('S6','liver',88.8), ('S7','liver',91), ('S8','liver',90.6), ('S9','liver',89.5)`
	planted = `[["sample","SRR0000001"]]` + "\trate\t5\t\\N\t10\t90\t0.45\t-127.4\n"
)

func outliers(t *testing.T, path string, args ...string) result {
	t.Helper()
	return runScribo(t, append([]string{"outliers", "--db", path, "--table", "star_qc", "--field", "rate"}, args...)...)
}

func plantedStudy(t *testing.T, statements ...string) string {
	t.Helper()
	path := colligoStudy(t, "study.sql", append([]string{starTable, nearNinety}, statements...)...)
	one, two := fastq(path, "SRR0000001_1.fastq.gz"), fastq(path, "SRR0000001_2.fastq.gz")
	requireSuccess(t, runScribo(t, "upsert", "--db", path, "--table", "star_qc", "--sample", "SRR0000001", "--input", one, "--input", two, "rate=5"))
	return path
}

func TestOutliersListsThePlantedSampleAndMarksItsFastqs(t *testing.T) {
	t.Parallel()
	path := plantedStudy(t)
	runs := count(t, path, "tool_runs")

	if got := requireOutput(t, outliers(t, path)); got != outliersHeader+planted {
		t.Errorf("output:\n%s\nwant:\n%s", got, outliersHeader+planted)
	}
	if got := count(t, path, "tool_runs"); got != runs || signals(t, path) != "" {
		t.Errorf("a list wrote to the database: %s runs, signals %q", got, signals(t, path))
	}

	if got := requireOutput(t, outliers(t, path, "--signal")); got != outliersHeader+planted {
		t.Errorf("output with --signal:\n%s\nwant:\n%s", got, outliersHeader+planted)
	}
	detail := ` suspect outlier:rate {"field":"rate","limit":3.5,"mad":0.45,"median":90,"record_key":[["sample","SRR0000001"]],"table":"star_qc","value":5,"z":-127.4}`
	if got, want := signals(t, path), mateOne+detail+"\n"+mateTwo+detail; got != want {
		t.Errorf("signals:\n%s\nwant:\n%s", got, want)
	}
	run := query(t, path, "SELECT exit_code, argv_shape, id = (SELECT max(run_id) FROM input_signals) FROM tool_runs ORDER BY id DESC LIMIT 1")
	if got, want := fmt.Sprint(run), `[[0 {"command":"scribo outliers","flags":["db","field","signal","table"],"args":0} 1]]`; got != want {
		t.Errorf("run = %s, want %s", got, want)
	}
	requireSuccess(t, upsertStar(t, path, "S1", "note=x"))
	if got := runScribo(t, "stale", "--db", path); got.ExitCode != 0 {
		t.Errorf("a suspect input made a result stale: %+v", got)
	}
}

func upsertStar(t *testing.T, path, sample string, args ...string) result {
	t.Helper()
	return runScribo(t, append([]string{"upsert", "--db", path, "--table", "star_qc", "--key", "sample=" + sample}, args...)...)
}

func TestOutliersComparesEachGroupWithItself(t *testing.T) {
	t.Parallel()
	path := newDB(t, starTable, nearNinety, `INSERT INTO star_qc (sample, tissue, rate) VALUES ('B1','brain & cord',50.1), ('B2','brain & cord',49.7), ('B3','brain & cord',50.4),
		('B4','brain & cord',49.9), ('B5','brain & cord',50.2), ('B6','brain & cord',48.8), ('B7','brain & cord',51), ('B8','brain & cord',50.6), ('B9','brain & cord',49.5), ('odd','brain & cord',90.1)`)

	if got := requireOutput(t, outliers(t, path)); strings.Contains(got, "odd") || strings.Count(got, "\n") != 10 {
		t.Errorf("output = %q, want the nine others of the brain: 90.1 is usual in the whole table", got)
	}
	want := outliersHeader + `[["sample","odd"]]` + "\trate\t90.1\tbrain & cord\t10\t50.15\t0.45\t59.88\n"
	if got := requireOutput(t, outliers(t, path, "--group-by", "tissue")); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
	got := requireOutput(t, outliers(t, path, "--group-by", "tissue", "--format", "json"))
	if want := `{"record_key":[["sample","odd"]],"field":"rate","value":"90.1","group":"brain & cord","group_size":10,"median":"50.15","mad":"0.45","z":"59.88"}` + "\n"; got != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}

func TestOutliersSaysWhatItDidNotEvaluate(t *testing.T) {
	t.Parallel()
	path := newDB(t, starTable, nearNinety, `INSERT INTO star_qc (sample, tissue, rate) VALUES ('N1',NULL,5), ('N2',NULL,NULL), ('B1','brain',5), ('T1','liver','n/a')`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 9)
		INSERT INTO star_qc (sample, tissue, rate) SELECT 'F' || i, 'flat', CASE WHEN i < 6 THEN 90 ELSE i END FROM n`)

	got := outliers(t, path, "--group-by", "tissue")

	want := "WARNING [not_evaluated]: [[\"sample\",\"T1\"]]: not evaluated, rate does not hold a number\n" +
		"WARNING [not_evaluated]: tissue brain, tissue NULL: not evaluated, fewer than 8 values of rate\n" +
		"WARNING [not_evaluated]: tissue flat: not evaluated, more than half of the values of rate are the same\n"
	if got.ExitCode != 0 || got.Stdout != outliersHeader || got.Stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", got.ExitCode, got.Stdout, got.Stderr, want)
	}
	empty := newDB(t, starTable)
	if got := outliers(t, empty); got.ExitCode != 0 || got.Stdout != outliersHeader || got.Stderr != "" {
		t.Errorf("an empty table: %+v", got)
	}
}

func TestOutliersIsStrictlyBeyondTheLimit(t *testing.T) {
	t.Parallel()
	path := newDB(t, starTable, `INSERT INTO star_qc (sample, rate) VALUES
		('a',-1), ('b',-1), ('c',-1), ('d',-1), ('e',0), ('f',1), ('g',1), ('h',1), ('i',5)`)

	if got := requireOutput(t, outliers(t, path, "--z", "3.3725")); got != outliersHeader {
		t.Errorf("output = %q: a z equal to the limit is not beyond it", got)
	}
	if got, want := requireOutput(t, outliers(t, path, "--z", "3.3724")), outliersHeader+`[["sample","i"]]`+"\trate\t5\t\\N\t9\t0\t1\t3.373\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestOutliersMarksOnlyWhatMadeTheValue(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", starTable, nearNinety, "CREATE TABLE trimmed (sample TEXT UNIQUE, reads INTEGER)")
	bam := filepath.Join(filepath.Dir(path), "a.bam")
	if err := os.WriteFile(bam, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	one, two := fastq(path, "SRR0000001_1.fastq.gz"), fastq(path, "SRR0000001_2.fastq.gz")
	third := fastq(path, "SRR0000003.fastq.gz")
	trim := func(sample, reads string, inputs ...string) {
		args := []string{"upsert", "--db", path, "--table", "trimmed", "--key", "sample=" + sample, "reads=" + reads}
		for _, input := range inputs {
			args = append(args, "--input", input)
		}
		requireSuccess(t, runScribo(t, args...))
	}
	trim("chain", "10", one, two)
	trim("changed", "10", third)
	requireSuccess(t, upsertStar(t, path, "chain", "rate=80"))
	requireWarnings(t, upsertStar(t, path, "chain", "rate=5", "--input-result", "trimmed:sample=chain", "--input", bam), "input_unverified")
	requireSuccess(t, upsertStar(t, path, "chain", "note=x", "--input", third))
	requireSuccess(t, upsertStar(t, path, "changed", "rate=6", "--input-result", "trimmed:sample=changed"))
	trim("changed", "11", third)
	requireWarnings(t, upsertStar(t, path, "bam", "rate=7", "--input", bam), "input_unverified")
	requireSuccess(t, upsertStar(t, path, "none", "rate=8"))
	for _, sample := range []string{"edited", "found"} {
		requireSuccess(t, upsertStar(t, path, sample, "rate=90", "--input", third))
		mustExec(t, path, "UPDATE star_qc SET rate = 9 WHERE sample = '"+sample+"'")
	}
	requireWarnings(t, upsertStar(t, path, "found", "rate=9"), "history_reconciled")
	mustExec(t, path, "INSERT INTO star_qc (sample, rate) SELECT 'more' || sample, rate FROM star_qc WHERE rate > 80")

	got := outliers(t, path, "--signal")

	want := "WARNING [outlier_unmarked]: [[\"sample\",\"edited\"]], [[\"sample\",\"found\"]]: no input marked, the value was put there outside Scribo\n" +
		"WARNING [outlier_unmarked]: [[\"sample\",\"bam\"]], [[\"sample\",\"changed\"]], [[\"sample\",\"none\"]]: no input marked, the value is linked to no FASTQ of the study\n"
	if got.ExitCode != 0 || got.Stderr != want || strings.Count(got.Stdout, "\n") != 7 {
		t.Errorf("exit %d, stdout:\n%s\nstderr:\n%s\nwant:\n%s", got.ExitCode, got.Stdout, got.Stderr, want)
	}
	var marked []string
	for _, row := range query(t, path, "SELECT input_root, json_extract(detail, '$.record_key') FROM input_signals ORDER BY id") {
		marked = append(marked, strings.Join(row, " "))
	}
	if got, want := strings.Join(marked, "\n"), mateOne+` [["sample","chain"]]`+"\n"+mateTwo+` [["sample","chain"]]`; got != want {
		t.Errorf("marked:\n%s\nwant:\n%s", got, want)
	}
}

func TestOutliersMarksWithTheGroupInTheDetail(t *testing.T) {
	t.Parallel()
	path := plantedStudy(t)
	runs := count(t, path, "tool_runs")
	if got := requireOutput(t, outliers(t, path, "--signal", "--z", "200")); got != outliersHeader {
		t.Errorf("output = %q, want only the header", got)
	}
	if got := count(t, path, "tool_runs"); got != runs {
		t.Errorf("a list with nothing to mark left a run: %s, want %s", got, runs)
	}
	for group, want := range map[string]string{
		"'liver & bile'": ` suspect outlier:rate {"field":"rate","group":"liver & bile","group_by":"tissue","limit":7,"mad":0.45,"median":90,"record_key":[["sample","SRR0000001"]],"table":"star_qc","value":5,"z":-127.4}`,
		"NULL":           ` suspect outlier:rate {"field":"rate","group":null,"group_by":"tissue","limit":7,"mad":0.45,"median":90,"record_key":[["sample","SRR0000001"]],"table":"star_qc","value":5,"z":-127.4}`,
	} {
		mustExec(t, path, "UPDATE star_qc SET tissue = "+group)
		mustExec(t, path, "DELETE FROM input_signals")

		requireOutput(t, outliers(t, path, "--signal", "--z", "7", "--group-by", "tissue"))

		if got, want := signals(t, path), mateOne+want+"\n"+mateTwo+want; got != want {
			t.Errorf("signals:\n%s\nwant:\n%s", got, want)
		}
	}
}

func TestOutliersThatCannotBeMarkedAreNotListed(t *testing.T) {
	t.Parallel()
	path := plantedStudy(t)
	mustExec(t, path, "CREATE TRIGGER full BEFORE INSERT ON input_signals WHEN NEW.input_root = '"+mateTwo+"' BEGIN SELECT RAISE(ABORT, 'no space'); END")

	got := outliers(t, path, "--signal")

	if got.ExitCode == 0 || got.Stdout != "" || signals(t, path) != "" {
		t.Errorf("exit %d, stdout %q, signals %q, want a failure, nothing listed and no mark", got.ExitCode, got.Stdout, signals(t, path))
	}
	if got := fmtRows(query(t, path, "SELECT exit_code > 0 FROM tool_runs ORDER BY id DESC LIMIT 1")); got != "[[1]]" {
		t.Errorf("the run closed with success: %s", got)
	}
}

func TestOutliersNamesARecordByTheKeyOfTheHistory(t *testing.T) {
	t.Parallel()
	path := newDB(t, "CREATE TABLE star_qc (sample TEXT UNIQUE, tissue TEXT, rate REAL, note TEXT, lane TEXT UNIQUE)", nearNinety,
		"INSERT INTO star_qc (sample, rate, lane) VALUES ('S10', 5, 'L10')")

	byLane := outliersHeader + `[["lane","L10"]]` + "\trate\t5\t\\N\t10\t90\t0.45\t-127.4\n"
	if got := requireOutput(t, outliers(t, path)); got != byLane {
		t.Errorf("output without a history = %q, want the first unique key: %q", got, byLane)
	}

	requireSuccess(t, upsertStar(t, path, "S10", "note=x"))
	bySample := strings.Replace(byLane, `[["lane","L10"]]`, `[["sample","S10"]]`, 1)
	if got := requireOutput(t, outliers(t, path)); got != bySample {
		t.Errorf("output = %q, want the key of the history: %q", got, bySample)
	}
}

func TestOutliersNeedsEightValues(t *testing.T) {
	t.Parallel()
	for sample, evaluated := range map[string]bool{"S7": false, "S8": true} {
		path := newDB(t, starTable, nearNinety, "DELETE FROM star_qc WHERE sample >= '"+sample+"'", "INSERT INTO star_qc (sample, rate) VALUES ('odd', 5)")

		got := outliers(t, path)

		if listed, warned := strings.Contains(got.Stdout, "odd"), strings.Contains(got.Stderr, "fewer than 8 values"); got.ExitCode != 0 || listed != evaluated || warned == evaluated {
			t.Errorf("%s values: %+v, want evaluated %v", count(t, path, "star_qc"), got, evaluated)
		}
	}
}

func TestOutliersRefusals(t *testing.T) {
	t.Parallel()
	alone := newDB(t, starTable, nearNinety, "CREATE TABLE keyless (rate REAL)")
	broken := newDB(t, starTable, nearNinety, "INSERT INTO star_qc (sample, rate) VALUES (CAST(X'ff' AS TEXT), 5)")
	restricted := plantedStudy(t)
	mustExec(t, restricted, "UPDATE study_meta SET value = CAST('restricted' AS BLOB) WHERE key = 'classification'")
	t.Cleanup(func() {
		mustExec(t, restricted, "UPDATE study_meta SET value = CAST('public' AS BLOB) WHERE key = 'classification'")
	})
	unclassified := plantedStudy(t)
	mustExec(t, unclassified, "ALTER TABLE study_meta RENAME TO meta")
	t.Cleanup(func() { mustExec(t, unclassified, "ALTER TABLE meta RENAME TO study_meta") })

	for _, tt := range []struct {
		name string
		got  result
		exit int
		code string
		want string
	}{
		{"no field", runScribo(t, "outliers", "--db", alone, "--table", "star_qc"), 1, "usage", "--field is required"},
		{"no table", runScribo(t, "outliers", "--db", alone, "--field", "rate"), 1, "usage", "--table is required"},
		{"an empty group", outliers(t, alone, "--group-by", ""), 1, "usage", "--group-by needs a column"},
		{"z of zero", outliers(t, alone, "--z", "0"), 1, "usage", `--z must be a number greater than zero, not "0"`},
		{"z that is no number", outliers(t, alone, "--z", "NaN"), 1, "usage", `not "NaN"`},
		{"another format", outliers(t, alone, "--format", "csv"), 1, "usage", `--format must be tsv or json, not "csv"`},
		{"a text field", runScribo(t, "outliers", "--db", alone, "--table", "star_qc", "--field", "note"), 2, "untyped_comparison", "note is not a numeric column"},
		{"a group that does not exist", outliers(t, alone, "--group-by", "tisue"), 2, "column_not_found", `did you mean "tissue"?`},
		{"a table without a key", runScribo(t, "outliers", "--db", alone, "--table", "keyless", "--field", "rate"), 2, "no_unique_key", "keyless has no unique key"},
		{"a key that is not text", outliers(t, broken), 3, "invalid_value", "UTF-8"},
		{"a mark without a study", outliers(t, alone, "--signal"), 2, "colligo_required", "there is no input to mark"},
		{"a mark in a restricted study", outliers(t, restricted, "--signal"), 2, "restricted_study", "--signal is only for a study that Colligo records as public"},
		{"a mark in a study that says nothing of its class", outliers(t, unclassified, "--signal"), 2, "restricted_study", "--signal is only for a study that Colligo records as public"},
	} {
		requireFailure(t, tt.got, tt.exit, tt.code)
		if !strings.Contains(tt.got.Stderr, tt.want) {
			t.Errorf("%s: stderr = %q, want %q", tt.name, tt.got.Stderr, tt.want)
		}
	}
	if got := signals(t, restricted); got != "" {
		t.Errorf("a refused mark was stored: %s", got)
	}
	requireOutput(t, outliers(t, restricted))
}
