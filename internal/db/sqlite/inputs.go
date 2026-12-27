package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
)

func (t *Tx) CurrentInputs(ctx context.Context, table, recordKey string) (map[string][]db.Input, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT field, input_kind, input_root FROM (
		SELECT id, run_id, field, input_kind, input_root,
		       first_value(run_id) OVER (PARTITION BY field ORDER BY id DESC) AS last_run
		FROM result_inputs WHERE result_table = ? AND record_key = ? AND field IS NOT NULL
	) WHERE run_id = last_run ORDER BY id`, table, recordKey)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	current := map[string][]db.Input{}
	for rows.Next() {
		var field string
		var input db.Input
		if err := rows.Scan(&field, &input.Kind, &input.Root); err != nil {
			return nil, translate(err)
		}
		current[field] = append(current[field], input)
	}
	return current, translate(rows.Err())
}

func (t *Tx) AppendInputs(ctx context.Context, edges []db.InputEdge, runID int64, at time.Time) error {
	for _, edge := range edges {
		_, err := t.tx.ExecContext(ctx,
			`INSERT INTO result_inputs (run_id, result_table, record_key, field, input_root, input_kind, recorded_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			runID, edge.Table, edge.RecordKey, edge.Field, edge.Input.Root, edge.Input.Kind, timestamp(at))
		if err != nil {
			return translate(err)
		}
	}
	return nil
}

func (b *Backend) Edges(ctx context.Context) ([]db.InputEdge, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	exists, err := tableExistsInAnyCase(ctx, b.read, "result_inputs")
	if err != nil || !exists {
		return nil, err
	}
	rows, err := b.read.QueryContext(ctx, `SELECT result_table, record_key, ifnull(field, ''), input_kind, input_root FROM (
		SELECT *, first_value(run_id) OVER (PARTITION BY result_table, record_key, field ORDER BY id DESC) AS last_run
		FROM result_inputs
	) WHERE run_id = last_run ORDER BY id`)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var edges []db.InputEdge
	for rows.Next() {
		var edge db.InputEdge
		if err := rows.Scan(&edge.Table, &edge.RecordKey, &edge.Field, &edge.Input.Kind, &edge.Input.Root); err != nil {
			return nil, translate(err)
		}
		edges = append(edges, edge)
	}
	return edges, translate(rows.Err())
}

func (b *Backend) EdgeHistory(ctx context.Context, table string, recordKeys []string) ([]db.RecordedEdge, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	for _, name := range []string{"result_inputs", historyTableName(table)} {
		exists, err := tableExistsInAnyCase(ctx, b.read, name)
		if err != nil || !exists {
			return nil, err
		}
	}
	wanted, err := json.Marshal(recordKeys)
	if err != nil {
		return nil, translate(err)
	}
	rows, err := b.read.QueryContext(ctx, fmt.Sprintf(`SELECT result_table, record_key, field, input_kind, input_root, run_id, recorded_at, ifnull(last_row, 0)
		FROM result_inputs LEFT JOIN (SELECT run_id, max(id) AS last_row FROM %s GROUP BY run_id) USING (run_id)
		WHERE result_table = ? AND field IS NOT NULL AND record_key IN (SELECT value FROM json_each(?))
		ORDER BY id`, quoteIdent(historyTableName(table))), table, string(wanted))
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var edges []db.RecordedEdge
	for rows.Next() {
		var edge db.RecordedEdge
		if err := rows.Scan(&edge.Table, &edge.RecordKey, &edge.Field, &edge.Input.Kind, &edge.Input.Root,
			&edge.RunID, &edge.RecordedAt, &edge.LastRow); err != nil {
			return nil, translate(err)
		}
		edges = append(edges, edge)
	}
	return edges, translate(rows.Err())
}

func (t *Tx) LastHistoryID(ctx context.Context, table, recordKey string) (int64, error) {
	exists, err := tableExistsInAnyCase(ctx, t.tx, historyTableName(table))
	if err != nil || !exists {
		return 0, translate(err)
	}
	var id int64
	err = t.tx.QueryRowContext(ctx,
		fmt.Sprintf("SELECT ifnull(max(id), 0) FROM %s WHERE record_key = ?", quoteIdent(historyTableName(table))), recordKey).Scan(&id)
	return id, translate(err)
}

func (b *Backend) ChangedSince(ctx context.Context, columns []db.Column, table, recordKey string, historyID int64) (bool, error) {
	if err := b.guard(); err != nil {
		return false, err
	}
	projected, lastID, err := projectedRow(ctx, b.read, table, recordKey)
	if err != nil {
		return false, translate(err)
	}
	if lastID > historyID {
		return true, nil
	}
	var fields []string
	for _, column := range columns {
		if _, kept := projected[column.Name]; kept {
			fields = append(fields, column.Name)
		}
	}
	key, _ := history.ParseRecordKey(recordKey)
	current, found, err := selectRow(ctx, b.read, columns, table, key, fields)
	var lost *exitcode.Error
	if errors.As(err, &lost) && lost.Status != exitcode.System {
		return true, nil
	}
	if err != nil {
		return false, translate(err)
	}
	return !found || slices.ContainsFunc(fields, func(field string) bool { return !current[field].Equal(projected[field]) }), nil
}

func (b *Backend) RecordSignals(ctx context.Context, runID int64, signals []db.Signal) error {
	if err := b.guard(); err != nil {
		return err
	}
	return translate(b.inTx(ctx, func(tx *sql.Tx) error {
		return insertSignals(ctx, tx, signals, runID, now())
	}))
}

func (t *Tx) AppendSignals(ctx context.Context, signals []db.Signal, runID int64, at time.Time) error {
	return translate(insertSignals(ctx, t.tx, signals, runID, timestamp(at)))
}

func insertSignals(ctx context.Context, tx *sql.Tx, signals []db.Signal, runID int64, at string) error {
	for _, signal := range signals {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO input_signals (run_id, input_root, signal, source, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)",
			runID, signal.Root, signal.Signal, signal.Source, signal.Detail, at)
		if err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) LastIdentity(ctx context.Context, root, source string) (db.Signal, bool, error) {
	last := db.Signal{Root: root, Source: source}
	err := t.tx.QueryRowContext(ctx, `SELECT signal, detail FROM input_signals
		WHERE input_root = ? AND source = ? AND signal <> 'suspect' ORDER BY id DESC LIMIT 1`, root, source).Scan(&last.Signal, &last.Detail)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Signal{}, false, nil
	}
	return last, err == nil, translate(err)
}
