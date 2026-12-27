package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db/dbtest"
)

const studyRules = `[[rule]]
table = "rnaseq_qc"
check = "Mapped_Reads <= input.reads"

[[rule]]
table = "rnaseq_qc"
check = "Assigned_Reads <= Mapped_Reads"

[[rule]]
table = "rnaseq_qc"
check = "Alignment_Rate in [0, 100]"
`

func writeRules(t *testing.T, path, content string) string {
	t.Helper()
	file := filepath.Join(filepath.Dir(path), "scribo.rules.toml")
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func signals(t *testing.T, path string) string {
	t.Helper()
	var lines []string
	for _, row := range query(t, path, "SELECT input_root, signal, source, detail FROM input_signals ORDER BY id") {
		lines = append(lines, strings.Join(row, " "))
	}
	return strings.Join(lines, "\n")
}

func TestMoreReadsThanTheFastqsHoldAreRefusedAndTheInputsMarkedSuspect(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable)
	writeRules(t, path, studyRules)
	one, two := fastq(path, "SRR0000001_1.fastq.gz"), fastq(path, "SRR0000001_2.fastq.gz")
	write := func(args ...string) result {
		return upsert(t, path, append([]string{"--sample", "SRR0000001", "--input", one, "--input", two, "--input", one}, args...)...)
	}
	requireSuccess(t, write("Mapped_Reads=80"))
	before := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "result_inputs")

	dry := write("Mapped_Reads=81", "--dry-run")
	requireFailure(t, dry, 3, "invariant_violated")
	if got := signals(t, path); got != "" {
		t.Errorf("a dry run stored signals: %s", got)
	}
	refused := write("Mapped_Reads=81")

	requireFailure(t, refused, 3, "invariant_violated")
	if want := "ERROR [invariant_violated]: Mapped_Reads 81 is greater than the 80 reads of " + one + ", " + two + " (Mapped_Reads <= input.reads)\n→ nothing was written\n"; refused.Stderr != want || dry.Stderr != want {
		t.Errorf("stderr = %q\ndry run  %q\nwant     %q", refused.Stderr, dry.Stderr, want)
	}
	if after := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "result_inputs"); after != before {
		t.Errorf("a refused write changed the results:\nbefore %s\nafter  %s", before, after)
	}
	detail := ` suspect invariant:Mapped_Reads <= input.reads {"field":"Mapped_Reads","limit":80,"record_key":[["sample","SRR0000001"]],"table":"rnaseq_qc","value":81}`
	if got, want := signals(t, path), mateOne+detail+"\n"+mateTwo+detail; got != want {
		t.Errorf("signals:\n%s\nwant:\n%s", got, want)
	}
	runs := query(t, path, "SELECT exit_code, length(config_hash), id = (SELECT max(run_id) FROM input_signals) FROM tool_runs WHERE tool = 'scribo' ORDER BY id")
	if got := fmt.Sprint(runs); got != "[[0 64 0] [3 64 1]]" {
		t.Errorf("runs = %s, want the refused one with its exit code, the hash of the rules and the signals", got)
	}
}

func TestRulesAreCheckedOnTheRecordAsItWouldBeLeft(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	writeRules(t, path, studyRules)
	write := func(args ...string) result {
		return upsert(t, path, append([]string{"--key", "sample=S1"}, args...)...)
	}
	requireWarning := func(got result, want string) {
		t.Helper()
		if got.ExitCode != 0 || !strings.HasPrefix(got.Stderr, "WARNING [rule_unavailable]: "+want) || strings.Count(got.Stderr, "WARNING") != 1 {
			t.Errorf("%+v, want only the warning %q", got, want)
		}
	}

	requireWarning(write("Assigned_Reads=9"), "Assigned_Reads <= Mapped_Reads was not checked: Mapped_Reads is NULL\n→ record [[\"sample\",\"S1\"]]\n")
	low := write("Mapped_Reads=8")
	requireFailure(t, low, 3, "invariant_violated")
	if want := "Assigned_Reads 9 is greater than Mapped_Reads 8 (Assigned_Reads <= Mapped_Reads)"; !strings.Contains(low.Stderr, want) {
		t.Errorf("stderr = %q, want %q", low.Stderr, want)
	}
	requireWarning(write("Mapped_Reads=9"), "Mapped_Reads <= input.reads was not checked: the write declares no FASTQ as an input")
	requireSuccess(t, write("note=x"))
	requireSuccess(t, write("--null", "Assigned_Reads"))
	below := write("Alignment_Rate=-0.5")
	requireFailure(t, below, 3, "invariant_violated")
	if want := "Alignment_Rate -0.5 is less than 0 (Alignment_Rate in [0, 100])"; !strings.Contains(below.Stderr, want) {
		t.Errorf("stderr = %q, want %q", below.Stderr, want)
	}
	if got := signals(t, path); got != "" {
		t.Errorf("signals without an input: %s", got)
	}
}

