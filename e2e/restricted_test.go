package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/exitcode"
)

const (
	classified   = "UPDATE study_meta SET value = CAST('%s' AS BLOB) WHERE key = 'classification'"
	patientTable = `CREATE TABLE rnaseq_qc (sample TEXT COLLATE NOCASE UNIQUE, Mapped_Reads INTEGER, Alignment_Rate REAL CHECK (Alignment_Rate < 7007), note TEXT, tool_version TEXT)`
	keylessTable = `CREATE TABLE keyless (sample TEXT, note TEXT)`
	patientRules = "[[rule]]\ntable = \"rnaseq_qc\"\ncheck = \"Mapped_Reads <= input.reads\"\n"
	withdrawn    = "UPDATE samples SET source_status = 'suppressed' WHERE accession = 'SRR0000003'"
)

type patients struct {
	t    *testing.T
	path string
	args []string
}

func patientStudy(t *testing.T, classification string, args ...string) patients {
	t.Helper()
	path := colligoStudy(t, "restricted.sql", fmt.Sprintf(classified, classification), patientTable, keylessTable, withdrawn)
	return patients{t: t, path: path, args: args}
}

func (p patients) run(args ...string) result {
	p.t.Helper()
	return runScribo(p.t, append(append(slices.Clone(args[:1]), p.args...), append([]string{"--db", p.path}, args[1:]...)...)...)
}

func (p patients) upsert(args ...string) result {
	p.t.Helper()
	return p.run(append([]string{"upsert", "--table", "rnaseq_qc"}, args...)...)
}

func (p patients) saved(args ...string) {
	p.t.Helper()
	if got := p.upsert(args...); got.ExitCode != 0 {
		p.t.Fatalf("upsert %v: %+v", args, got)
	}
}

func (p patients) ingest(name, report string, args ...string) result {
	p.t.Helper()
	return p.run(append([]string{"ingest", "multiqc", "--table", "rnaseq_qc", writeTemp(p.t, name, report)}, args...)...)
}

func (p patients) file(name string) string {
	return filepath.Join(filepath.Dir(p.path), filepath.FromSlash(name))
}

func (p patients) compared(relatedness string) result {
	p.t.Helper()
	pairs := "#sample_a\tsample_b\trelatedness\tn\npatient-7\tSRR0000003\t" + relatedness + "\t9000\n"
	return p.run("ingest", "somalier", "--groups", writeTemp(p.t, "groups.csv", ""), writeTemp(p.t, "patients.pairs.tsv", pairs))
}

func (p patients) planted(args ...string) {
	p.t.Helper()
	for i := range 8 {
		p.saved("--key", fmt.Sprintf("sample=S%d", i), fmt.Sprintf("Mapped_Reads=%d", 20+i), "note=clinic 9")
	}
	p.saved(append([]string{"Mapped_Reads=7007", "note=clinic 9"}, args...)...)
}

const (
	patientFastq = "clinic/patient-7_1.fastq.gz"
	patientMate  = "clinic/patient-7_2.fastq.gz"
	thirdFastq   = "ena/PRJEB0001/SRR0000003.fastq.gz"
)

