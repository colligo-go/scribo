package sqlite

import (
	"bytes"
	"context"
	"fmt"
	"os"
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

const usedRecord = `[["lane",null],["sample","S1"]]`

const usedDDL = `CREATE TABLE qc (sample TEXT, lane INTEGER, rate REAL, made DATETIME, note TEXT);
	CREATE UNIQUE INDEX by_key ON qc(sample COLLATE NOCASE, lane)`

func writeUsedRecord(t *testing.T, backend *Backend) []db.Column {
	t.Helper()
	ctx := context.Background()
	if err := backend.EnsureHistoryTable(ctx, "qc"); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "test"}); err != nil {
		t.Fatal(err)
	}
	tx, err := backend.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	key := db.Key{"sample": {Raw: "S1"}, "lane": {IsNull: true}}
	changes, err := tx.Upsert(ctx, "qc", key, db.Values{"rate": {Raw: "94.3"}, "made": {Raw: "2026-12-24"}}, db.ModeUpsert)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.AppendHistory(ctx, "qc", usedRecord, changes, 1, time.Now(), db.SourceScribo); err != nil {
		t.Fatal(err)
	}
	if id, err := tx.LastHistoryID(ctx, "qc", usedRecord); id != 2 || err != nil {
		t.Fatalf("the record was written up to history row %d, %v, want 2", id, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	columns, err := backend.Columns(ctx, "qc")
	if err != nil {
		t.Fatal(err)
	}
	return columns
}

func TestChangedSince(t *testing.T) {
	const olderRow = `INSERT INTO qc_history (run_id, record_key, field, old_is_null, new_value, new_is_null, source, changed_at)
		VALUES (1, '%s', 'rate', 0, '94.3', 0, 'scribo', '2000-01-01T00:00:00.000Z')`
	for _, tt := range []struct {
		name       string
		statements []string
		want       bool
	}{
		{"nothing", nil, false},
		{"written again with the same value, by an older clock", []string{fmt.Sprintf(olderRow, usedRecord)}, true},
		{"another record written", []string{fmt.Sprintf(olderRow, `[["lane",null],["sample","S2"]]`)}, false},
		{"the same number in another form", []string{"UPDATE qc SET rate = 94.30"}, false},
		{"another spelling of the key", []string{"UPDATE qc SET sample = 's1'"}, false},
		{"a field with no history", []string{"UPDATE qc SET note = 'x'"}, false},
		{"a date", []string{"UPDATE qc SET made = '2026-12-25'"}, true},
		{"a number erased", []string{"UPDATE qc SET rate = NULL"}, true},
		{"the key of the record edited", []string{"UPDATE qc SET lane = 2"}, true},
		{"two records with the key", []string{"INSERT INTO qc SELECT * FROM qc"}, true},
		{"a column dropped", []string{"ALTER TABLE qc DROP COLUMN rate"}, false},
		{"a key that no longer fits its column", []string{"DROP TABLE qc", "CREATE TABLE qc (sample INTEGER, lane INTEGER, rate REAL, made DATETIME)"}, true},
		{"the table dropped", []string{"DROP TABLE qc"}, true},
		{"an edit with the history gone", []string{"UPDATE qc SET rate = 1", "DROP TABLE qc_history"}, false},
		{"a record deleted with the history gone", []string{"DELETE FROM qc", "DROP TABLE qc_history"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			backend := newQCBackend(t, usedDDL)
			writeUsedRecord(t, backend)
			for _, statement := range tt.statements {
				if _, err := backend.db.Exec(statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}
			columns, err := backend.Columns(ctx, "qc")
			if err != nil {
				t.Fatal(err)
			}

			if changed, err := backend.ChangedSince(ctx, columns, "qc", usedRecord, 2); changed != tt.want || err != nil {
				t.Errorf("ChangedSince = %v, %v, want %v", changed, err, tt.want)
			}
		})
	}
}

func TestARecordThatCannotBeReadIsAnErrorAndNotAChange(t *testing.T) {
	ctx := context.Background()
	path := newDatabaseFile(t)
	backend := openBackend(t, path, localFS, db.OpenOptions{})
	if _, err := backend.db.Exec(usedDDL); err != nil {
		t.Fatal(err)
	}
	if err := backend.EnsureContractTables(ctx); err != nil {
		t.Fatal(err)
	}
	columns := writeUsedRecord(t, backend)
	_, err := backend.ChangedSince(ctx, columns, "qc", "not a record key", 0)
	requireCode(t, err, 5, "internal")

	var page, size int64
	if err := backend.db.QueryRow("SELECT rootpage, page_size FROM sqlite_schema, pragma_page_size WHERE name = 'qc'").Scan(&page, &size); err != nil {
		t.Fatal(err)
	}
	if err := backend.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteAt(bytes.Repeat([]byte{0xA5}, int(size)), (page-1)*size); err != nil {
		t.Fatal(err)
	}

	_, err = openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true}).ChangedSince(ctx, columns, "qc", usedRecord, 2)
	requireCode(t, err, 5, "io_error")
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

func TestLastIdentityIsTheLastWordOfOneToolOnOneContent(t *testing.T) {
	ctx := context.Background()
	backend := newQCBackend(t, qcDDL)
	if err := backend.EnsureContractTables(ctx); err != nil {
		t.Fatal(err)
	}
	runID, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	word := func(root, signal, source, detail string) db.Signal {
		return db.Signal{Root: root, Signal: signal, Source: source, Detail: detail}
	}
	first := []db.Signal{
		word("a", db.SignalIdentityMismatch, "somalier", "first"), word("a", db.SignalIdentityConfirmed, "somalier", "second"),
		word("a", db.SignalSuspect, "somalier", "not of identity"), word("a", db.SignalIdentityMismatch, "ngscheckmate", "of another tool"),
		word("b", db.SignalIdentityMismatch, "somalier", "of another content"), word("c", db.SignalSuspect, "somalier", "not of identity"),
	}
	at := time.Date(2026, 1, 2, 15, 4, 5, 6_000_000, time.UTC)
	written := func(signals []db.Signal, end func(db.Tx) error) {
		t.Helper()
		tx, err := backend.BeginTx(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := tx.AppendSignals(ctx, signals, runID, at); err != nil {
			t.Fatal(err)
		}
		if err := end(tx); err != nil {
			t.Fatal(err)
		}
	}
	written(first, db.Tx.Commit)
	written([]db.Signal{word("a", db.SignalIdentityMismatch, "somalier", "rolled back")}, db.Tx.Rollback)

	tx, err := backend.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, want := range []db.Signal{first[1], first[3], first[4]} {
		if got, found, err := tx.LastIdentity(ctx, want.Root, want.Source); err != nil || !found || got != want {
			t.Errorf("LastIdentity(%s, %s) = %+v, %v, %v, want %+v", want.Root, want.Source, got, found, err, want)
		}
	}
	for _, none := range [][2]string{{"c", "somalier"}, {"b", "ngscheckmate"}, {"a", "a tool"}} {
		if got, found, err := tx.LastIdentity(ctx, none[0], none[1]); err != nil || found || got != (db.Signal{}) {
			t.Errorf("LastIdentity(%s) = %+v, %v, %v, want none", none, got, found, err)
		}
	}
	if err := tx.AppendSignals(ctx, []db.Signal{{Signal: "unknown"}}, runID, at); err == nil {
		t.Error("a signal outside the contract was stored")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := backend.db.QueryRow("SELECT count(*) FROM input_signals WHERE run_id = ? AND created_at = '2026-01-02T15:04:05.006Z'", runID).Scan(&stored); err != nil || stored != len(first) {
		t.Errorf("%d signals of the run at the moment given, %v, want %d", stored, err, len(first))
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