func TestARuleOnAFieldAloneSuspectsEveryFile(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	writeRules(t, path, studyRules)
	bam := filepath.Join(filepath.Dir(path), "a.bam")
	if err := os.WriteFile(bam, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	requireSuccess(t, upsert(t, path, "--key", "sample=S2", "note=used"))

	got := upsert(t, path, "--key", "sample=S1", "Alignment_Rate=250", "Mapped_Reads=3", "--input", bam, "--input-result", "rnaseq_qc:sample=S2")

	requireFailure(t, got, 3, "invariant_violated")
	if want := abcRoot + ` suspect invariant:Alignment_Rate in [0, 100] {"field":"Alignment_Rate","limit":100,"record_key":[["sample","S1"]],"table":"rnaseq_qc","value":250}`; signals(t, path) != want {
		t.Errorf("signals:\n%s\nwant:\n%s", signals(t, path), want)
	}
}

func TestReadsAreNotCheckedAgainstPartOfTheFastqs(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "study.sql", studyTable, "DELETE FROM facts WHERE root = '"+mateTwo+"' AND kind = 'records'")
	writeRules(t, path, studyRules)
	one, two := fastq(path, "SRR0000001_1.fastq.gz"), fastq(path, "SRR0000001_2.fastq.gz")
	unknown := filepath.Join(filepath.Dir(path), "extra.FQ.gz")
	if err := os.WriteFile(unknown, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ input, name string }{{two, two}, {unknown, unknown}} {
		args := []string{"--sample", "SRR0000001", "Mapped_Reads=70", "--input", one, "--input", tt.input}
		want := "Mapped_Reads <= input.reads was not checked: Colligo has not counted the reads of " + tt.name
		if got := upsert(t, path, args...); got.ExitCode != 0 || !strings.Contains(got.Stderr, "WARNING [rule_unavailable]: "+want) {
			t.Errorf("%+v, want exit 0 and %q", got, want)
		}
		before := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "result_inputs")
		got := upsert(t, path, append(args, "note=x", "--require-rules")...)
		if got.ExitCode != 3 || !strings.Contains(got.Stderr, "ERROR [rule_unavailable]: "+want) {
			t.Errorf("--require-rules: %+v, want exit 3 and %q", got, want)
		}
		if after := snapshot(t, path, "rnaseq_qc", "rnaseq_qc_history", "result_inputs"); after != before {
			t.Errorf("--require-rules wrote:\nbefore %s\nafter  %s", before, after)
		}
	}
}