var toldOf = map[string]func(t *testing.T, study patients) result{
	"usage": func(_ *testing.T, study patients) result { return study.upsert("--key", "patient-7", "note=x") },
	"table_not_found": func(_ *testing.T, study patients) result {
		return study.run("query", "--table", "patient-7")
	},
	"column_not_found": func(_ *testing.T, study patients) result { return study.upsert("--key", "sample=x", "patient-7=3") },
	"reserved_table": func(_ *testing.T, study patients) result {
		return study.run("query", "--table", "patient-7_history")
	},
	"key_mismatch": func(_ *testing.T, study patients) result {
		return study.upsert("--key", "note=patient-7", "Mapped_Reads=1")
	},
	"no_unique_key": func(_ *testing.T, study patients) result {
		return study.run("upsert", "--table", "keyless", "--key", "sample=patient-7", "note=x")
	},
	"untyped_comparison": func(_ *testing.T, study patients) result {
		return study.run("query", "--table", "rnaseq_qc", "--where", "note>patient-7")
	},
	"colligo_required": func(t *testing.T, study patients) result {
		if scalar(t, study.path, "SELECT CAST(value AS TEXT) FROM study_meta WHERE key = 'classification'") == "restricted" {
			study.args = append(study.args, "--restricted")
		}
		study.path = newDB(t, patientTable)
		changeMode(t, study.path, 0o600)
		changeMode(t, filepath.Dir(study.path), 0o700)
		return study.upsert("--sample", "patient-7", "note=x")
	},
	"restricted_study": func(t *testing.T, study patients) result {
		const keep = "CREATE TABLE kept AS SELECT * FROM study_meta WHERE key = 'salt'; DELETE FROM study_meta WHERE key = 'salt'"
		mustExec(t, study.path, keep)
		t.Cleanup(func() { mustExec(t, study.path, "INSERT INTO study_meta SELECT * FROM kept") })
		return study.compared("0.99")
	},
	"contract_mismatch": func(t *testing.T, study patients) result {
		mustExec(t, study.path, "CREATE TABLE result_inputs (id INTEGER)")
		return study.run("query", "--table", "rnaseq_qc")
	},
	"key_not_found": func(_ *testing.T, study patients) result {
		return study.upsert("--key", "sample=patient-7", "note=x", "--update-only")
	},
	"key_already_exists": func(_ *testing.T, study patients) result {
		study.saved("--key", "sample=patient-7", "note=x")
		return study.upsert("--key", "sample=patient-7", "note=y", "--insert-only")
	},
	"duplicate_record": func(t *testing.T, study patients) result {
		report := golden(t, toolReport(t, map[string]string{"patient-7": "10", "PATIENT-7": "20"}))
		return study.ingest("patient-7.json", report, "--module", "tool")
	},
	"invalid_value": func(_ *testing.T, study patients) result {
		return study.upsert("--key", "sample=x", "Mapped_Reads=patient-7")
	},
	"unknown_sample": func(_ *testing.T, study patients) result { return study.upsert("--sample", "patient-8", "note=x") },
	"invariant_violated": func(t *testing.T, study patients) result {
		writeRules(t, study.path, patientRules)
		return study.upsert("--sample", "patient-7", "--input", study.file(patientFastq), "--input", study.file(patientMate), "Mapped_Reads=7007")
	},
	"stale_results": func(_ *testing.T, study patients) result {
		study.saved("--sample", "SRR0000003", "--input", study.file(thirdFastq), "Mapped_Reads=20")
		return study.run("stale")
	},
	"nondeterministic_change": func(_ *testing.T, study patients) result {
		for _, reads := range []string{"7007", "7008"} {
			study.saved("--sample", "patient-7", "--input", study.file(patientFastq), "Mapped_Reads="+reads, "tool_version=1.0")
		}
		return study.run("diff", "--table", "rnaseq_qc", "--run", "4", "--run", "5")
	},
	"constraint_failed": func(_ *testing.T, study patients) result {
		return study.upsert("--key", "sample=patient-7", "Alignment_Rate=7007")
	},
	"run_not_found": func(_ *testing.T, study patients) result {
		study.saved("--key", "sample=patient-7", "note=x")
		return study.run("log", "--table", "rnaseq_qc", "--key", "sample=patient-7", "--at", "run:77")
	},
	"input_not_found": func(_ *testing.T, study patients) result {
		return study.upsert("--key", "sample=x", "--input", study.file("clinic/patient-8.bam"), "note=x")
	},
	"invalid_rules": func(t *testing.T, study patients) result {
		writeRules(t, study.path, "[[rule]]\ntable = \"rnaseq_qc\"\ncheck = \"patient-7 is fine\"\n")
		return study.upsert("--key", "sample=x", "note=x")
	},
	"file_not_found": func(_ *testing.T, study patients) result {
		return study.upsert("--key", "sample=x", "note=x", "--rules", study.file("patient-7.toml"))
	},
	"invalid_format": func(_ *testing.T, study patients) result {
		return study.ingest("patient-7.json", `{"report_general_stats_data": {"tool": {"patient-7": 7007}}}`)
	},
	"file_exists": func(_ *testing.T, study patients) result {
		return study.run("export", "--table", "rnaseq_qc", "--out", study.file(patientFastq))
	},
	"module_not_found": func(t *testing.T, study patients) result {
		return study.ingest("patient-7.json", golden(t, multiqcFixture), "--module", "patient-7")
	},
	"db_busy": func(t *testing.T, study patients) result {
		defer holdWriteLock(t, study.path)()
		return study.upsert("--key", "sample=patient-7", "note=x", "--busy-timeout", "50")
	},
	"permission_denied": func(t *testing.T, study patients) result {
		if os.Geteuid() == 0 {
			t.Skip("root reads every file")
		}
		secret := study.file("patient-7.bam")
		if err := os.WriteFile(secret, nil, 0); err != nil {
			t.Fatal(err)
		}
		return study.upsert("--key", "sample=x", "--input", secret, "note=x")
	},
	"insecure_permissions": func(t *testing.T, study patients) result {
		changeMode(t, study.path, 0o640)
		return study.run("query", "--table", "rnaseq_qc")
	},
	"synced_path": func(t *testing.T, study patients) result {
		study.path = linkIn(t, study.file("Dropbox"), study.path)
		return study.run("query", "--table", "rnaseq_qc")
	},
	"io_error": func(t *testing.T, study patients) result {
		half := study.file("patient-7.db")
		content := readBytes(t, study.path)
		if err := os.WriteFile(half, content[:len(content)/2], 0o600); err != nil {
			t.Fatal(err)
		}
		study.path = half
		return study.run("query", "--table", "rnaseq_qc")
	},
	"internal": func(t *testing.T, study patients) result {
		study.saved("--sample", "patient-7", "--input", study.file(patientFastq), "Mapped_Reads=1")
		mustExec(t, study.path, "CREATE TRIGGER no_mark BEFORE INSERT ON input_signals BEGIN SELECT RAISE(ABORT, 'patient-7'); END")
		writeRules(t, study.path, patientRules)
		return study.upsert("--sample", "patient-7", "--input", study.file(patientFastq), "Mapped_Reads=7007")
	},
	"rule_unavailable": func(t *testing.T, study patients) result {
		writeRules(t, study.path, patientRules)
		return study.upsert("--key", "sample=patient-7", "Mapped_Reads=1")
	},
	"history_reconciled": func(t *testing.T, study patients) result {
		study.saved("--key", "sample=patient-7", "note=x")
		mustExec(t, study.path, "UPDATE rnaseq_qc SET note = 'patient-7 left'")
		return study.upsert("--key", "sample=patient-7", "Mapped_Reads=1")
	},
	"history_approximate": func(t *testing.T, study patients) result {
		study.saved("--key", "sample=patient-7", "note=x")
		mustExec(t, study.path, "UPDATE rnaseq_qc SET note = 'patient-7 left'")
		study.saved("--key", "sample=patient-7", "Mapped_Reads=1")
		return study.run("log", "--table", "rnaseq_qc", "--key", "sample=patient-7", "--at", "run:4")
	},
	"tool_version_unknown": func(t *testing.T, study patients) result {
		report := strings.NewReplacer(`"tool"`, `"patient-7"`, `"Tool"`, `"patient-7"`).Replace(golden(t, toolReport(t, map[string]string{"S1": "10"})))
		return study.ingest("patient-7.json", report, "--module", "patient-7")
	},
	"metrics_skipped": func(_ *testing.T, study patients) result {
		return study.ingest("multiqc_data.json", `{"report_general_stats_headers": {"tool": {"Mapped_Reads": {"namespace": "tool"}}},
			"report_general_stats_data": {"tool": {"S1": {"Mapped_Reads": 1, "tool_version": "2.0", "patient-7": [1]}}}}`, "--module", "tool")
	},
	"input_unverified": func(t *testing.T, study patients) result {
		bam := study.file("patient-7.bam")
		if err := os.WriteFile(bam, []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
		return study.upsert("--key", "sample=x", "--input", bam, "note=x")
	},
	"sheet_incomplete": func(_ *testing.T, study patients) result {
		study.saved("--sample", "SRR0000003", "--input", study.file(thirdFastq), "Mapped_Reads=20")
		return study.run("stale", "--samplesheet", study.file("again.csv"), "--template", "nfcore-rnaseq")
	},
	"run_unchanged": func(_ *testing.T, study patients) result {
		study.saved("--key", "sample=patient-7", "note=x")
		study.saved("--key", "sample=patient-7", "note=x")
		return study.run("diff", "--table", "rnaseq_qc", "--run", "4", "--run", "5")
	},
	"not_evaluated": func(_ *testing.T, study patients) result {
		study.saved("--key", "sample=SRR0000001", "Mapped_Reads=1", "note=patient-7")
		return study.run("outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads", "--group-by", "note")
	},
	"outlier_unmarked": func(_ *testing.T, study patients) result {
		study.planted("--key", "sample=patient-7")
		return study.run("outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads", "--signal")
	},
	"identity_mismatch": func(_ *testing.T, study patients) result { return study.compared("0.99") },
}

var notToldOf = map[string]string{
	"ambiguous_key":      "a table without a unique key is refused before",
	"batch_failed":       "nothing gives it yet",
	"pragma_ineffective": "only a driver that ignores a PRAGMA gives it, and no name is in it",
	"interrupted":        "its text is always the same, and TestSignalEndsAWaitingUpsertCleanly compares it whole",
	"network_filesystem": "the disk of a test is local, and only the name of the filesystem is in it",
}

var onlyWhenRestricted = []string{"restricted_study", "insecure_permissions", "synced_path"}

func changeMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func modeOf(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%04o", info.Mode().Perm())
}

func linkIn(t *testing.T, folder, path string) string {
	t.Helper()
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(folder, "patient-7.db")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	return link
}

func namesIn(text string, study patients) []string {
	var names []string
	for _, name := range []string{"patient", "srr0", "clinic", "7007", "7008", strings.ToLower(filepath.Dir(study.path))} {
		if strings.Contains(strings.ToLower(text), name) {
			names = append(names, name)
		}
	}
	return names
}

func marksIn(t *testing.T, study patients) string {
	t.Helper()
	if scalar(t, study.path, "SELECT count(*) FROM sqlite_schema WHERE name = 'input_signals'") == "0" {
		return ""
	}
	return strings.NewReplacer("7007", "", "7008", "").Replace(signals(t, study.path))
}

func TestNoCodeNamesASampleOfARestrictedStudy(t *testing.T) {
	t.Parallel()
	for _, info := range exitcode.Codes {
		told, isTold := toldOf[info.Code]
		if _, excused := notToldOf[info.Code]; isTold == excused {
			t.Errorf("%s needs a case in toldOf, or a reason in notToldOf, and not both", info.Code)
		}
		if !isTold {
			continue
		}
		t.Run(info.Code, func(t *testing.T) {
			t.Parallel()
			study := patientStudy(t, "restricted")
			got := told(t, study)

			exit := info.Status
			if info.Status == exitcode.WarningStatus {
				exit = 0
			}
			if info.Code == "internal" || info.Code == "sheet_incomplete" {
				exit = 3
			}
			if got.ExitCode != exit || !strings.Contains(got.Stderr, " ["+info.Code+"]: ") {
				t.Fatalf("%+v, want exit %d and the code %s", got, exit, info.Code)
			}
			if names := namesIn(got.Stderr, study); names != nil {
				t.Errorf("stderr holds %q:\n%s", names, got.Stderr)
			}
			if names := namesIn(fmt.Sprint(query(t, study.path, "SELECT * FROM tool_runs")), study); names != nil {
				t.Errorf("tool_runs holds %q", names)
			}
			if names := namesIn(marksIn(t, study), study); names != nil {
				t.Errorf("input_signals holds %q:\n%s", names, signals(t, study.path))
			}
			if slices.Contains(onlyWhenRestricted, info.Code) {
				return
			}

			public := patientStudy(t, "public")
			shown := told(t, public)
			switch names := namesIn(shown.Stderr, public); {
			case shown.ExitCode != got.ExitCode:
				t.Errorf("in a public study, exit %d, want %d:\n%s", shown.ExitCode, got.ExitCode, shown.Stderr)
			case names == nil && shown.Stderr != got.Stderr:
				t.Errorf("without a name to hide, a restricted study says\n%s\nand a public one\n%s", got.Stderr, shown.Stderr)
			case strings.Contains(shown.Stderr, exitcode.Redacted) && info.Code != "io_error":
				t.Errorf("a public study hides a name:\n%s", shown.Stderr)
			}
		})
	}
}

func TestStderrNamesARestrictedStudyByTheIdsOfTheContract(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "restricted")
	writeRules(t, study.path, patientRules)

	got := study.upsert("--sample", "SRR0000002", "--input", study.file("ena/PRJEB0001/SRR0000002.fastq.gz"), "Mapped_Reads=7007")
	requireFailure(t, got, 3, "invariant_violated")
	if want := "reads of a1768b499d456c71 (Mapped_Reads <= input.reads)\n"; !strings.Contains(got.Stderr, want) {
		t.Errorf("stderr = %q, want %q", got.Stderr, want)
	}

	got = study.upsert("--sample", "SRR0000002", "Mapped_Reads=7")
	requireWarnings(t, got, "rule_unavailable")
	if want := `→ record [["sample","01d3012eabdaea74"]]` + "\n"; !strings.Contains(got.Stderr, want) {
		t.Errorf("stderr = %q, want %q", got.Stderr, want)
	}
}

