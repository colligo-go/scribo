package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
)

const (
	studyTable = `CREATE TABLE rnaseq_qc (sample TEXT, Mapped_Reads INTEGER, Assigned_Reads INTEGER, Alignment_Rate REAL, note TEXT, UNIQUE(sample))`
	addVersion = "ALTER TABLE rnaseq_qc ADD COLUMN tool_version TEXT"
)

func colligoStudy(t *testing.T, dump string, statements ...string) string {
	t.Helper()
	path := dbtest.ColligoStudy(t, dump)
	for _, statement := range statements {
		mustExec(t, path, statement)
	}
	before := colligoRows(t, path)
	t.Cleanup(func() {
		if after := colligoRows(t, path); after != before {
			t.Errorf("Scribo changed a table of Colligo:\nbefore %s\nafter  %s", before, after)
		}
	})
	return path
}

func colligoRows(t *testing.T, path string) string {
	t.Helper()
	return snapshot(t, path, db.ColligoTables...) + fmt.Sprint(query(t, path, "SELECT * FROM tool_runs WHERE tool = 'colligo'"))
}

func scriboRuns(t *testing.T, path string) string {
	t.Helper()
	return scalar(t, path, "SELECT count(*) FROM tool_runs WHERE tool = 'scribo'")
}

func TestUpsertNamesTheRecordByASampleOfColligo(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable)

	requireSuccess(t, upsert(t, path, "--sample", "SRR0000001", "Mapped_Reads=12"))
	requireSuccess(t, upsert(t, path, "--sample", "f4cab35ccc55bec4c9d1606a9ea71d76", "Mapped_Reads=13"))

	if got := fmt.Sprint(query(t, path, "SELECT sample, Mapped_Reads FROM rnaseq_qc")); got != "[[SRR0000001 13]]" {
		t.Errorf("records = %s, want one, named by the accession", got)
	}
	want := `[[[["sample","SRR0000001"]] 12] [[["sample","SRR0000001"]] 13]]`
	if got := fmt.Sprint(query(t, path, "SELECT record_key, new_value FROM rnaseq_qc_history ORDER BY id")); got != want {
		t.Errorf("history = %s, want %s", got, want)
	}
	got := requireOutput(t, upsert(t, path, "--sample", "SRR0000001", "Mapped_Reads=14", "--dry-run", "--format", "json"))
	if want := `{"source":"scribo","field":"Mapped_Reads","old":"13","new":"14"}` + "\n"; got != want {
		t.Errorf("dry run = %q, want %q", got, want)
	}
}

func TestUpsertBySampleCompletesACompositeKey(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", qcTable)

	requireSuccess(t, upsert(t, path, "--key", "replicate=01", "--sample", "SRR0000002", "Mapped_Reads=5"))

	if got := scalar(t, path, "SELECT record_key FROM rnaseq_qc_history"); got != `[["replicate","1"],["sample","SRR0000002"]]` {
		t.Errorf("record_key = %s", got)
	}
}

