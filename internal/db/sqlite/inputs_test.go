package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
)

func inputsTx(t *testing.T) db.Tx {
	t.Helper()
	ctx := context.Background()
	backend := newQCBackend(t, qcDDL)
	if err := backend.EnsureContractTables(ctx); err != nil {
		t.Fatal(err)
	}
	if err := backend.EnsureHistoryTable(ctx, "rnaseq_qc"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := backend.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

func fileEdge(recordKey, field, root string) db.InputEdge {
	return db.InputEdge{Table: "rnaseq_qc", RecordKey: recordKey, Field: field, Input: db.Input{Kind: db.InputFile, Root: root}}
}

func TestCurrentInputsAreThoseOfTheRunThatAddedTheLast(t *testing.T) {
	ctx := context.Background()
	tx := inputsTx(t)
	const s1, s2 = `[["sample","S1"]]`, `[["sample","S2"]]`
	other := fileEdge(s1, "reads", "z")
	other.Table = "other_qc"
	result := db.InputEdge{Table: "rnaseq_qc", RecordKey: s1, Field: "rate", Input: db.Input{Kind: db.InputResult, Root: `["a",[["k","v"]],3]`}}
	first := []db.InputEdge{fileEdge(s1, "reads", "a"), fileEdge(s1, "reads", "b"), fileEdge(s1, "rate", "a"), result}
	if err := tx.AppendInputs(ctx, first, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.AppendInputs(ctx, []db.InputEdge{fileEdge(s1, "reads", "c"), fileEdge(s1, "reads", "d")}, 2, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tx.AppendInputs(ctx, []db.InputEdge{fileEdge(s2, "reads", "e"), other}, 3, time.Now()); err != nil {
		t.Fatal(err)
	}

	current, err := tx.CurrentInputs(ctx, "rnaseq_qc", s1)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]db.Input{
		"reads": {{Kind: db.InputFile, Root: "c"}, {Kind: db.InputFile, Root: "d"}},
		"rate":  {{Kind: db.InputFile, Root: "a"}, result.Input},
	}
	if fmt.Sprint(current) != fmt.Sprint(want) {
		t.Errorf("current edges = %v\nwant %v", current, want)
	}
}

func TestLastHistoryID(t *testing.T) {
	ctx := context.Background()
	tx := inputsTx(t)
	const s1, s2 = `[["sample","S1"]]`, `[["sample","S2"]]`
	change := []db.FieldChange{{Field: "note", OldValue: db.Value{IsNull: true}, NewValue: db.Value{Raw: "a"}}}
	later := time.Now()
	for _, write := range []struct {
		recordKey string
		at        time.Time
	}{{s1, later}, {s1, later.Add(-time.Hour)}, {s2, later}} {
		if err := tx.AppendHistory(ctx, "rnaseq_qc", write.recordKey, change, 1, write.at, db.SourceScribo); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		table, recordKey string
		want             int64
	}{{"rnaseq_qc", s1, 2}, {"rnaseq_qc", s2, 3}, {"rnaseq_qc", `[["sample","S3"]]`, 0}, {"never_written", s1, 0}} {
		if got, err := tx.LastHistoryID(ctx, tt.table, tt.recordKey); got != tt.want || err != nil {
			t.Errorf("LastHistoryID(%s, %s) = %d, %v, want %d", tt.table, tt.recordKey, got, err, tt.want)
		}
	}
}

func TestRecordSignals(t *testing.T) {
	ctx := context.Background()
	backend := newQCBackend(t, qcDDL)
	if err := backend.EnsureContractTables(ctx); err != nil {
		t.Fatal(err)
	}
	runID, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	good := db.Signal{Root: "a", Signal: db.SignalSuspect, Source: "invariant:x <= y", Detail: "{}"}

	if err := backend.RecordSignals(ctx, runID, []db.Signal{good, {Signal: "unknown"}}); err == nil {
		t.Error("a signal outside the contract was stored")
	}
	var stored int
	if err := backend.db.QueryRow("SELECT count(*) FROM input_signals").Scan(&stored); err != nil || stored != 0 {
		t.Errorf("%d signals after a failure (%v), want none", stored, err)
	}
	if err := backend.RecordSignals(ctx, runID, []db.Signal{good, {Root: "b", Signal: db.SignalSuspect}}); err != nil {
		t.Fatal(err)
	}
	var run int64
	var root, signal, source, detail, at string
	if err := backend.db.QueryRow("SELECT run_id, input_root, signal, source, detail, created_at FROM input_signals ORDER BY id").
		Scan(&run, &root, &signal, &source, &detail, &at); err != nil {
		t.Fatal(err)
	}
	if got := (db.Signal{Root: root, Signal: signal, Source: source, Detail: detail}); got != good || run != runID || len(at) != len("2026-01-02T15:04:05.000Z") {
		t.Errorf("stored %+v of run %d at %s", got, run, at)
	}
}

func TestEdgesAreTheCurrentOnesOfEveryRecord(t *testing.T) {
	ctx := context.Background()
	backend := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{})
	if edges, err := backend.Edges(ctx); edges != nil || err != nil {
		t.Errorf("Edges without result_inputs = %v, %v", edges, err)
	}
	if err := backend.EnsureContractTables(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	const s1, s2 = `[["sample","S1"]]`, `[["sample","S2"]]`
	whole := fileEdge(s2, "", "whole")
	other := fileEdge(s1, "reads", "z")
	other.Table = "other_qc"
	kept := []db.InputEdge{fileEdge(s1, "rate", "a"), fileEdge(s2, "reads", "a"), other}
	again := []db.InputEdge{fileEdge(s1, "reads", "b"), fileEdge(s1, "reads", "c")}
	tx, err := backend.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for run, edges := range [][]db.InputEdge{append([]db.InputEdge{fileEdge(s1, "reads", "a")}, kept...), again} {
		if err := tx.AppendInputs(ctx, edges, int64(run+1), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.db.Exec(`INSERT INTO result_inputs (run_id, result_table, record_key, input_root, input_kind, recorded_at) VALUES (2, 'rnaseq_qc', ?, 'whole', 'file', '')`, s2); err != nil {
		t.Fatal(err)
	}

	got, err := backend.Edges(ctx)

	if want := append(append(kept, again...), whole); err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Edges = %v, %v\nwant %v", got, err, want)
	}
}