func TestASignalOfARestrictedStudyIsTheOneOfAPublicStudyInItsIds(t *testing.T) {
	t.Parallel()
	told := map[string]string{}
	for _, classification := range []string{"public", "restricted"} {
		study := patientStudy(t, classification)
		study.planted("--sample", "patient-7", "--input", study.file(patientFastq))
		requireOutput(t, study.run("outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads", "--group-by", "note", "--signal"))
		requireWarnings(t, study.compared("0.99"), "identity_mismatch")
		writeRules(t, study.path, patientRules)
		requireFailure(t, study.upsert("--sample", "patient-7", "--input", study.file(patientMate), "Mapped_Reads=7008"), 3, "invariant_violated")
		told[classification] = signals(t, study.path)
	}

	salt := make([]byte, 32)
	for i := range salt {
		salt[i] = byte(i)
	}
	var ids []string
	for _, name := range []string{"patient-7", "PATIENT-7", "SRR0000003", "clinic 9"} {
		quoted := `"` + name + `"`
		if !strings.Contains(told["public"], quoted) {
			t.Errorf("no signal of the public study has %s:\n%s", quoted, told["public"])
		}
		ids = append(ids, quoted, `"`+db.NewStudy([]byte("restricted"), salt).Name(name)+`"`)
	}
	if want := strings.NewReplacer(ids...).Replace(told["public"]); told["restricted"] != want || strings.Count(want, "\n") != 4 {
		t.Errorf("signals of the restricted study:\n%s\nwant those of the public one in its ids:\n%s", told["restricted"], want)
	}
}

