package dbtest

import (
	"context"
	"errors"
	"time"

	"github.com/colligo-go/scribo/internal/db"
)

var ErrInjected = errors.New("injected failure")

type Failing struct {
	db.Backend
	FailAt    int
	FailNamed string
	Calls     int
	Failed    string
}

func (f *Failing) fail(name string) error {
	f.Calls++
	if f.Calls == f.FailAt {
		f.Failed = name
		return ErrInjected
	}
	if name == f.FailNamed {
		return ErrInjected
	}
	return nil
}

func (f *Failing) Reached() bool {
	return f.Calls >= f.FailAt
}

func (f *Failing) Open(ctx context.Context, path string, opts db.OpenOptions) error {
	if err := f.fail("Open"); err != nil {
		return err
	}
	return f.Backend.Open(ctx, path, opts)
}

func (f *Failing) TableExists(ctx context.Context, table string) (bool, error) {
	if err := f.fail("TableExists"); err != nil {
		return false, err
	}
	return f.Backend.TableExists(ctx, table)
}

func (f *Failing) Columns(ctx context.Context, table string) ([]db.Column, error) {
	if err := f.fail("Columns"); err != nil {
		return nil, err
	}
	return f.Backend.Columns(ctx, table)
}

func (f *Failing) UniqueKeys(ctx context.Context, table string) ([][]string, error) {
	if err := f.fail("UniqueKeys"); err != nil {
		return nil, err
	}
	return f.Backend.UniqueKeys(ctx, table)
}

func (f *Failing) KeyInUse(ctx context.Context, table string) ([]string, error) {
	if err := f.fail("Backend.KeyInUse"); err != nil {
		return nil, err
	}
	return f.Backend.KeyInUse(ctx, table)
}

func (f *Failing) EnsureContractTables(ctx context.Context) error {
	if err := f.fail("EnsureContractTables"); err != nil {
		return err
	}
	return f.Backend.EnsureContractTables(ctx)
}

func (f *Failing) EnsureHistoryTable(ctx context.Context, table string) error {
	if err := f.fail("EnsureHistoryTable"); err != nil {
		return err
	}
	return f.Backend.EnsureHistoryTable(ctx, table)
}

func (f *Failing) SelectRows(ctx context.Context, table string, where []db.Predicate, fields []string, limit int) (db.Rows, error) {
	if err := f.fail("SelectRows"); err != nil {
		return db.Rows{}, err
	}
	return f.Backend.SelectRows(ctx, table, where, fields, limit)
}

func (f *Failing) ResolveSample(ctx context.Context, ref string) (string, error) {
	if err := f.fail("ResolveSample"); err != nil {
		return "", err
	}
	return f.Backend.ResolveSample(ctx, ref)
}

func (f *Failing) FileAt(ctx context.Context, path string) (db.File, bool, error) {
	if err := f.fail("FileAt"); err != nil {
		return db.File{}, false, err
	}
	return f.Backend.FileAt(ctx, path)
}

func (f *Failing) FastqsOf(ctx context.Context, accession string) ([]db.Fastq, error) {
	if err := f.fail("FastqsOf"); err != nil {
		return nil, err
	}
	return f.Backend.FastqsOf(ctx, accession)
}

func (f *Failing) FastqReads(ctx context.Context, roots []string) (map[string]db.Reads, error) {
	if err := f.fail("FastqReads"); err != nil {
		return nil, err
	}
	return f.Backend.FastqReads(ctx, roots)
}

func (f *Failing) IsPublic(ctx context.Context) (bool, error) {
	if err := f.fail("IsPublic"); err != nil {
		return false, err
	}
	return f.Backend.IsPublic(ctx)
}

func (f *Failing) InvalidatedFiles(ctx context.Context) ([]db.InvalidFile, error) {
	if err := f.fail("InvalidatedFiles"); err != nil {
		return nil, err
	}
	return f.Backend.InvalidatedFiles(ctx)
}

func (f *Failing) Edges(ctx context.Context) ([]db.InputEdge, error) {
	if err := f.fail("Edges"); err != nil {
		return nil, err
	}
	return f.Backend.Edges(ctx)
}

func (f *Failing) EdgeHistory(ctx context.Context, table string, recordKeys []string) ([]db.RecordedEdge, error) {
	if err := f.fail("EdgeHistory"); err != nil {
		return nil, err
	}
	return f.Backend.EdgeHistory(ctx, table, recordKeys)
}

func (f *Failing) ChangedSince(ctx context.Context, columns []db.Column, table, recordKey string, historyID int64) (bool, error) {
	if err := f.fail("ChangedSince"); err != nil {
		return false, err
	}
	return f.Backend.ChangedSince(ctx, columns, table, recordKey, historyID)
}

func (f *Failing) RecordSignals(ctx context.Context, runID int64, signals []db.Signal) error {
	if err := f.fail("RecordSignals"); err != nil {
		return err
	}
	return f.Backend.RecordSignals(ctx, runID, signals)
}

func (f *Failing) HistoryOf(ctx context.Context, table, recordKey, field string) ([]db.HistoryRow, error) {
	if err := f.fail("HistoryOf"); err != nil {
		return nil, err
	}
	return f.Backend.HistoryOf(ctx, table, recordKey, field)
}

