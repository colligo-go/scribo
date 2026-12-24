package sqlite

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/history"
)

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (b *Backend) Columns(ctx context.Context, table string) ([]db.Column, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	columns, err := readColumns(ctx, b.read, table)
	return columns, translate(err)
}

func readColumns(ctx context.Context, q querier, table string) ([]db.Column, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT name, type, "notnull" FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var columns []db.Column
	for rows.Next() {
		var column db.Column
		var notNull int
		if err := rows.Scan(&column.Name, &column.DeclaredType, &notNull); err != nil {
			return nil, err
		}
		column.Affinity = db.AffinityOf(column.DeclaredType)
		column.Nullable = notNull == 0
		column.Declared = column.DeclaredType != ""
		columns = append(columns, column)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	_, collations, err := readKeyIndexes(ctx, q, table)
	if err != nil {
		return nil, err
	}
	for i := range columns {
		columns[i].Collation = collations[columns[i].Name]
	}
	return columns, nil
}

type tableColumn struct {
	name         string
	declaredType string
	pk           int
}

type indexColumn struct {
	name      string
	collation string
}

func (b *Backend) UniqueKeys(ctx context.Context, table string) ([][]string, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	keys, err := readUniqueKeys(ctx, b.read, table)
	return keys, translate(err)
}

func readUniqueKeys(ctx context.Context, q querier, table string) ([][]string, error) {
	columns, err := readTableColumns(ctx, q, table)
	if err != nil {
		return nil, err
	}
	keys, _, err := readKeyIndexes(ctx, q, table)
	if err != nil {
		return nil, err
	}
	if alias := rowidAlias(columns); alias != "" {
		keys = append(keys, []string{alias})
	}
	return sortedUnique(keys), nil
}

func (b *Backend) KeyInUse(ctx context.Context, table string) ([]string, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	key, err := keyInUse(ctx, b.read, table)
	return key, translate(err)
}

func (t *Tx) KeyInUse(ctx context.Context, table string) ([]string, error) {
	key, err := keyInUse(ctx, t.tx, table)
	return key, translate(err)
}

func keyInUse(ctx context.Context, q querier, table string) ([]string, error) {
	keys, err := readUniqueKeys(ctx, q, table)
	if err != nil || len(keys) < 2 {
		return nil, err
	}
	historyTable := historyTableName(table)
	inHistory := "SELECT record_key FROM " + quoteIdent(historyTable) + " ORDER BY id"
	used, err := firstKeyOf(ctx, q, keys, historyTable, inHistory+" LIMIT 1")
	if err == nil && used == nil {
		used, err = firstKeyOf(ctx, q, keys, historyTable, inHistory+" DESC")
	}
	if err == nil && used == nil {
		used, err = firstKeyOf(ctx, q, keys, "result_inputs", `SELECT record_key FROM result_inputs WHERE result_table = ?1
			UNION ALL
			SELECT json_extract(input_root, '$[1]') FROM result_inputs
			WHERE input_root BETWEEN '[' || json_quote(?1) || ',[' AND '[' || json_quote(?1) || ',]'`, table)
	}
	return used, err
}

func firstKeyOf(ctx context.Context, q querier, keys [][]string, table, recordKeys string, args ...any) ([]string, error) {
	exists, err := tableExistsInAnyCase(ctx, q, table)
	if err != nil || !exists {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, recordKeys, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var recordKey string
		if err := rows.Scan(&recordKey); err != nil {
			return nil, err
		}
		key, _ := history.ParseRecordKey(recordKey)
		names := sortedKeyNames(key)
		if slices.ContainsFunc(keys, func(unique []string) bool { return slices.Equal(unique, names) }) {
			return names, nil
		}
	}
	return nil, rows.Err()
}

func readTableColumns(ctx context.Context, q querier, table string) ([]tableColumn, error) {
	rows, err := q.QueryContext(ctx, `SELECT name, type, pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var columns []tableColumn
	for rows.Next() {
		var column tableColumn
		if err := rows.Scan(&column.name, &column.declaredType, &column.pk); err != nil {
			return nil, err
		}
		columns = append(columns, column)
	}
	return columns, rows.Err()
}

func readKeyIndexes(ctx context.Context, q querier, table string) ([][]string, map[string]string, error) {
	indexes, err := readUniqueIndexes(ctx, q, table)
	if err != nil {
		return nil, nil, err
	}
	var keys [][]string
	collations := map[string]string{}
	for _, index := range indexes {
		if slices.ContainsFunc(index, func(column indexColumn) bool {
			known, ok := collations[column.name]
			return ok && known != column.collation
		}) {
			continue
		}
		key := make([]string, len(index))
		for i, column := range index {
			key[i] = column.name
			collations[column.name] = column.collation
		}
		keys = append(keys, key)
	}
	return keys, collations, nil
}

func readUniqueIndexes(ctx context.Context, q querier, table string) ([][]indexColumn, error) {
	rows, err := q.QueryContext(ctx, `SELECT i.seq, x.name, upper(x.coll)
		FROM pragma_index_list(?) AS i, pragma_index_xinfo(i.name) AS x
		WHERE i."unique" = 1 AND i.partial = 0 AND x."key" = 1
		  AND NOT EXISTS (SELECT 1 FROM pragma_index_xinfo(i.name) WHERE "key" = 1 AND cid < 0)
		ORDER BY i.seq DESC, x.seqno`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var indexes [][]indexColumn
	current := -1
	for rows.Next() {
		var seq int
		var column indexColumn
		if err := rows.Scan(&seq, &column.name, &column.collation); err != nil {
			return nil, err
		}
		if seq != current {
			indexes = append(indexes, nil)
			current = seq
		}
		last := len(indexes) - 1
		indexes[last] = append(indexes[last], column)
	}
	return indexes, rows.Err()
}

func rowidAlias(columns []tableColumn) string {
	alias := ""
	for _, column := range columns {
		if column.pk == 0 {
			continue
		}
		if alias != "" || column.pk != 1 {
			return ""
		}
		alias = column.name
		if !strings.EqualFold(column.declaredType, "INTEGER") {
			return ""
		}
	}
	return alias
}

func sortedUnique(keys [][]string) [][]string {
	seen := make(map[string]bool, len(keys))
	var unique [][]string
	for _, key := range keys {
		sort.Strings(key)
		id := strings.Join(key, "\x00")
		if seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, key)
	}
	slices.SortFunc(unique, slices.Compare[[]string])
	return unique
}