func TestTheRulesFile(t *testing.T) {
	t.Parallel()
	const good = "[[rule]]\ntable = 'rnaseq_qc'\ncheck = 'Alignment_Rate in [0, 100]'\n"
	other := func(table, check string) string {
		return "[[rule]]\ntable = '" + table + "'\ncheck = '" + check + "'\n"
	}
	tests := []struct {
		name    string
		content string
		args    []string
		exit    int
		want    string
	}{
		{"no file", "", nil, 0, ""},
		{"no file, required", "", []string{"--require-rules"}, 4, "ERROR [file_not_found]: rules file "},
		{"no such file", good, []string{"--rules", "missing.toml"}, 4, "ERROR [file_not_found]: rules file missing.toml does not exist"},
		{"empty path", good, []string{"--rules", ""}, 1, "ERROR [usage]: --rules needs a path"},
		{"a directory", good, []string{"--rules", "."}, 4, "ERROR [invalid_rules]"},
		{"required and there", good, []string{"--require-rules"}, 0, ""},
		{"required for this table", other("fastp_qc", "a <= b"), []string{"--require-rules"}, 3, "ERROR [rule_unavailable]"},
		{"another table", other("fastp_qc", "a <= b"), nil, 0, ""},
		{"a table with a typo", good + other("rnaseq_cq", "a <= b") + other("rnaseq_cq", "a <= c"), nil, 0, "line 4: table rnaseq_cq does not exist, so its rules check nothing\n→ did you mean \"rnaseq_qc\"?"},
		{"a table with a typo, required", good + other("rnaseq_cq", "a <= b"), []string{"--require-rules"}, 3, "ERROR [rule_unavailable]"},
		{"broken", "[[rule]]\ntable = rnaseq_qc\n", nil, 4, "scribo.rules.toml: line 2: the value of table must be a string in quotes"},
		{"unknown column", other("rnaseq_qc", "Mapped_reads <= Assigned_Reads"), nil, 4, "line 1: column Mapped_reads does not exist in rnaseq_qc\n→ did you mean \"Mapped_Reads\"?"},
		{"unknown column on the right", other("rnaseq_qc", "Mapped_Reads <= Total"), nil, 4, "column Total does not exist"},
		{"text column", other("rnaseq_qc", "note in [0, 1]"), nil, 4, "note is not a numeric column of rnaseq_qc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, studyTable)
			if tt.content != "" {
				writeRules(t, path, tt.content)
			}
			got := upsert(t, path, append([]string{"--key", "sample=S1", "Alignment_Rate=94.3"}, tt.args...)...)
			if got.ExitCode != tt.exit || !strings.Contains(got.Stderr, tt.want) || tt.want == "" && got.Stderr != "" || strings.Count(got.Stderr, "[") > 1+strings.Count(tt.want, "[") {
				t.Errorf("%+v, want exit %d and %q", got, tt.exit, tt.want)
			}
			if tt.exit != 0 {
				if left := count(t, path, "rnaseq_qc"); left != "0" {
					t.Errorf("%s records after a refusal", left)
				}
			}
		})
	}
}