func (f *Failing) HistoryAt(ctx context.Context, table string, id int64) ([]db.HistoryRow, error) {
	if err := f.fail("HistoryAt"); err != nil {
		return nil, err
	}
	return f.Backend.HistoryAt(ctx, table, id)
}

func (f *Failing) RecordExists(ctx context.Context, table string, key db.Key) (bool, error) {
	if err := f.fail("RecordExists"); err != nil {
		return false, err
	}
	return f.Backend.RecordExists(ctx, table, key)
}

func (f *Failing) Runs(ctx context.Context, ids []int64) (map[int64]db.RunInfo, error) {
	if err := f.fail("Runs"); err != nil {
		return nil, err
	}
	return f.Backend.Runs(ctx, ids)
}

func (f *Failing) LastRowOfRun(ctx context.Context, table string, runID int64) (int64, bool, error) {
	if err := f.fail("LastRowOfRun"); err != nil {
		return 0, false, err
	}
	return f.Backend.LastRowOfRun(ctx, table, runID)
}

func (f *Failing) BeginRun(ctx context.Context, meta db.RunMeta) (int64, error) {
	if err := f.fail("BeginRun"); err != nil {
		return 0, err
	}
	return f.Backend.BeginRun(ctx, meta)
}

func (f *Failing) EndRun(ctx context.Context, runID int64, exitCode int) error {
	if err := f.fail("EndRun"); err != nil {
		return err
	}
	return f.Backend.EndRun(ctx, runID, exitCode)
}

func (f *Failing) BeginTx(ctx context.Context) (db.Tx, error) {
	if err := f.fail("BeginTx"); err != nil {
		return nil, err
	}
	tx, err := f.Backend.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	return &failingTx{Tx: tx, backend: f}, nil
}

type failingTx struct {
	db.Tx
	backend *Failing
}

func (t *failingTx) SelectRow(ctx context.Context, table string, key db.Key, fields []string) (db.Row, bool, error) {
	if err := t.backend.fail("SelectRow"); err != nil {
		return nil, false, err
	}
	return t.Tx.SelectRow(ctx, table, key, fields)
}

func (t *failingTx) ProjectedRow(ctx context.Context, table, recordKey string) (db.Row, error) {
	if err := t.backend.fail("ProjectedRow"); err != nil {
		return nil, err
	}
	return t.Tx.ProjectedRow(ctx, table, recordKey)
}

func (t *failingTx) Upsert(ctx context.Context, table string, key db.Key, values db.Values, mode db.WriteMode) ([]db.FieldChange, error) {
	if err := t.backend.fail("Upsert"); err != nil {
		return nil, err
	}
	return t.Tx.Upsert(ctx, table, key, values, mode)
}

func (t *failingTx) AppendHistory(ctx context.Context, table, recordKey string, changes []db.FieldChange, runID int64, at time.Time, source db.HistorySource) error {
	if err := t.backend.fail("AppendHistory"); err != nil {
		return err
	}
	return t.Tx.AppendHistory(ctx, table, recordKey, changes, runID, at, source)
}

func (t *failingTx) CurrentInputs(ctx context.Context, table, recordKey string) (map[string][]db.Input, error) {
	if err := t.backend.fail("CurrentInputs"); err != nil {
		return nil, err
	}
	return t.Tx.CurrentInputs(ctx, table, recordKey)
}

func (t *failingTx) AppendInputs(ctx context.Context, edges []db.InputEdge, runID int64, at time.Time) error {
	if err := t.backend.fail("AppendInputs"); err != nil {
		return err
	}
	return t.Tx.AppendInputs(ctx, edges, runID, at)
}

func (t *failingTx) LastIdentity(ctx context.Context, root, source string) (db.Signal, bool, error) {
	if err := t.backend.fail("LastIdentity"); err != nil {
		return db.Signal{}, false, err
	}
	return t.Tx.LastIdentity(ctx, root, source)
}

func (t *failingTx) AppendSignals(ctx context.Context, signals []db.Signal, runID int64, at time.Time) error {
	if err := t.backend.fail("AppendSignals"); err != nil {
		return err
	}
	return t.Tx.AppendSignals(ctx, signals, runID, at)
}

func (t *failingTx) LastHistoryID(ctx context.Context, table, recordKey string) (int64, error) {
	if err := t.backend.fail("LastHistoryID"); err != nil {
		return 0, err
	}
	return t.Tx.LastHistoryID(ctx, table, recordKey)
}

func (t *failingTx) KeyInUse(ctx context.Context, table string) ([]string, error) {
	if err := t.backend.fail("KeyInUse"); err != nil {
		return nil, err
	}
	return t.Tx.KeyInUse(ctx, table)
}

func (t *failingTx) Commit() error {
	if err := t.backend.fail("Commit"); err != nil {
		return err
	}
	return t.Tx.Commit()
}

func (t *failingTx) Rollback() error {
	err := t.Tx.Rollback()
	if failure := t.backend.fail("Rollback"); failure != nil {
		return failure
	}
	return err
}