func TestAMismatchOfARestrictedStudyIsTakenBackByItsIds(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "restricted")
	requireWarnings(t, study.compared("0.99"), "identity_mismatch")

	requireSuccess(t, study.compared("0.01"))

	if got := fmtRows(query(t, study.path, "SELECT signal, count(DISTINCT input_root) FROM input_signals GROUP BY run_id ORDER BY run_id")); got != "[[identity_mismatch 3] [identity_confirmed 3]]" {
		t.Errorf("signals %s, want the mismatch of the 3 FASTQs and then that they are confirmed", got)
	}
}

func TestStdoutOfARestrictedStudyKeepsTheNames(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "restricted")
	for _, reads := range []string{"7007", "7008"} {
		study.saved("--sample", "patient-7", "--input", study.file(patientFastq), "Mapped_Reads="+reads, "tool_version=1.0")
	}
	study.saved("--sample", "SRR0000003", "--input", study.file(thirdFastq), "Mapped_Reads=20")
	for i := range 7 {
		study.saved("--key", fmt.Sprintf("sample=S%d", i), fmt.Sprintf("Mapped_Reads=%d", 20+i))
	}

	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"query", "--table", "rnaseq_qc"}, []string{"patient-7", "7008", "SRR0000003"}},
		{[]string{"export", "--table", "rnaseq_qc"}, []string{"patient-7", "7008", "SRR0000003"}},
		{[]string{"log", "--table", "rnaseq_qc", "--key", "sample=patient-7"}, []string{"7007", "7008"}},
		{[]string{"diff", "--table", "rnaseq_qc", "--run", "4", "--run", "5"}, []string{"PATIENT-7", "7007", "7008"}},
		{[]string{"outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads"}, []string{"PATIENT-7", "7008"}},
		{[]string{"stale"}, []string{"SRR0000003"}},
	} {
		got := study.run(tt.args...)
		for _, want := range tt.want {
			if !strings.Contains(got.Stdout, want) {
				t.Errorf("%s: stdout does not have %q: %+v", tt.args[0], want, got)
			}
		}
		if names := namesIn(got.Stderr, study); names != nil {
			t.Errorf("%s: stderr holds %q:\n%s", tt.args[0], names, got.Stderr)
		}
	}
}

