package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/colligo-go/scribo/internal/db"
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

func (b *Backend) LastHistoryID(ctx context.Context, table, recordKey string) (int64, error) {
	if err := b.guard(); err != nil {
		return 0, err
	}
	return lastHistoryID(ctx, b.read, table, recordKey)
}

func (t *Tx) LastHistoryID(ctx context.Context, table, recordKey string) (int64, error) {
	return lastHistoryID(ctx, t.tx, table, recordKey)
}

func lastHistoryID(ctx context.Context, q querier, table, recordKey string) (int64, error) {
	exists, err := tableExistsInAnyCase(ctx, q, historyTableName(table))
	if err != nil || !exists {
		return 0, translate(err)
	}
	var id int64
	err = q.QueryRowContext(ctx,
		fmt.Sprintf("SELECT ifnull(max(id), 0) FROM %s WHERE record_key = ?", quoteIdent(historyTableName(table))), recordKey).Scan(&id)
	return id, translate(err)
}

func (b *Backend) RecordSignals(ctx context.Context, runID int64, signals []db.Signal) error {
	if err := b.guard(); err != nil {
		return err
	}
	return translate(b.inTx(ctx, func(tx *sql.Tx) error {
		for _, signal := range signals {
			_, err := tx.ExecContext(ctx,
				"INSERT INTO input_signals (run_id, input_root, signal, source, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)",
				runID, signal.Root, signal.Signal, signal.Source, signal.Detail, now())
			if err != nil {
				return err
			}
		}
		return nil
	}))
}
