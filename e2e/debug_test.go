package e2e

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var debugLog = regexp.MustCompile(`^(DEBUG \d+\.\d{3} ms: \S.*\n)+$`)

func TestDebugShowsTheStatementsAndNoValue(t *testing.T) {
	t.Parallel()
	study := patientStudy(t, "public")
	study.planted("--sample", "patient-7", "--input", study.file(patientFastq))
	report := writeTemp(t, "patient-7.json", golden(t, toolReport(t, map[string]string{"patient-7": "7007"})))

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"upsert", "--table", "rnaseq_qc", "--sample", "patient-7", "--input", study.file(patientFastq), "Mapped_Reads=7008", "note=clinic"}, `: UPDATE "rnaseq_qc" SET `},
		{[]string{"query", "--table", "rnaseq_qc", "--where", "Mapped_Reads=7008", "--where", "note=clinic"}, `"Mapped_Reads" = ? AND "note" = ?`},
		{[]string{"export", "--table", "rnaseq_qc", "--out", filepath.Join(t.TempDir(), "patient-7.tsv"), "--overwrite"}, `SELECT +"sample", `},
		{[]string{"log", "--table", "rnaseq_qc", "--key", "sample=patient-7"}, `FROM "rnaseq_qc_history"`},
		{[]string{"outliers", "--table", "rnaseq_qc", "--field", "Mapped_Reads", "--signal"}, ": INSERT INTO input_signals "},
		{[]string{"ingest", "multiqc", "--table", "rnaseq_qc", "--module", "tool", "--tool-version", "1.0", report}, ": COMMIT\n"},
		{[]string{"ingest", "somalier", "--groups", writeTemp(t, "groups.csv", ""), writeTemp(t, "patient-7.tsv", "sample_a\tsample_b\trelatedness\tn\npatient-7\tSRR0000002\t0.01\t7007\n")}, "FROM samples "},
	} {
		plain := study.run(tt.args...)
		got := study.run(append(tt.args, "--debug")...)
		if got.ExitCode != 0 || plain.ExitCode != 0 || plain.Stderr != "" || got.Stdout != plain.Stdout {
			t.Errorf("%v: %+v\nwithout --debug: %+v", tt.args, got, plain)
			continue
		}
		if !debugLog.MatchString(got.Stderr) || !strings.Contains(got.Stderr, tt.want) {
			t.Errorf("%v: stderr = %s\nwant only statements, and %q in one", tt.args, got.Stderr, tt.want)
		}
		if names := namesIn(got.Stderr, study); names != nil {
			t.Errorf("%v: the log holds %q:\n%s", tt.args, names, got.Stderr)
		}
	}
	if shape := scalar(t, study.path, "SELECT argv_shape FROM tool_runs ORDER BY id DESC LIMIT 1"); !strings.Contains(shape, `"debug"`) {
		t.Errorf("argv_shape = %s, want the flag", shape)
	}
}

func TestDebugIsRefusedInARestrictedStudy(t *testing.T) {
	t.Parallel()
	const want = "ERROR [restricted_study]: --debug is not for a restricted study\n→ it would log everything that is done with data under controlled access\n"
	restricted, public := patientStudy(t, "restricted"), patientStudy(t, "public")
	before := filesIn(t, filepath.Dir(restricted.path))

	for _, args := range [][]string{
		{"query", "--table", "rnaseq_qc", "--debug"}, {"upsert", "--table", "rnaseq_qc", "--key", "sample=patient-7", "note=x", "--debug"},
	} {
		if got := restricted.run(args...); got.ExitCode != 2 || got.Stdout != "" || got.Stderr != want {
			t.Errorf("%v: %+v", args, got)
		}
		if got := public.run(append(args, "--restricted")...); got.ExitCode != 2 || got.Stdout != "" || got.Stderr != want {
			t.Errorf("%v in a public study, with --restricted: %+v", args, got)
		}
	}
	requireSameFiles(t, filepath.Dir(restricted.path), before)
}
