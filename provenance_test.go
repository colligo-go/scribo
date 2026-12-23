package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/contract"
	"github.com/colligo-go/scribo/internal/db/dbtest"
)

const studyTable = `CREATE TABLE rnaseq_qc (sample TEXT, Mapped_Reads INTEGER, Assigned_Reads INTEGER, Alignment_Rate REAL, note TEXT, UNIQUE(sample))`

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
	return snapshot(t, path, contract.ColligoTables...) + fmt.Sprint(query(t, path, "SELECT * FROM tool_runs WHERE tool = 'colligo'"))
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
