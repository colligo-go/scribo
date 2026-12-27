package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reportWith(t *testing.T, name, versions string) string {
	t.Helper()
	report := writeTemp(t, name, golden(t, nfcoreFixture))
	if versions != "" {
		if err := os.WriteFile(versionsBeside(report), []byte(versions), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return report
}

func versionsBeside(report string) string {
	return filepath.Join(filepath.Dir(report), "multiqc_software_versions.txt")
}

func versionsIn(t *testing.T, path, table string) string {
	t.Helper()
	return fmtRows(query(t, path, "SELECT sample, ifnull(tool_version, 'NULL') FROM "+table+" ORDER BY sample"))
}

func TestIngestReadsTheVersionBesideTheReport(t *testing.T) {
	t.Parallel()
	for module, want := range map[string]string{
		"star":                    "[[SRR6357072 2.7.11b] [SRR6357073 2.7.11b]]",
		"picard: mark duplicates": "[[SRR6357072 3.5.0] [SRR6357073 3.5.0]]",
		"fastqc (raw)":            "[[SRR6357072 0.13.0] [SRR6357072 Read 1 0.13.0] [SRR6357072 Read 2 0.13.0] [SRR6357073 0.13.0]]",
		"salmon":                  "[[SRR6357072 2.11.0] [SRR6357073 2.11.0]]",
	} {
		t.Run(module, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, schemaOf(t, nfcoreFixture, "qc", "--module", module))

			requireSuccess(t, ingest(t, path, "qc", nfcoreFixture, "--module", module))

			if got := versionsIn(t, path, "qc"); got != want {
				t.Errorf("versions = %s, want %s", got, want)
			}
		})
	}
}

func TestIngestWithoutAVersionLeavesNoOldOneBesideTheNewValues(t *testing.T) {
	t.Parallel()
	const both = "[[SRR6357072 NULL] [SRR6357073 NULL]]"
	for name, tt := range map[string]struct {
		module, report, versions, why string
	}{
		"no file of versions":        {"star", "multiqc_data.json", "", "→ give it with --tool-version\n"},
		"a file of another report":   {"star", "renamed.json", "Sample\tstar\nSTAR_ALIGN\t2.7.11b\n", "→ give it with --tool-version\n"},
		"a file without the tool":    {"star", "multiqc_data.json", "Sample\tsalmon\nSALMON\t2.11.0\n", "→ give it with --tool-version\n"},
		"two versions":               {"samtools: stats", "multiqc_data.json", golden(t, versionsFixture), "→ multiqc_software_versions.txt has 1.21, 1.25; give the one that made these values with --tool-version\n"},
		"a file that is not a table": {"star", "multiqc_data.json", "Sample\tstar\nSTAR_ALIGN\n", "→ multiqc_software_versions.txt: line 2 has 1 cells and the header has 2; give it with --tool-version\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, schemaOf(t, nfcoreFixture, "qc", "--module", tt.module))
			requireSuccess(t, ingest(t, path, "qc", reportWith(t, "multiqc_data.json", ""), "--module", tt.module, "--tool-version", "0.1"))
			report := reportWith(t, tt.report, tt.versions)

			got := ingest(t, path, "qc", report, "--module", tt.module)

			requireWarnings(t, got, "tool_version_unknown")
			if want := "]: the report records no version of " + tt.module + "; tool_version is NULL\n" + tt.why; !strings.HasSuffix(got.Stderr, want) {
				t.Errorf("stderr = %q, want it to end in %q", got.Stderr, want)
			}
			if got := versionsIn(t, path, "qc"); got != both {
				t.Errorf("versions = %s, want %s", got, both)
			}
			const removed = "[[0.1 1] [0.1 1]]"
			if got := fmtRows(query(t, path, "SELECT old_value, new_is_null FROM qc_history WHERE run_id = 2")); got != removed {
				t.Errorf("history of the second run = %s, want the old version removed from both records: %s", got, removed)
			}
		})
	}
}

