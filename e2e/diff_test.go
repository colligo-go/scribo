package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	diffTable  = `CREATE TABLE qc (sample TEXT, reads INTEGER, rate REAL, note TEXT, tool_version TEXT, UNIQUE(sample))`
	diffHeader = "record_key\tfield\told\tnew\tdifference\tpercent\tcause\tdetail\n"
)

func diff(t *testing.T, path string, from, to int, args ...string) result {
	t.Helper()
	return runScribo(t, append([]string{"diff", "--db", path, "--table", "qc", "--run", strconv.Itoa(from), "--run", strconv.Itoa(to)}, args...)...)
}

func save(t *testing.T, path, sample, input string, values ...string) {
	t.Helper()
	args := []string{"upsert", "--db", path, "--table", "qc", "--key", "sample=" + sample}
	if input != "" {
		args = append(args, "--input", input)
	}
	if got := runScribo(t, append(args, values...)...); got.ExitCode != 0 {
		t.Fatalf("exit %d, stderr %q", got.ExitCode, got.Stderr)
	}
}

func twoInputs(t *testing.T) (first, second string) {
	t.Helper()
	dir := t.TempDir()
	first, second = filepath.Join(dir, "first.fastq"), filepath.Join(dir, "second.fastq")
	for path, content := range map[string]string{first: "abc", second: "abcd"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return first, second
}

func requireDiff(t *testing.T, got result, exit int, lines ...string) {
	t.Helper()
	want := diffHeader
	for _, line := range lines {
		want += line + "\n"
	}
	if got.Stdout != want || got.ExitCode != exit {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant exit %d:\n%s", got.ExitCode, got.Stderr, got.Stdout, exit, want)
	}
	if exit == 0 && got.Stderr != "" || exit == 3 && !strings.Contains(got.Stderr, "ERROR [nondeterministic_change]") {
		t.Errorf("exit %d, stderr = %q", exit, got.Stderr)
	}
}

func TestDiffNamesTheCauseOfEachChange(t *testing.T) {
	t.Parallel()
	first, second := twoInputs(t)
	path := newDB(t, diffTable)
	for _, sample := range []string{"both", "input", "none", "outside", "same", "tool"} {
		save(t, path, sample, first, "reads=10", "tool_version=1.0")
	}
	save(t, path, "unknown", "", "reads=10")
	save(t, path, "both", second, "reads=20", "tool_version=1.1")
	save(t, path, "input", second, "reads=20", "tool_version=1.0")
	save(t, path, "same", second, "reads=10", "tool_version=1.1")
	save(t, path, "tool", first, "reads=20", "tool_version=1.1")
	save(t, path, "unknown", "", "reads=20")
	mustExec(t, path, "UPDATE qc SET reads = 20 WHERE sample = 'outside'")
	save(t, path, "outside", first, "note=checked", "tool_version=1.0")
	save(t, path, "none", first, "reads=20", "tool_version=1.0")

	other := scalar(t, path, "SELECT input_root FROM result_inputs WHERE run_id = 8 LIMIT 1")
	changed := func(sample, cause, detail string) string {
		return fmt.Sprintf("[[\"sample\",\"%s\"]]\treads\t10\t20\t10\t100\t%s\t%s", sample, cause, detail)
	}
	input := fmt.Sprintf("input %s → %s", abcRoot[:12], other[:12])
	declared := []string{
		changed("both", "input,tool", input+"; tool_version 1.0 → 1.1"),
		changed("input", "input", input),
	}
	none := changed("none", "none", "same input "+abcRoot[:12]+", same tool_version 1.0")
	rest := []string{
		changed("outside", "outside", "changed outside Scribo, found by run 13"),
		changed("tool", "tool", "tool_version 1.0 → 1.1"),
		changed("unknown", "unknown", "run 7 recorded no input; run 7 recorded no tool_version; run 12 recorded no input; run 12 recorded no tool_version"),
	}

	requireDiff(t, diff(t, path, 7, 13), 0, append(append([]string{}, declared...), rest...)...)
	requireDiff(t, diff(t, path, 7, 14), 3, append(append(append([]string{}, declared...), none), rest...)...)
	requireDiff(t, diff(t, path, 13, 14), 3, none)
	requireDiff(t, diff(t, path, 9, 8), 0,
		fmt.Sprintf("[[\"sample\",\"input\"]]\treads\t20\t10\t-10\t-50\tinput\tinput %s → %s", other[:12], abcRoot[:12]))
	if got := diff(t, path, 13, 14); !strings.HasSuffix(got.Stderr, "ERROR [nondeterministic_change]: 1 value changed with the same input and the same tool_version\n"+
		"→ what made it does not always give the same result, or something nobody declared changed\n") {
		t.Errorf("stderr = %q", got.Stderr)
	}
}

func TestDiffOfTwoImportsOfTheSameFastqs(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable, addVersion)
	imported := func(reads string) result {
		report := toolReport(t, map[string]string{"SRR0000001": reads, "SRR0000003": "20"})
		return ingestStudy(t, path, report, "--tool-version", "2.7.11b")
	}
	requireSuccess(t, imported("80"))
	first := scalar(t, path, "SELECT max(id) FROM tool_runs")
	requireSuccess(t, imported("81"))
	second := scalar(t, path, "SELECT max(id) FROM tool_runs")

	got := runScribo(t, "diff", "--db", path, "--table", "rnaseq_qc", "--run", first, "--run", second)

	requireDiff(t, got, 3, fmt.Sprintf("[[\"sample\",\"SRR0000001\"]]\tMapped_Reads\t80\t81\t1\t1.25\tnone\tsame input %s, %s, same tool_version 2.7.11b", mateOne[:12], mateTwo[:12]))
}