func TestUpsertBySampleRefusals(t *testing.T) {
	t.Parallel()
	study := colligoStudy(t, "study.sql", studyTable)
	alone := newDB(t, studyTable)
	tests := []struct {
		name string
		path string
		args []string
		exit int
		code string
		want string
	}{
		{"unknown sample", study, []string{"--sample", "SRR0000009", "note=x"}, 3, "unknown_sample", `no sample of the Colligo study has the accession or the id "SRR0000009"`},
		{"no Colligo study", alone, []string{"--sample", "SRR0000001", "note=x"}, 2, "colligo_required", "without one, name the record by its key"},
		{"the key field given too", study, []string{"--sample", "SRR0000001", "--key", "sample=SRR0000001", "note=x"}, 1, "usage", `key field "sample" is given twice`},
		{"empty", study, []string{"--sample", "", "note=x"}, 1, "usage", "--sample needs an accession or an id"},
		{"empty beside a key", study, []string{"--sample", "", "--key", "sample=S1", "note=x"}, 1, "usage", "--sample needs an accession or an id"},
		{"also written", study, []string{"--sample", "SRR0000001", "sample=S1"}, 1, "usage", `"sample" is a key field`},
		{"nothing to write", study, []string{"--sample", "SRR0000001"}, 1, "usage", "nothing to write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := upsert(t, tt.path, tt.args...)
			requireFailure(t, got, tt.exit, tt.code)
			if !strings.Contains(got.Stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", got.Stderr, tt.want)
			}
		})
	}
	if runs := scriboRuns(t, study); runs != "0" {
		t.Errorf("%s runs recorded, want none", runs)
	}
	if created := scalar(t, study, "SELECT count(*) FROM sqlite_schema WHERE name IN ('rnaseq_qc_history', 'result_inputs')"); created != "0" {
		t.Errorf("%s tables created by refused writes", created)
	}
	if tables := scalar(t, alone, "SELECT count(*) FROM sqlite_schema WHERE type = 'table'"); tables != "1" {
		t.Errorf("%s tables after a refused write, want only the data table", tables)
	}
}

const (
	mateOne = "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11"
	mateTwo = "54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948"
	abcRoot = "6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85"
)

func fastq(path, name string) string {
	return filepath.Join(filepath.Dir(path), "ena/PRJEB0001", name)
}

func edges(t *testing.T, path string) string {
	t.Helper()
	rows := query(t, path, `SELECT run_id - (SELECT min(id) - 1 FROM tool_runs WHERE tool = 'scribo'), result_table, record_key, field, input_kind, input_root
		FROM result_inputs ORDER BY id`)
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = strings.Join(row, " ")
	}
	return strings.Join(lines, "\n")
}