func TestAnErrorFromBeforeTheDatabaseIsOpenedHidesTheSame(t *testing.T) {
	t.Parallel()
	const asTyped, hidden = "ERROR [usage]: unknown flag: --patient-7\n", "ERROR [usage]: unknown flag: [REDACTED]\n"
	restricted, public := patientStudy(t, "restricted").path, patientStudy(t, "public").path
	unclassified := dbtest.ColligoStudy(t, "study.sql")
	mustExec(t, unclassified, "DROP TABLE study_meta")
	half := patientStudy(t, "public").file("half.db")
	if err := os.WriteFile(half, readBytes(t, public)[:8192], 0o600); err != nil {
		t.Fatal(err)
	}
	table := writeTemp(t, "reads.tsv", "sample\treads\n")
	nowhere := filepath.Join(t.TempDir(), "study.db")

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"a restricted study", []string{"upsert", "--patient-7", "--db", restricted}, hidden},
		{"with the path in one argument", []string{"upsert", "--patient-7", "--db=" + restricted}, hidden},
		{"with the path before the command", []string{"--db", restricted, "upsert", "--patient-7"}, hidden},
		{"with the path after another unknown flag", []string{"upsert", "--patient-7", "--patient-8", "x", "--db", restricted}, hidden},
		{"a study that says nothing of its class", []string{"upsert", "--patient-7", "--db", unclassified}, hidden},
		{"a study that cannot be read", []string{"upsert", "--patient-7", "--db", half}, hidden},
		{"a public study", []string{"upsert", "--patient-7", "--db", public}, asTyped},
		{"a public study that the user calls restricted", []string{"upsert", "--patient-7", "--db", public, "--restricted"}, hidden},
		{"a public study, and a help that comes too late", []string{"upsert", "--patient-7", "--db", public, "--help"}, asTyped},
		{"a database without a study", []string{"upsert", "--patient-7", "--db", newDB(t)}, asTyped},
		{"a file that is no database", []string{"upsert", "--patient-7", "--db", table}, asTyped},
		{"a folder", []string{"upsert", "--patient-7", "--db", t.TempDir()}, asTyped},
		{"no such file", []string{"upsert", "--patient-7", "--db", nowhere}, asTyped},
		{"no database named", []string{"upsert", "--patient-7"}, asTyped},
		{"no database named, and the user says restricted", []string{"upsert", "--patient-7", "--restricted"}, hidden},
	} {
		got := runScribo(t, tt.args...)
		if got.ExitCode != 1 || got.Stdout != "" || !strings.HasPrefix(got.Stderr, tt.want) {
			t.Errorf("%s: %+v, want exit 1 and %q", tt.name, got, tt.want)
		}
	}
	if _, err := os.Stat(nowhere); err == nil {
		t.Error("looking for the study made the file")
	}
}