func TestRulesInAnotherPlace(t *testing.T) {
	t.Parallel()
	path := newDB(t, studyTable)
	writeRules(t, path, "[[rule]]\ntable = 'rnaseq_qc'\ncheck = 'Alignment_Rate in [0, 1]'\n")
	chosen := filepath.Join(t.TempDir(), "mine.toml")
	if err := os.WriteFile(chosen, []byte("[[rule]]\ntable = 'rnaseq_qc'\ncheck = 'Alignment_Rate in [0, 100]'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "study.db")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}

	requireFailure(t, upsert(t, path, "--key", "sample=S1", "Alignment_Rate=94.3"), 3, "invariant_violated")
	requireSuccess(t, upsert(t, path, "--key", "sample=S1", "Alignment_Rate=94.3", "--rules", chosen))
	requireSuccess(t, upsert(t, link, "--key", "sample=S1", "Alignment_Rate=95"))
	hashes := query(t, path, "SELECT count(DISTINCT config_hash), count(config_hash), count(*) FROM tool_runs")
	if got := fmt.Sprint(hashes); got != "[[2 2 3]]" {
		t.Errorf("config_hash: %s, want one per file and none without a file", got)
	}
}

func TestIngestNamesEveryValueThatBreaksARule(t *testing.T) {
	t.Parallel()
	report := syntheticReport(t, 3, 2, 1)
	path := syntheticDB(t, report)
	writeRules(t, path, "[[rule]]\ntable = 'big'\ncheck = 'm0 in [-2, -1]'\n[[rule]]\ntable = 'big'\ncheck = 'm1 <= input.reads'\n")

	got := runScribo(t, ingestTool(path, report)...)

	requireFailure(t, got, 3, "invariant_violated")
	if !strings.Contains(got.Stderr, "3 values are impossible: ") {
		t.Errorf("stderr = %q", got.Stderr)
	}
	for _, value := range []string{"sample S000000: m0 1000000.25", "sample S000001: m0 1000100.25", "sample S000002: m0 1000200.25"} {
		if want := value + " is greater than -1 (m0 in [-2, -1])"; !strings.Contains(got.Stderr, want) {
			t.Errorf("stderr = %q, want %q", got.Stderr, want)
		}
	}
	if left := count(t, path, "big"); left != "0" {
		t.Errorf("%s records after a refused report, want none", left)
	}

	writeRules(t, path, "[[rule]]\ntable = 'big'\ncheck = 'm1 <= input.reads'\n")
	got = runScribo(t, ingestTool(path, report)...)
	if got.ExitCode != 0 || strings.Count(got.Stderr, "[rule_unavailable]") != 1 || !strings.Contains(got.Stderr, `records [["sample","S000000"]], [["sample","S000001"]], [["sample","S000002"]]`) {
		t.Errorf("%+v, want one warning that names the three records", got)
	}
}

func toolReport(t *testing.T, samples map[string]string) string {
	t.Helper()
	data := map[string]any{}
	for name, reads := range samples {
		data[name] = map[string]any{"Mapped_Reads": json.Number(reads)}
	}
	content, err := json.Marshal(map[string]any{
		"report_general_stats_headers": map[string]any{"tool": map[string]any{"Mapped_Reads": map[string]any{"namespace": "Tool"}}},
		"report_general_stats_data":    map[string]any{"tool": data},
	})
	if err != nil {
		t.Fatal(err)
	}
	return writeTemp(t, "multiqc_data.json", string(content))
}

func ingestStudy(t *testing.T, path, report string, args ...string) result {
	t.Helper()
	return runScribo(t, append([]string{"ingest", "multiqc", "--db", path, "--table", "rnaseq_qc", "--module", "tool", "--map-sample", "colligo", report}, args...)...)
}

func TestIngestLinksNoFastqThatColligoHasNotReadYet(t *testing.T) {
	t.Parallel()
	pending := `INSERT INTO files (id, sample_id, origin, url, path, format, status, created_at, updated_at)
		SELECT 'pending', sample_id, origin, 'another', 'ena/PRJEB0001/SRR0000003_extra.fastq.gz', 'fastq', 'pending', created_at, updated_at
		FROM files WHERE path LIKE '%SRR0000003.fastq.gz'`
	path := colligoStudy(t, "study.sql", studyTable, addVersion, pending)

	got := ingestStudy(t, path, toolReport(t, map[string]string{"SRR0000003": "20"}))

	if got.ExitCode != 0 {
		t.Fatalf("%+v, want a success", got)
	}
	requireEdges(t, path,
		`1 rnaseq_qc [["sample","SRR0000003"]] Mapped_Reads file ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c`,
		`1 rnaseq_qc [["sample","SRR0000003"]] tool_version file ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c`)
}

func TestIngestLinksEachSampleOfTheStudyToItsFastqs(t *testing.T) {
	t.Parallel()
	path := colligoStudy(t, "replaced.sql", studyTable, addVersion)
	writeRules(t, path, studyRules)
	report := toolReport(t, map[string]string{"SRR0000001": "80", "401001d2dc26449c51c603c25f864482": "31"})

	got := ingestStudy(t, path, report)

	if got.ExitCode != 0 || got.Stdout != "" || strings.Count(got.Stderr, "WARNING") != 1 || !strings.Contains(got.Stderr, "[tool_version_unknown]") {
		t.Fatalf("%+v, want a success that reads no FASTQ again", got)
	}
	if got := fmt.Sprint(query(t, path, "SELECT sample, Mapped_Reads FROM rnaseq_qc ORDER BY sample")); got != "[[SRR0000001 80] [SRR0000002 31]]" {
		t.Errorf("records = %s", got)
	}
	const newRoot = "32a688c71ae9"
	rows := query(t, path, "SELECT record_key, field, input_kind, input_root FROM result_inputs ORDER BY id")
	want := [][]string{
		{`[["sample","SRR0000002"]]`, "Mapped_Reads", newRoot}, {`[["sample","SRR0000002"]]`, "tool_version", newRoot},
		{`[["sample","SRR0000001"]]`, "Mapped_Reads", mateOne}, {`[["sample","SRR0000001"]]`, "Mapped_Reads", mateTwo},
		{`[["sample","SRR0000001"]]`, "tool_version", mateOne}, {`[["sample","SRR0000001"]]`, "tool_version", mateTwo},
	}
	if len(rows) != len(want) {
		t.Fatalf("edges = %v", rows)
	}
	for i, row := range rows {
		if row[0] != want[i][0] || row[1] != want[i][1] || row[2] != "file" || !strings.HasPrefix(row[3], want[i][2]) {
			t.Errorf("edge %d = %v, want %v", i, row, want[i])
		}
	}

	refused := ingestStudy(t, path, toolReport(t, map[string]string{"SRR0000001": "80", "SRR0000002": "32"}))
	requireFailure(t, refused, 3, "invariant_violated")
	if got := query(t, path, "SELECT input_root FROM input_signals"); len(got) != 1 || !strings.HasPrefix(got[0][0], newRoot) {
		t.Errorf("signals = %v, want one for the FASTQ of SRR0000002", got)
	}
}

func TestIngestWithMapSampleRefusals(t *testing.T) {
	t.Parallel()
	known := map[string]string{"SRR0000001": "1", "SRR0000003": "1"}
	tests := []struct {
		name    string
		samples map[string]string
		prepare func(t *testing.T, path, report string)
		args    []string
		exit    int
		code    string
		want    string
	}{
		{"unknown sample", map[string]string{"SRR0000001": "1", "SRR0000001_1": "1"}, nil, nil, 3, "unknown_sample", `sample SRR0000001_1: no sample of the Colligo study has the accession or the id "SRR0000001_1"`},
		{"FASTQ newer than the report", known, func(t *testing.T, path, _ string) {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(fastq(path, "SRR0000003.fastq.gz"), later, later); err != nil {
				t.Fatal(err)
			}
		}, nil, 3, "stale_results", "SRR0000003.fastq.gz is newer than the results, so they were made from another file"},
		{"FASTQ gone", known, func(t *testing.T, path, _ string) {
			if err := os.Remove(fastq(path, "SRR0000003.fastq.gz")); err != nil {
				t.Fatal(err)
			}
		}, nil, 4, "input_not_found", "SRR0000003.fastq.gz does not exist"},
		{"no FASTQ", known, func(t *testing.T, path, _ string) {
			mustExec(t, path, "UPDATE files SET format = 'bam' WHERE path LIKE '%SRR0000003%'")
		}, nil, 4, "input_not_found", "sample SRR0000003: Colligo holds no FASTQ of this sample"},
		{"another mapping", known, nil, []string{"--map-sample", "guess"}, 1, "usage", `--map-sample must be colligo or as-is, not "guess"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := dbtest.ColligoStudy(t, "study.sql")
			mustExec(t, path, studyTable)
			mustExec(t, path, addVersion)
			report := toolReport(t, tt.samples)
			if tt.prepare != nil {
				tt.prepare(t, path, report)
			}
			got := ingestStudy(t, path, report, tt.args...)
			requireFailure(t, got, tt.exit, tt.code)
			if !strings.Contains(got.Stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", got.Stderr, tt.want)
			}
			if left := count(t, path, "rnaseq_qc"); left != "0" {
				t.Errorf("%s records after a refusal", left)
			}
		})
	}
	alone := newDB(t, studyTable, addVersion)
	requireFailure(t, ingestStudy(t, alone, toolReport(t, known)), 2, "colligo_required")
	as := ingestStudy(t, alone, toolReport(t, known), "--map-sample", "as-is")
	if as.ExitCode != 0 || count(t, alone, "result_inputs") != "0" {
		t.Errorf("as-is: %+v, want the names of the report and no input", as)
	}
}