func TestDiffKnowsAnInputDeclaredAgainForTheSameValue(t *testing.T) {
	t.Parallel()
	first, second := twoInputs(t)
	path := newDB(t, diffTable)
	save(t, path, "S1", first, "reads=10", "tool_version=1.0")
	save(t, path, "S1", second, "reads=10", "tool_version=1.0")
	save(t, path, "S1", second, "reads=30", "tool_version=1.0")
	other := scalar(t, path, "SELECT input_root FROM result_inputs WHERE run_id = 2 LIMIT 1")
	line := "[[\"sample\",\"S1\"]]\treads\t10\t30\t20\t200\t"

	requireDiff(t, diff(t, path, 1, 3), 0, line+fmt.Sprintf("input\tinput %s → %s", abcRoot[:12], other[:12]))

	got := diff(t, path, 2, 3)

	if !strings.HasPrefix(got.Stderr, "WARNING [run_unchanged]: run 2 changed nothing in qc\n") {
		t.Errorf("stderr = %q, want a run_unchanged warning", got.Stderr)
	}
	requireDiff(t, got, 3, line+fmt.Sprintf("none\tsame input %s, same tool_version 1.0", other[:12]))
}

func TestDiffWithARunThatChangedNothing(t *testing.T) {
	t.Parallel()
	first, _ := twoInputs(t)
	path := newDB(t, diffTable)
	save(t, path, "S1", first, "reads=10", "tool_version=1.0")
	save(t, path, "S1", first, "reads=10", "tool_version=1.0")
	save(t, path, "S1", first, "reads=20", "tool_version=1.0")

	for _, runs := range [][2]int{{1, 2}, {2, 1}} {
		got := diff(t, path, runs[0], runs[1])
		want := "WARNING [run_unchanged]: run 2 changed nothing in qc\n" +
			"→ it repeated the values that were there, or wrote to another table; it stands for qc as the runs before it left it\n"
		if got.ExitCode != 0 || got.Stdout != diffHeader || got.Stderr != want {
			t.Errorf("%v: %+v, want only the header and %q", runs, got, want)
		}
	}
	got := diff(t, path, 2, 3)
	requireDiff(t, got, 3, "[[\"sample\",\"S1\"]]\treads\t10\t20\t10\t100\tnone\tsame input "+abcRoot[:12]+", same tool_version 1.0")
}