func requireEdges(t *testing.T, path string, want ...string) {
	t.Helper()
	if got := edges(t, path); got != strings.Join(want, "\n") {
		t.Errorf("edges:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestInputsOfAStudyAreKeptByTheRootColligoVerified(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable)
	write := func(args ...string) result {
		return upsert(t, path, append([]string{"--sample", "SRR0000001"}, args...)...)
	}
	const s1 = `rnaseq_qc [["sample","SRR0000001"]] `
	mates := []string{"--input", fastq(path, "SRR0000001_1.fastq.gz"), "--input", fastq(path, "SRR0000001_2.fastq.gz")}

	requireSuccess(t, write(append(mates, "Mapped_Reads=12", "--null", "note")...))
	first := []string{
		"1 " + s1 + "Mapped_Reads file " + mateOne, "1 " + s1 + "Mapped_Reads file " + mateTwo,
		"1 " + s1 + "note file " + mateOne, "1 " + s1 + "note file " + mateTwo,
	}
	requireEdges(t, path, first...)

	requireSuccess(t, write(append(mates, "Mapped_Reads=12")...))
	requireSuccess(t, write("Mapped_Reads=13"))
	requireEdges(t, path, first...)

	requireSuccess(t, write("Mapped_Reads=13", "--input", fastq(path, "SRR0000001_1.fastq.gz")))
	requireEdges(t, path, append(first, "4 "+s1+"Mapped_Reads file "+mateOne)...)
	if got := scalar(t, path, "SELECT count(*) FROM rnaseq_qc_history WHERE field = 'Mapped_Reads'"); got != "2" {
		t.Errorf("Mapped_Reads has %s history rows, want 2: a new input is not a new value", got)
	}
}

func TestAnAdoptedInputIsUnderCustody(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "restricted.sql", studyTable, "UPDATE study_meta SET value = CAST('public' AS BLOB) WHERE key = 'classification'")

	requireSuccess(t, upsert(t, path, "--sample", "patient-7", "--input", filepath.Join(filepath.Dir(path), "clinic", "patient-7_1.fastq.gz"), "Mapped_Reads=20"))

	requireEdges(t, path, `1 rnaseq_qc [["sample","patient-7"]] Mapped_Reads file 4675f4447cdeee944d0e9eb6af7d4270ea4ebdcfb5b42f28f7abc82d4e1cc7cc`)
}

func TestInputFieldKeepsTheInputsAfterItForOneField(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	directory := filepath.Dir(path)
	bam, gtf := filepath.Join(directory, "a.bam"), filepath.Join(directory, "a.gtf")
	for file, content := range map[string]string{bam: "abc", gtf: "gtf"} {
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const gtfRoot = "GTF"

	got := upsert(t, path, "--key", "sample=S1", "Mapped_Reads=12", "Assigned_Reads=9", "note=x",
		"--input", bam, "--input-field", "Assigned_Reads", "--input", gtf, "--input", bam)

	if got.ExitCode != 0 || got.Stdout != "" || strings.Count(got.Stderr, "WARNING [input_unverified]") != 2 {
		t.Fatalf("%+v, want one warning per file", got)
	}
	if want := "input " + bam + " is not under custody: Colligo has no file at this path"; !strings.Contains(got.Stderr, want) {
		t.Errorf("stderr = %q, want %q", got.Stderr, want)
	}
	stored := strings.ReplaceAll(edges(t, path), scalar(t, path, "SELECT input_root FROM result_inputs WHERE input_root <> ?", abcRoot), gtfRoot)
	const s1 = `1 rnaseq_qc [["sample","S1"]] `
	want := s1 + "Assigned_Reads file " + abcRoot + "\n" + s1 + "Assigned_Reads file " + gtfRoot + "\n" +
		s1 + "Mapped_Reads file " + abcRoot + "\n" + s1 + "note file " + abcRoot
	if stored != want {
		t.Errorf("edges:\n%s\nwant:\n%s", stored, want)
	}
}

func TestAResultUsedAsAnInputIsKeptAsItWas(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable, strings.Replace(qcTable, "rnaseq_qc", "rnaseq_qc_long", 1))
	write := func(args ...string) result {
		return upsert(t, path, append([]string{"--key", "sample=S1", "Alignment_Rate=94.3"}, args...)...)
	}
	composite := `rnaseq_qc_long:[["replicate","01"],["sample","S1"]]`
	long := func(args ...string) result {
		return runScribo(t, append([]string{"upsert", "--db", path, "--table", "rnaseq_qc_long", "--key", "sample=S1", "--key", "replicate=1"}, args...)...)
	}
	mustExec(t, path, "INSERT INTO rnaseq_qc_long (sample, replicate, note) VALUES ('S1', 1, 'before Scribo')")

	requireSuccess(t, write("--input-result", composite))
	requireSuccess(t, long("note=a", "Mapped_Reads=3"))
	requireSuccess(t, write("--input-result", composite))
	requireSuccess(t, write("--input-result", composite))
	mustExec(t, path, "UPDATE rnaseq_qc_long SET note = 'edited'")
	requireReconcileWarning(t, write("--input-result", composite), "rnaseq_qc_long: 1 field changed outside Scribo: note")

	edge := func(run, last string) string {
		return run + ` rnaseq_qc [["sample","S1"]] Alignment_Rate result ["rnaseq_qc_long",[["replicate","1"],["sample","S1"]],` + last + `]`
	}
	requireEdges(t, path, edge("1", "0"), edge("3", "2"), edge("5", "3"))
	if got := fmt.Sprint(query(t, path, "SELECT id, run_id, source, new_value FROM rnaseq_qc_long_history WHERE field = 'note' ORDER BY id")); got != "[[2 2 scribo a] [3 5 reconciled edited]]" {
		t.Errorf("history of the input = %s", got)
	}
}

func TestInputRefusalsWriteNothing(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	requireSuccess(t, upsert(t, path, "--key", "sample=S1", "note=a"))
	mustExec(t, path, "INSERT INTO rnaseq_qc (sample) VALUES ('S2')")
	tables := []string{"rnaseq_qc", "rnaseq_qc_history", "result_inputs"}
	before := snapshot(t, path, tables...)
	missing := filepath.Join(filepath.Dir(path), "missing.bam")
	tests := []struct {
		name string
		args []string
		exit int
		code string
		want string
	}{
		{"missing file", []string{"--input", missing}, 4, "input_not_found", "input " + missing + " does not exist"},
		{"directory", []string{"--input", filepath.Dir(path)}, 4, "input_not_found", "is not a regular file"},
		{"empty path", []string{"--input", ""}, 1, "usage", "--input needs a value"},
		{"empty field", []string{"--input-field", "", "--input", path}, 1, "usage", "--input-field needs a value"},
		{"field alone", []string{"--input", path, "--input-field", "note"}, 1, "usage", `--input-field "note" has no --input or --input-result after it`},
		{"field before another", []string{"--input-field", "note", "--input-field", "note", "--input", path}, 1, "usage", "has no --input"},
		{"field not written", []string{"--input-field", "Mapped_Reads", "--input", path}, 1, "usage", `"Mapped_Reads" is not a field this command writes`},
		{"result without a table", []string{"--input-result", "sample=S2"}, 1, "usage", "must be TABLE:FIELD=VALUE"},
		{"result that does not exist", []string{"--input-result", "rnaseq_qc:sample=S9"}, 3, "key_not_found", `input result [["sample","S9"]] of rnaseq_qc does not exist`},
		{"result of an unknown table", []string{"--input-result", "rnaseq:sample=S2"}, 2, "table_not_found", `did you mean "rnaseq_qc"?`},
		{"result of Scribo's own table", []string{"--input-result", "tool_runs:id=1"}, 2, "reserved_table", "tool_runs"},
		{"result by another key", []string{"--input-result", "rnaseq_qc:note=a"}, 2, "key_mismatch", "sample is missing"},
		{"result with an invalid key", []string{"--input-result", `rnaseq_qc:[["sample","S2"],["sample","S3"]]`}, 1, "usage", `names the key field "sample" twice`},
		{"itself", []string{"--input-result", "rnaseq_qc:sample=S1"}, 1, "usage", "cannot be an input of itself"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, extra := range [][]string{nil, {"--dry-run"}} {
				got := upsert(t, path, append(append([]string{"--key", "sample=S1", "note=b"}, tt.args...), extra...)...)
				if got.ExitCode != tt.exit || !strings.Contains(got.Stderr, "ERROR ["+tt.code+"]") || !strings.Contains(got.Stderr, tt.want) || got.Stdout != "" {
					t.Errorf("%v: %+v, want exit %d [%s] %q", extra, got, tt.exit, tt.code, tt.want)
				}
			}
		})
	}
	if after := snapshot(t, path, tables...); after != before {
		t.Errorf("a refused write changed the database:\nbefore %s\nafter  %s", before, after)
	}
}

func TestADryRunChecksTheInputsAndKeepsNone(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	requireSuccess(t, upsert(t, path, "--key", "sample=S1", "note=a"))
	before := snapshot(t, path, "result_inputs", "tool_runs")

	got := upsert(t, path, "--key", "sample=S2", "note=b", "--input", path, "--input-result", "rnaseq_qc:sample=S1", "--dry-run", "--format", "json")

	if got.ExitCode != 0 || got.Stdout != `{"source":"scribo","field":"note","old":null,"new":"b"}`+"\n" || !strings.Contains(got.Stderr, "WARNING [input_unverified]") {
		t.Errorf("dry run = %+v", got)
	}
	if after := snapshot(t, path, "result_inputs", "tool_runs"); after != before {
		t.Errorf("a dry run wrote:\nbefore %s\nafter  %s", before, after)
	}
}
