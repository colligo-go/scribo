package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/colligo-go/scribo/internal/db"
)

func (b *Backend) HistoryOf(ctx context.Context, table, recordKey, field string) ([]db.HistoryRow, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	rows, err := b.historyOf(ctx, table, recordKey, field)
	return rows, translate(err)
}

func (b *Backend) historyOf(ctx context.Context, table, recordKey, field string) ([]db.HistoryRow, error) {
	exists, err := tableExistsInAnyCase(ctx, b.read, historyTableName(table))
	if err != nil || !exists {
		return nil, err
	}

	where := "WHERE record_key = ?"
	args := []any{recordKey}
	if field != "" {
		where += " AND field = ?"
		args = append(args, field)
	}
	return b.selectHistory(ctx, table, where+" ORDER BY changed_at, id", args...)
}

func (b *Backend) HistoryAt(ctx context.Context, table string, id int64) ([]db.HistoryRow, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	exists, err := tableExistsInAnyCase(ctx, b.read, historyTableName(table))
	if err != nil || !exists {
		return nil, err
	}
	last := fmt.Sprintf("WHERE id IN (SELECT max(id) FROM %s WHERE id <= ? GROUP BY record_key, field) ORDER BY record_key, field",
		quoteIdent(historyTableName(table)))
	rows, err := b.selectHistory(ctx, table, last, id)
	return rows, translate(err)
}

func (b *Backend) selectHistory(ctx context.Context, table, where string, args ...any) ([]db.HistoryRow, error) {
	rows, err := b.read.QueryContext(ctx, fmt.Sprintf(
		"SELECT id, run_id, record_key, field, old_value, old_is_null, new_value, new_is_null, source, changed_at FROM %s %s",
		quoteIdent(historyTableName(table)), where), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var history []db.HistoryRow
	for rows.Next() {
		var row db.HistoryRow
		var oldValue, newValue sql.NullString
		var oldIsNull, newIsNull int
		if err := rows.Scan(&row.ID, &row.RunID, &row.RecordKey, &row.Field, &oldValue, &oldIsNull, &newValue, &newIsNull, &row.Source, &row.ChangedAt); err != nil {
			return nil, err
		}
		row.Old = db.Value{Raw: oldValue.String, IsNull: oldIsNull == 1}
		row.New = db.Value{Raw: newValue.String, IsNull: newIsNull == 1}
		history = append(history, row)
	}
	return history, rows.Err()
}

func (b *Backend) RecordExists(ctx context.Context, table string, key db.Key) (bool, error) {
	if err := b.guard(); err != nil {
		return false, err
	}
	columns, err := readColumns(ctx, b.read, table)
	if err != nil {
		return false, translate(err)
	}
	where, args, err := keyPredicate(table, columnIndex(columns), key)
	if err != nil {
		return false, err
	}
	var found int
	err = b.read.QueryRowContext(ctx,
		fmt.Sprintf("SELECT 1 FROM %s WHERE %s LIMIT 1", quoteIdent(table), where), args...).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, translate(err)
	}
	return true, nil
}

func (b *Backend) Runs(ctx context.Context, ids []int64) (map[int64]db.RunInfo, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	wanted, err := json.Marshal(ids)
	if err != nil {
		return nil, translate(err)
	}
	runs := map[int64]db.RunInfo{}
	rows, err := b.read.QueryContext(ctx, `SELECT id, tool_version, ifnull(step, ''), exit_code, argv_shape FROM tool_runs
		WHERE tool = 'scribo' AND id IN (SELECT value FROM json_each(?))`, string(wanted))
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var info db.RunInfo
		var shape string
		if err := rows.Scan(&id, &info.ToolVersion, &info.Step, &info.ExitCode, &shape); err != nil {
			return nil, translate(err)
		}
		info.Declares = declaredIn(shape)
		runs[id] = info
	}
	return runs, translate(rows.Err())
}

func (b *Backend) LastRowOfRun(ctx context.Context, table string, runID int64) (int64, bool, error) {
	if err := b.guard(); err != nil {
		return 0, false, err
	}
	exists, err := tableExistsInAnyCase(ctx, b.read, historyTableName(table))
	if err != nil || !exists {
		return 0, false, err
	}
	var id sql.NullInt64
	lastWhere := func(run string) error {
		return b.read.QueryRowContext(ctx,
			fmt.Sprintf("SELECT max(id) FROM %s WHERE run_id %s ?", quoteIdent(historyTableName(table)), run), runID).Scan(&id)
	}
	if err := lastWhere("="); err != nil || id.Valid {
		return id.Int64, id.Valid, translate(err)
	}
	err = lastWhere("<")
	return id.Int64, false, translate(err)
}