func TestDiffSaysNoneOnlyWhenTheDatabaseProvesIt(t *testing.T) {
	t.Parallel()
	first, _ := twoInputs(t)
	twice := func(t *testing.T, ddl string) string {
		path := newDB(t, ddl)
		save(t, path, "S1", first, "reads=10", "tool_version=1.0")
		save(t, path, "S1", first, "reads=20", "tool_version=1.0")
		return path
	}
	same := "same input " + abcRoot[:12] + ", same tool_version 1.0"
	for _, tt := range []struct {
		name, statement string
		cause, detail   string
	}{
		{"as Scribo wrote it", "SELECT 1", "none", same},
		{"another Scribo and another step", "UPDATE tool_runs SET tool_version = 'v9', git_sha = 'x', step = 'again' WHERE id = 2", "none", same},
		{"a run from before Scribo recorded what is declared", "UPDATE tool_runs SET argv_shape = json_remove(argv_shape, '$.declares')",
			"unknown", "run 2 recorded no input; run 2 recorded no tool_version"},
		{"a version that is empty", "UPDATE qc_history SET new_value = '' WHERE field = 'tool_version'",
			"unknown", "run 1 recorded no tool_version; run 2 recorded no tool_version"},
		{"no trace of the inputs", "DELETE FROM result_inputs", "unknown", "run 1 recorded no input; run 2 recorded no input"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := twice(t, diffTable)
			mustExec(t, path, tt.statement)
			exit := 0
			if tt.cause == "none" {
				exit = 3
			}

			requireDiff(t, diff(t, path, 1, 2), exit, "[[\"sample\",\"S1\"]]\treads\t10\t20\t10\t100\t"+tt.cause+"\t"+tt.detail)
		})
	}
}

func TestDiffDoesNotTrustAVersionEditedOutsideScribo(t *testing.T) {
	t.Parallel()
	first, _ := twoInputs(t)
	path := newDB(t, diffTable)
	save(t, path, "S1", first, "reads=10", "tool_version=1.0")
	mustExec(t, path, "UPDATE qc SET tool_version = '9.9'")
	save(t, path, "S1", first, "note=checked")
	save(t, path, "S1", first, "reads=20", "tool_version=9.9")
	line := "[[\"sample\",\"S1\"]]\treads\t10\t20\t10\t100\t"

	requireDiff(t, diff(t, path, 2, 3), 0, line+"unknown\ttool_version was changed outside Scribo, found by run 2")
	requireDiff(t, diff(t, path, 1, 3), 0, line+"tool\ttool_version 1.0 → 9.9")
}

func TestDiffKnowsTheVersionThatIsPartOfTheKey(t *testing.T) {
	t.Parallel()
	first, _ := twoInputs(t)
	path := newDB(t, "CREATE TABLE qc (sample TEXT, reads INTEGER, tool_version TEXT, UNIQUE(sample, tool_version))")
	save(t, path, "S1", first, "--key", "tool_version=1.0", "reads=10")
	save(t, path, "S1", first, "--key", "tool_version=1.0", "reads=20")

	requireDiff(t, diff(t, path, 1, 2), 3, "[[\"sample\",\"S1\"],[\"tool_version\",\"1.0\"]]\treads\t10\t20\t10\t100\tnone\tsame input "+
		abcRoot[:12]+", same tool_version 1.0")
}

func TestDiffOfATableWithoutAVersionNeverSaysNone(t *testing.T) {
	t.Parallel()
	first, _ := twoInputs(t)
	path := newDB(t, "CREATE TABLE qc (sample TEXT, reads INTEGER, UNIQUE(sample))")
	save(t, path, "S1", first, "reads=10")
	save(t, path, "S1", first, "reads=20")

	requireDiff(t, diff(t, path, 1, 2), 0, "[[\"sample\",\"S1\"]]\treads\t10\t20\t10\t100\tunknown\tqc has no tool_version column")
}

