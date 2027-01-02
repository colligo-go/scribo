package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		return study.upsert("--sample", "patient-7", "note=x")
	},
	"restricted_study": func(_ *testing.T, study patients) result {
		return study.run("outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads", "--signal")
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
}

var notToldOf = map[string]string{
	"ambiguous_key":      "a table without a unique key is refused before",
	"batch_failed":       "nothing gives it yet",
	"synced_path":        "nothing gives it yet",
	"pragma_ineffective": "only a driver that ignores a PRAGMA gives it, and no name is in it",
	"interrupted":        "its text is always the same, and TestSignalEndsAWaitingUpsertCleanly compares it whole",
	"network_filesystem": "the disk of a test is local, and only the name of the filesystem is in it",
	"outlier_unmarked":   "--signal is refused in a restricted study",
	"identity_mismatch":  "the identity of samples is refused in a restricted study",
}

var onlyWhenRestricted = []string{"restricted_study"}

func namesIn(text string, study patients) []string {
	var names []string
	for _, name := range []string{"patient", "srr0", "clinic", "7007", "7008", strings.ToLower(filepath.Dir(study.path))} {
		if strings.Contains(strings.ToLower(text), name) {
			names = append(names, name)
		}
	}
	return names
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
	study := patientStudy(t, "restricted")
	study.saved("--key", "sample=patient-7", "note=x")
	before := filesIn(t, filepath.Dir(study.path))

	requireFailure(t, study.upsert("--patient-7"), 1, "usage")

	requireSameFiles(t, filepath.Dir(study.path), before)
}