func TestLookingForTheClassOfAStudyChangesNothing(t *testing.T) {
	t.Parallel()
	for _, journalMode := range []string{"WAL", "DELETE"} {
		study := patientStudy(t, "restricted")
		study.saved("--key", "sample=patient-7", "note=x")
		mustExec(t, study.path, "PRAGMA journal_mode = "+journalMode)
		before := filesIn(t, filepath.Dir(study.path))

		requireFailure(t, study.upsert("--patient-7"), 1, "usage")

		requireSameFiles(t, filepath.Dir(study.path), before)
	}
}

func TestNoCommandOpensARestrictedStudyThatOthersReach(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "restricted")
	study.saved("--key", "sample=patient-7", "Mapped_Reads=1")
	directory := filepath.Dir(study.path)
	changeMode(t, directory, 0o710)
	before := filesIn(t, directory)
	report := writeTemp(t, "multiqc_data.json", golden(t, multiqcFixture))

	commands := [][]string{
		{"query", "--table", "rnaseq_qc"},
		{"export", "--table", "rnaseq_qc", "--out", study.file("patient-7.tsv")},
		{"log", "--table", "rnaseq_qc", "--key", "sample=patient-7"},
		{"stale", "--samplesheet", study.file("patient-7.csv"), "--template", "nfcore-rnaseq"},
		{"diff", "--table", "rnaseq_qc", "--run", "4", "--run", "5"},
		{"outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads"},
		{"upsert", "--table", "rnaseq_qc", "--key", "sample=patient-7", "note=x"},
		{"upsert", "--table", "rnaseq_qc", "--key", "sample=patient-7", "note=x", "--dry-run"},
		{"ingest", "multiqc", "--table", "rnaseq_qc", report},
		{"ingest", "somalier", "--groups", writeTemp(t, "groups.csv", ""), somalierPairs(t, "1 2 0.99 9000")},
	}
	for _, args := range commands {
		got := study.run(args...)
		requireFailure(t, got, 5, "insecure_permissions")
		if names := namesIn(got.Stderr, study); names != nil {
			t.Errorf("%s: stderr holds %q:\n%s", args[0], names, got.Stderr)
		}
	}
	requireSameFiles(t, directory, before)

	study.args = []string{"--allow-insecure-permissions"}
	got := study.upsert("--key", "sample=patient-7", "note=x")
	requireWarnings(t, got, "insecure_permissions")
	if shape := scalar(t, study.path, "SELECT argv_shape FROM tool_runs ORDER BY id DESC LIMIT 1"); !strings.Contains(shape, "allow-insecure-permissions") {
		t.Errorf("argv_shape = %s, want the flag that opened the study", shape)
	}
}