func TestDiffOfEveryKindOfValue(t *testing.T) {
	t.Parallel()
	path := newDB(t, `CREATE TABLE qc (sample TEXT, big INTEGER, gone TEXT, note TEXT, rate REAL, small REAL, state TEXT, zero INTEGER, UNIQUE(sample))`)
	save(t, path, "S1", "", "big=9007199254740993", "gone=7", "note=a\tb<c", "rate=94.3", "small=0.3", "state=ok", "zero=0")
	save(t, path, "S1", "", "big=9007199254740995", "gone=8", "note=", "rate=94.1", "small=0.1", "zero=5", "--null", "state")
	mustExec(t, path, "ALTER TABLE qc DROP COLUMN gone")
	const why = "\tunknown\trun 1 recorded no input; qc has no tool_version column; run 2 recorded no input"

	requireDiff(t, diff(t, path, 1, 2), 0,
		"[[\"sample\",\"S1\"]]\tbig\t9007199254740993\t9007199254740995\t2\t2.22e-14"+why,
		"[[\"sample\",\"S1\"]]\tgone\t7\t8\t\\N\t\\N"+why,
		"[[\"sample\",\"S1\"]]\tnote\ta\\tb<c\t\t\\N\t\\N"+why,
		"[[\"sample\",\"S1\"]]\trate\t94.3\t94.1\t-0.2\t-0.2121"+why,
		"[[\"sample\",\"S1\"]]\tsmall\t0.3\t0.1\t-0.2\t-66.67"+why,
		"[[\"sample\",\"S1\"]]\tstate\tok\t\\N\t\\N\t\\N"+why,
		"[[\"sample\",\"S1\"]]\tzero\t0\t5\t5\t\\N"+why,
	)

	got := requireOutput(t, diff(t, path, 1, 2, "--format", "json"))

	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	const reason = `"cause":"unknown","detail":"run 1 recorded no input; qc has no tool_version column; run 2 recorded no input"}`
	if len(lines) != 7 ||
		lines[2] != `{"record_key":[["sample","S1"]],"field":"note","old":"a\tb<c","new":"","difference":null,"percent":null,`+reason ||
		lines[3] != `{"record_key":[["sample","S1"]],"field":"rate","old":"94.3","new":"94.1","difference":"-0.2","percent":"-0.2121",`+reason {
		t.Errorf("JSON:\n%s", got)
	}
}

func TestDiffTolerance(t *testing.T) {
	t.Parallel()
	path := newDB(t, `CREATE TABLE qc (sample TEXT, reads INTEGER, rate REAL, note TEXT, UNIQUE(sample))`)
	save(t, path, "S1", "", "reads=200", "rate=94.3", "note=1")
	save(t, path, "S1", "", "reads=198", "rate=94.4", "note=2")
	save(t, path, "S1", "", "--null", "reads", "--null", "rate")
	fields := func(got result) string {
		t.Helper()
		var names []string
		for _, line := range requireData(t, got)[1:] {
			names = append(names, strings.Split(line, "\t")[1])
		}
		return strings.Join(names, " ")
	}

	for want, args := range map[string][]string{
		"note rate reads": nil,
		"note":            {"--tolerance", "reads=1%", "--tolerance", "rate=0.1"},
		"note rate":       {"--tolerance", "reads=2", "--tolerance", "rate=0.099"},
		"note reads":      {"--tolerance", "reads=0.99%", "--tolerance", "rate=0.2"},
	} {
		if got := fields(diff(t, path, 1, 2, args...)); got != want {
			t.Errorf("%q: fields = %q, want %q", args, got, want)
		}
	}
	if got := fields(diff(t, path, 2, 3, "--tolerance", "reads=1000", "--tolerance", "rate=100%")); got != "rate reads" {
		t.Errorf("fields = %q: a value that became NULL is a change whatever the tolerance", got)
	}

	for _, tt := range []struct {
		tolerance, code string
		exit            int
		want            string
	}{
		{"note=1", "untyped_comparison", 2, "note is not a numeric column, so a tolerance says nothing of it"},
		{"read=1", "column_not_found", 2, `did you mean "reads"?`},
		{"reads", "usage", 1, `--tolerance "reads" must be FIELD=NUMBER or FIELD=NUMBER%`},
	} {
		got := diff(t, path, 1, 2, "--tolerance", tt.tolerance)
		requireFailure(t, got, tt.exit, tt.code)
		if !strings.Contains(got.Stderr, tt.want) {
			t.Errorf("stderr = %q, want %q", got.Stderr, tt.want)
		}
	}
	twice := diff(t, path, 1, 2, "--tolerance", "reads=1", "--tolerance", "reads=2")
	requireFailure(t, twice, 1, "usage")
	if want := "reads has two --tolerance"; !strings.Contains(twice.Stderr, want) {
		t.Errorf("stderr = %q, want %q", twice.Stderr, want)
	}
}

func TestDiffListsOnlyWhatBothRunsHave(t *testing.T) {
	t.Parallel()
	path := newDB(t, diffTable)
	save(t, path, "S1", "", "reads=10")
	save(t, path, "S2", "", "reads=10")
	save(t, path, "S1", "", "note=x")

	requireDiff(t, diff(t, path, 1, 3), 0)
	requireDiff(t, diff(t, path, 3, 1), 0)
}

