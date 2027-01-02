package reader

import (
	"context"
	"slices"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/validate"
)

type QueryRequest struct {
	DB        string
	Table     string
	Fields    []string
	Filters   validate.Filters
	Limit     int
	Staleness bool
	Open      db.OpenOptions
}

type QueryResult struct {
	Columns []string
	Rows    [][]db.Value
}

func Query(ctx context.Context, backend db.Backend, req QueryRequest, warn func(exitcode.Warning)) (QueryResult, error) {
	result, err := query(ctx, backend, req, warn)
	return result, finish(ctx, backend, err)
}

func open(ctx context.Context, backend db.Backend, path string, options db.OpenOptions, warn func(exitcode.Warning)) error {
	options.ReadOnly = true
	if err := backend.Open(ctx, path, options); err != nil {
		return err
	}
	for _, warning := range backend.Warnings() {
		warn(warning)
	}
	return nil
}

func finish(ctx context.Context, backend db.Backend, err error) error {
	if closeErr := backend.Close(); closeErr != nil {
		err = closeErr
	}
	return exitcode.Interrupted(ctx, err)
}

func query(ctx context.Context, backend db.Backend, req QueryRequest, warn func(exitcode.Warning)) (QueryResult, error) {
	filterFields, err := req.Filters.Fields()
	if err != nil {
		return QueryResult{}, err
	}
	if err := open(ctx, backend, req.DB, req.Open, warn); err != nil {
		return QueryResult{}, err
	}

	byName, err := validate.Columns(ctx, backend, req.Table, append(append([]string(nil), req.Fields...), filterFields...))
	if err != nil {
		return QueryResult{}, err
	}
	predicates, err := validate.Predicates(byName, req.Filters)
	if err != nil {
		return QueryResult{}, err
	}

	fields := req.Fields
	if len(fields) == 0 {
		columns, err := backend.Columns(ctx, req.Table)
		if err != nil {
			return QueryResult{}, err
		}
		for _, column := range columns {
			fields = append(fields, column.Name)
		}
	}

	if req.Staleness {
		return queryWithStaleness(ctx, backend, req, predicates, fields)
	}
	rows, err := backend.SelectRows(ctx, req.Table, predicates, fields, req.Limit)
	if err != nil {
		return QueryResult{}, err
	}
	return resultOf(fields, rows), nil
}

func resultOf(fields []string, rows db.Rows) QueryResult {
	result := QueryResult{Columns: fields, Rows: make([][]db.Value, len(rows))}
	for i, row := range rows {
		cells := make([]db.Value, len(fields))
		for j, field := range fields {
			cells[j] = row[field]
		}
		result.Rows[i] = cells
	}
	return result
}

const staleColumn = "_stale"

func queryWithStaleness(ctx context.Context, backend db.Backend, req QueryRequest, predicates []db.Predicate, fields []string) (QueryResult, error) {
	if slices.Contains(fields, staleColumn) {
		return QueryResult{}, exitcode.New(exitcode.Usage, exitcode.CodeUsage,
			exitcode.Say("%s has a column named %s, the name --with-staleness gives to its own", exitcode.Public(req.Table), exitcode.Public(staleColumn)),
			"leave it out with --fields")
	}
	graph, err := provenance.LoadGraph(ctx, backend)
	if err != nil {
		return QueryResult{}, err
	}
	keys, err := readKeys(ctx, backend, req.Table)
	if err != nil {
		return QueryResult{}, err
	}
	rows, err := backend.SelectRows(ctx, req.Table, predicates, keys.fields(fields), req.Limit)
	if err != nil {
		return QueryResult{}, err
	}
	for _, row := range rows {
		row[staleColumn] = stalenessOf(graph, keys.recordsOf(row))
	}
	return resultOf(append(fields[:len(fields):len(fields)], staleColumn), rows), nil
}

func stalenessOf(graph *provenance.Graph, records []provenance.Record) db.Value {
	switch {
	case slices.ContainsFunc(records, graph.IsStale):
		return db.Value{Raw: "1"}
	case slices.ContainsFunc(records, graph.HasInputs):
		return db.Value{Raw: "0"}
	}
	return db.Value{IsNull: true}
}