func TestIngestNamesTheSamplesWithoutAVersion(t *testing.T) {
	t.Parallel()
	report := writeTemp(t, "multiqc_data.json", `{
	  "report_general_stats_headers": {"tool": {"reads": {"namespace": "tool"}}},
	  "report_general_stats_data": {"tool": {"S1": {"reads": 1, "tool_version": "2.0"}, "S2": {"reads": 2}, "S3": {"reads": 3, "tool_version": ""}}}
	}`)
	path := newDB(t, schemaOf(t, report, "qc", "--module", "tool"))

	got := ingest(t, path, "qc", report, "--module", "tool")

	requireWarnings(t, got, "tool_version_unknown")
	if want := "the report records no version of tool for S2, S3; their tool_version is NULL\n"; !strings.Contains(got.Stderr, want) {
		t.Errorf("stderr = %q, want %q", got.Stderr, want)
	}
	if got, want := versionsIn(t, path, "qc"), "[[S1 2.0] [S2 NULL] [S3 NULL]]"; got != want {
		t.Errorf("versions = %s, want %s", got, want)
	}

	requireSuccess(t, ingest(t, path, "qc", report, "--module", "tool", "--tool-version", "2.0"))
	if got, want := versionsIn(t, path, "qc"), "[[S1 2.0] [S2 2.0] [S3 2.0]]"; got != want {
		t.Errorf("versions = %s, want %s", got, want)
	}

	if err := os.WriteFile(versionsBeside(report), []byte("Sample\ttool\nTOOL\t3.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	requireSuccess(t, ingest(t, path, "qc", report, "--module", "tool"))
	if got, want := versionsIn(t, path, "qc"), "[[S1 2.0] [S2 3.0] [S3 3.0]]"; got != want {
		t.Errorf("versions = %s, want the one in the data of S1 kept: %s", got, want)
	}
}

func TestAFileOfVersionsThatCannotBeOpenedIsNamed(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	report := reportWith(t, "multiqc_data.json", "Sample\tstar\nSTAR_ALIGN\t2.7.11b\n")
	if err := os.Chmod(versionsBeside(report), 0); err != nil {
		t.Fatal(err)
	}
	path := newDB(t, schemaOf(t, nfcoreFixture, "qc", "--module", "star"))

	got := ingest(t, path, "qc", report, "--module", "star")

	requireWarnings(t, got, "tool_version_unknown")
	if want := versionsBeside(report) + ": permission denied; give it with --tool-version\n"; !strings.HasSuffix(got.Stderr, want) {
		t.Errorf("stderr = %q, want it to end in %q", got.Stderr, want)
	}
}

func TestToolVersionMustAgreeWithTheReport(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, report, module, version, want string
	}{
		{"the version of a sample", multiqcFixture, "fastp", "0.24.0", "the report has fastp 0.23.4 for HG001, not the 0.24.0 of --tool-version"},
		{"the version beside the report", nfcoreFixture, "star", "2.7.10a", "multiqc_software_versions.txt has star 2.7.11b, not the 2.7.10a of --tool-version"},
		{"none of the two beside it", nfcoreFixture, "samtools: stats", "1.3", "multiqc_software_versions.txt has samtools: stats 1.21, 1.25, not the 1.3 of --tool-version"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := newDB(t, schemaOf(t, tt.report, "qc", "--module", tt.module))

			got := ingest(t, path, "qc", tt.report, "--module", tt.module, "--tool-version", tt.version)

			requireFailure(t, got, 1, "usage")
			if !strings.Contains(got.Stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", got.Stderr, tt.want)
			}
			if n := count(t, path, "qc"); n != "0" {
				t.Errorf("%s records after a refusal", n)
			}
		})
	}

	path := newDB(t, schemaOf(t, nfcoreFixture, "qc", "--module", "samtools: stats"))
	requireSuccess(t, ingest(t, path, "qc", nfcoreFixture, "--module", "samtools: stats", "--tool-version", "1.25"))
	if got, want := versionsIn(t, path, "qc"), "[[SRR6357072 1.25] [SRR6357073 1.25]]"; got != want {
		t.Errorf("versions = %s, want %s", got, want)
	}
}

func TestToolVersionRefusals(t *testing.T) {
	t.Parallel()
	path := newDB(t, golden(t, generalGolden))
	for want, args := range map[string][]string{
		"--tool-version is for --module, which is missing": {"--tool-version", "1.0"},
		"--tool-version needs a version":                   {"--module", "fastp", "--tool-version", ""},
	} {
		got := ingest(t, path, "qc", multiqcFixture, args...)
		requireFailure(t, got, 1, "usage")
		if !strings.Contains(got.Stderr, want) {
			t.Errorf("stderr = %q, want %q", got.Stderr, want)
		}
	}
}

func TestIngestOfAModuleNeedsAColumnForTheVersion(t *testing.T) {
	t.Parallel()
	path := newDB(t, schemaFor(t, "star_qc", "--module", "star"), "ALTER TABLE star_qc DROP COLUMN tool_version")

	got := ingest(t, path, "star_qc", multiqcFixture, "--module", "star")

	requireFailure(t, got, 2, "column_not_found")
	if want := "column tool_version does not exist in star_qc"; !strings.Contains(got.Stderr, want) {
		t.Errorf("stderr = %q, want %q", got.Stderr, want)
	}
}