func TestAFolderOfTheUserIsCopiedToACloudToo(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "restricted")
	variable := "COLLIGO_SYNC_DIRS=/nowhere" + string(filepath.ListSeparator) + filepath.Dir(study.path)
	args := []string{"upsert", "--db", study.path, "--table", "rnaseq_qc", "--key", "sample=patient-7", "note=x"}

	requireFailure(t, runScriboWith(variable, args...), 5, "synced_path")

	requireWarnings(t, runScriboWith(variable, append(args, "--allow-synced-path")...), "synced_path")
	if shape := scalar(t, study.path, "SELECT argv_shape FROM tool_runs ORDER BY id DESC LIMIT 1"); !strings.Contains(shape, "allow-synced-path") {
		t.Errorf("argv_shape = %s, want the flag that opened the study", shape)
	}
}

func TestAFileMadeFromARestrictedStudyIsForItsOwnerAlone(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ classification, replaced string }{{"restricted", "0600"}, {"public", "0640"}} {
		study := patientStudy(t, tt.classification)
		study.saved("--sample", "SRR0000003", "--input", study.file(thirdFastq), "Mapped_Reads=20")
		for name, args := range map[string][]string{
			"export":      {"export", "--table", "rnaseq_qc", "--out"},
			"samplesheet": {"stale", "--template", "nfcore-rnaseq", "--samplesheet"},
		} {
			out := filepath.Join(t.TempDir(), "out")
			if got := study.run(append(args, out)...); got.ExitCode != 0 && got.ExitCode != 3 {
				t.Fatalf("%+v", got)
			}
			if mode := modeOf(t, out); (mode == "0600") != (tt.classification == "restricted") {
				t.Errorf("%s of a %s study: mode %s", name, tt.classification, mode)
			}
			changeMode(t, out, 0o640)
			if got := study.run(append(args, out, "--overwrite")...); got.ExitCode != 0 && got.ExitCode != 3 {
				t.Fatalf("%+v", got)
			}
			if mode := modeOf(t, out); mode != tt.replaced {
				t.Errorf("%s of a %s study over a file of mode 0640: mode %s, want %s", name, tt.classification, mode, tt.replaced)
			}
		}
	}
}

func TestAFileMadeFromARestrictedStudyIsNotWrittenWhereItIsCopied(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "restricted")
	study.saved("--key", "sample=patient-7", "note=x")
	cloud := filepath.Join(t.TempDir(), "OneDrive - Hospital")
	if err := os.Mkdir(cloud, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(cloud, "patient-7.tsv")

	got := study.run("export", "--table", "rnaseq_qc", "--out", out)
	requireFailure(t, got, 5, "synced_path")
	if names := namesIn(got.Stderr, study); names != nil || strings.Contains(got.Stderr, cloud) {
		t.Errorf("stderr names the place: %s", got.Stderr)
	}
	if files := filesIn(t, cloud); len(files) != 0 {
		t.Errorf("the folder has %v, want nothing", files)
	}

	requireWarnings(t, study.run("export", "--table", "rnaseq_qc", "--out", out, "--allow-synced-path"), "synced_path")
	if content := readFile(t, out); !strings.Contains(content, "patient-7") {
		t.Errorf("the file has %q, want the record", content)
	}
	public := patientStudy(t, "public")
	requireSuccess(t, public.run("export", "--table", "rnaseq_qc", "--out", filepath.Join(cloud, "public.tsv")))
}
