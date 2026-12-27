package sqlite

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
)

const recordS1, recordS2 = `[["sample","S1"]]`, `[["sample","S2"]]`

func changedAt(row int) string {
	return fmt.Sprintf("2026-11-06T12:00:0%d.000Z", row)
}

func historyOfThreeRuns(t *testing.T) *Backend {
	t.Helper()
	backend, _ := historyFixture(t)
	for range 4 {
		if _, err := backend.BeginRun(context.Background(), db.RunMeta{ToolVersion: "v"}); err != nil {
			t.Fatal(err)
		}
	}
	for i, row := range []struct {
		runID            int64
		recordKey, field string
		value            any
		source           string
	}{
		{1, recordS1, "reads", "1", "scribo"},
		{1, recordS1, "note", "a", "scribo"},
		{1, recordS2, "reads", "5", "scribo"},
		{2, recordS1, "reads", "2", "scribo"},
		{2, recordS1, "note", nil, "reconciled"},
		{4, recordS2, "reads", "6", "scribo"},
	} {
		if _, err := backend.db.Exec(`INSERT INTO rnaseq_qc_history
			(run_id, record_key, field, old_value, old_is_null, new_value, new_is_null, source, changed_at)
			VALUES (?, ?, ?, NULL, 1, ?, ? IS NULL, ?, ?)`,
			row.runID, row.recordKey, row.field, row.value, row.value, row.source, changedAt(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	return backend
}

func TestHistoryAtIsTheLastRowOfEachFieldUpToThere(t *testing.T) {
	backend := historyOfThreeRuns(t)
	row := func(id, runID int64, recordKey, field, value, source string) db.HistoryRow {
		return db.HistoryRow{
			ID: id, RunID: runID, RecordKey: recordKey, Field: field, Source: source, ChangedAt: changedAt(int(id)),
			Old: db.Value{IsNull: true}, New: db.Value{Raw: value, IsNull: value == ""},
		}
	}
	for _, tt := range []struct {
		table string
		id    int64
		want  []db.HistoryRow
	}{
		{"rnaseq_qc", 0, nil},
		{"rnaseq_qc", 1, []db.HistoryRow{row(1, 1, recordS1, "reads", "1", "scribo")}},
		{"rnaseq_qc", 4, []db.HistoryRow{
			row(2, 1, recordS1, "note", "a", "scribo"), row(4, 2, recordS1, "reads", "2", "scribo"), row(3, 1, recordS2, "reads", "5", "scribo"),
		}},
		{"rnaseq_qc", 99, []db.HistoryRow{
			row(5, 2, recordS1, "note", "", "reconciled"), row(4, 2, recordS1, "reads", "2", "scribo"), row(6, 4, recordS2, "reads", "6", "scribo"),
		}},
		{"never_written", 99, nil},
	} {
		got, err := backend.HistoryAt(context.Background(), tt.table, tt.id)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("HistoryAt(%s, %d) = %+v, %v\nwant %+v", tt.table, tt.id, got, err, tt.want)
		}
	}
}

func TestLastRowOfARunWithoutRowsIsTheOneOfTheRunsBefore(t *testing.T) {
	backend := historyOfThreeRuns(t)
	for _, tt := range []struct {
		table string
		runID int64
		id    int64
		found bool
	}{
		{"rnaseq_qc", 1, 3, true}, {"rnaseq_qc", 2, 5, true}, {"rnaseq_qc", 4, 6, true},
		{"rnaseq_qc", 3, 5, false}, {"rnaseq_qc", 5, 6, false}, {"rnaseq_qc", 0, 0, false},
		{"never_written", 1, 0, false},
	} {
		id, found, err := backend.LastRowOfRun(context.Background(), tt.table, tt.runID)
		if id != tt.id || found != tt.found || err != nil {
			t.Errorf("LastRowOfRun(%s, %d) = %d, %v, %v, want %d, %v", tt.table, tt.runID, id, found, err, tt.id, tt.found)
		}
	}
}

func TestEdgeHistoryHasEveryEdgeAndTheLastRowOfItsRun(t *testing.T) {
	backend := historyOfThreeRuns(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	elsewhere := fileEdge(recordS1, "reads", "e")
	elsewhere.Table = "other_qc"
	tx, err := backend.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i, edges := range [][]db.InputEdge{
		{fileEdge(recordS1, "reads", "a"), fileEdge(recordS1, "reads", "b"), fileEdge(recordS2, "reads", "a")},
		{fileEdge(recordS1, "reads", "c"), elsewhere},
		{fileEdge(recordS1, "note", "d")},
	} {
		if err := tx.AppendInputs(ctx, edges, int64(i+1), at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	edge := func(runID, lastRow int64, recordKey, field, root string) db.RecordedEdge {
		return db.RecordedEdge{
			InputEdge: fileEdge(recordKey, field, root), RunID: runID, LastRow: lastRow,
			RecordedAt: fmt.Sprintf("2026-11-06T12:00:0%d.000Z", runID-1),
		}
	}
	ofS1 := []db.RecordedEdge{
		edge(1, 3, recordS1, "reads", "a"), edge(1, 3, recordS1, "reads", "b"), edge(2, 5, recordS1, "reads", "c"), edge(3, 0, recordS1, "note", "d"),
	}
	for _, tt := range []struct {
		table   string
		records []string
		want    []db.RecordedEdge
	}{
		{"rnaseq_qc", []string{recordS1}, ofS1},
		{"rnaseq_qc", []string{recordS2, recordS1}, []db.RecordedEdge{ofS1[0], ofS1[1], edge(1, 3, recordS2, "reads", "a"), ofS1[2], ofS1[3]}},
		{"rnaseq_qc", []string{`[["sample","S3"]]`}, nil},
		{"rnaseq_qc", nil, nil},
		{"never_written", []string{recordS1}, nil},
	} {
		got, err := backend.EdgeHistory(ctx, tt.table, tt.records)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("EdgeHistory(%s, %s) = %+v, %v\nwant %+v", tt.table, tt.records, got, err, tt.want)
		}
	}
}

func TestReadsOfADatabaseThatScriboNeverWroteFindNothing(t *testing.T) {
	backend := newQCBackend(t, qcDDL)
	ctx := context.Background()
	if _, err := backend.db.Exec("DROP TABLE IF EXISTS result_inputs"); err != nil {
		t.Fatal(err)
	}
	if edges, err := backend.EdgeHistory(ctx, "rnaseq_qc", []string{recordS1}); edges != nil || err != nil {
		t.Errorf("EdgeHistory = %v, %v, want none", edges, err)
	}
	if rows, err := backend.HistoryAt(ctx, "rnaseq_qc", 1); rows != nil || err != nil {
		t.Errorf("HistoryAt = %v, %v, want none", rows, err)
	}
}

func TestRunsAreThoseOfScriboHoweverMany(t *testing.T) {
	backend := newRunBackend(t)
	ctx := context.Background()
	first, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "v0.4.0", Step: "align"})
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.EndRun(ctx, first, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.db.Exec(`INSERT INTO tool_runs (contract_version, tool, tool_version, git_sha, go_version, argv_shape, started_at)
		VALUES (3, 'colligo', 'v', 'g', 'go', 'verify', '2026-11-06T12:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 40000)
	for i := range ids {
		ids[i] = int64(i + 1)
	}

	runs, err := backend.Runs(ctx, ids)

	if err != nil {
		t.Fatal(err)
	}
	got, ok := runs[first]
	if len(runs) != 1 || !ok || got.ToolVersion != "v0.4.0" || got.Step != "align" || got.ExitCode.Int64 != 3 {
		t.Errorf("runs = %+v, want only run %d of Scribo", runs, first)
	}
	if runs, err := backend.Runs(ctx, nil); len(runs) != 0 || err != nil {
		t.Errorf("no id: runs = %v, %v", runs, err)
	}
}