func TestDiffFollowsTheCommitsAndNotTheNumbersOfTheRuns(t *testing.T) {
	t.Parallel()
	path := newDB(t, diffTable)
	for _, reads := range []string{"10", "20", "30"} {
		save(t, path, "S1", "", "reads="+reads)
	}
	mustExec(t, path, "UPDATE qc_history SET run_id = CASE run_id WHEN 2 THEN 3 WHEN 3 THEN 2 ELSE 1 END")

	const why = "\tunknown\trun 3 recorded no input; run 3 recorded no tool_version; run 2 recorded no input; run 2 recorded no tool_version"
	requireDiff(t, diff(t, path, 3, 2), 0, "[[\"sample\",\"S1\"]]\treads\t20\t30\t10\t50"+why)
}

func TestDiffRefusals(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", diffTable, "CREATE TABLE rnaseq_qc (sample TEXT UNIQUE, reads INTEGER CHECK (reads < 100))")
	ofColligo := scalar(t, path, "SELECT max(id) FROM tool_runs")
	requireSuccess(t, upsert(t, path, "--key", "sample=S1", "reads=10"))
	written := scalar(t, path, "SELECT max(id) FROM tool_runs")
	requireFailure(t, upsert(t, path, "--key", "sample=S1", "reads=200"), 3, "constraint_failed")
	failed := scalar(t, path, "SELECT max(id) FROM tool_runs")
	requireSuccess(t, upsert(t, path, "--key", "sample=S1", "reads=10"))
	open := scalar(t, path, "SELECT max(id) FROM tool_runs")
	mustExec(t, path, "UPDATE tool_runs SET ended_at = NULL, exit_code = NULL WHERE id = ?", open)

	run := func(table string, args ...string) result {
		return runScribo(t, append([]string{"diff", "--db", path, "--table", table}, args...)...)
	}
	for _, tt := range []struct {
		name string
		got  result
		exit int
		code string
		want string
	}{
		{"no run", run("rnaseq_qc"), 1, "usage", "--run is given twice, once for each of the two runs to compare"},
		{"one run", run("rnaseq_qc", "--run", written), 1, "usage", "--run is given twice"},
		{"three runs", run("rnaseq_qc", "--run", "1,2", "--run", "3"), 1, "usage", "--run is given twice"},
		{"the same run", run("rnaseq_qc", "--run", written, "--run", written), 1, "usage", "run " + written + " is given twice"},
		{"run zero", run("rnaseq_qc", "--run", "0", "--run", written), 1, "usage", "a run id is greater than zero"},
		{"another format", run("rnaseq_qc", "--run", written, "--run", "99", "--format", "csv"), 1, "usage", `--format must be tsv or json, not "csv"`},
		{"an argument", run("rnaseq_qc", "--run", written, "--run", "99", "x"), 1, "usage", "unknown command"},
		{"no table", runScribo(t, "diff", "--db", path, "--run", "1", "--run", "2"), 1, "usage", "--table"},
		{"a table that does not exist", run("rnaseq", "--run", written, "--run", "99"), 2, "table_not_found", "rnaseq_qc"},
		{"a run that does not exist", run("rnaseq_qc", "--run", written, "--run", "99"), 3, "run_not_found", "run 99 is not a run of Scribo in this database"},
		{"a run of Colligo", run("rnaseq_qc", "--run", ofColligo, "--run", written), 3, "run_not_found", "run " + ofColligo + " is not a run of Scribo in this database"},
		{"a run that failed", run("rnaseq_qc", "--run", written, "--run", failed), 3, "run_not_found", "run " + failed + " failed with exit 3 and wrote nothing"},
		{"a run that never ended", run("rnaseq_qc", "--run", written, "--run", open), 3, "run_not_found", "run " + open + " did not end and wrote nothing to rnaseq_qc"},
	} {
		requireFailure(t, tt.got, tt.exit, tt.code)
		if !strings.Contains(tt.got.Stderr, tt.want) {
			t.Errorf("%s: stderr = %q, want %q", tt.name, tt.got.Stderr, tt.want)
		}
	}
}

func TestDiffWritesNothing(t *testing.T) {
	t.Parallel()
	path := newDB(t, diffTable)
	save(t, path, "S1", "", "reads=10")
	save(t, path, "S1", "", "reads=20")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	requireData(t, diff(t, path, 1, 2))

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || count(t, path, "tool_runs") != "2" {
		t.Error("diff changed the database")
	}
}
