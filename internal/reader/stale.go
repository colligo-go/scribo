package reader

import (
	"context"
	"fmt"
	"slices"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/samplesheet"
	"github.com/colligo-go/scribo/internal/validate"
)

type StaleRequest struct {
	DB          string
	Table       string
	Samplesheet bool
	BusyTimeout int
}

type StaleRecord struct {
	provenance.Record
	Findings []provenance.Finding
}

type StaleResult struct {
	Records []StaleRecord
	Lines   []samplesheet.Line
}

func Stale(ctx context.Context, backend db.Backend, req StaleRequest, warn func(exitcode.Warning)) (StaleResult, error) {
	result, err := stale(ctx, backend, req, warn)
	return result, finish(ctx, backend, err)
}

func stale(ctx context.Context, backend db.Backend, req StaleRequest, warn func(exitcode.Warning)) (StaleResult, error) {
	if err := backend.Open(ctx, req.DB, db.OpenOptions{BusyTimeout: req.BusyTimeout, ReadOnly: true}); err != nil {
		return StaleResult{}, err
	}
	for _, warning := range backend.Warnings() {
		warn(warning)
	}
	if req.Table != "" {
		if _, err := validate.Columns(ctx, backend, req.Table, nil); err != nil {
			return StaleResult{}, err
		}
	}
	graph, err := provenance.LoadGraph(ctx, backend)
	if err != nil {
		return StaleResult{}, err
	}

	var result StaleResult
	var records []provenance.Record
	for _, table := range graph.StaleTables() {
		if req.Table != "" && table != req.Table {
			continue
		}
		present, err := recordsOf(ctx, backend, table)
		if err != nil {
			return StaleResult{}, err
		}
		for _, record := range present {
			if graph.IsStale(record) {
				records = append(records, record)
				result.Records = append(result.Records, StaleRecord{Record: record, Findings: graph.Findings(record)})
			}
		}
	}
	if req.Samplesheet {
		result.Lines, err = linesOf(ctx, backend, graph, records, warn)
	}
	return result, err
}

func recordsOf(ctx context.Context, backend db.Backend, table string) ([]provenance.Record, error) {
	exists, err := backend.TableExists(ctx, table)
	if err != nil || !exists {
		return nil, err
	}
	keys, err := readKeys(ctx, backend, table)
	if err != nil {
		return nil, err
	}
	rows, err := backend.SelectRows(ctx, table, nil, keys.fields(nil), 0)
	if err != nil {
		return nil, err
	}
	var records []provenance.Record
	for _, row := range rows {
		records = append(records, keys.recordsOf(row)...)
	}
	return records, nil
}

type tableKeys struct {
	table   string
	columns map[string]db.Column
	unique  [][]string
}

func readKeys(ctx context.Context, backend db.Backend, table string) (tableKeys, error) {
	columns, err := validate.Columns(ctx, backend, table, nil)
	if err != nil {
		return tableKeys{}, err
	}
	unique, err := backend.UniqueKeys(ctx, table)
	return tableKeys{table: table, columns: columns, unique: unique}, err
}

func (k tableKeys) fields(others []string) []string {
	fields := slices.Clone(others)
	for _, key := range k.unique {
		for _, name := range key {
			if !slices.Contains(fields, name) {
				fields = append(fields, name)
			}
		}
	}
	return fields
}

func (k tableKeys) recordsOf(row db.Row) []provenance.Record {
	var records []provenance.Record
	for _, names := range k.unique {
		key := make(db.Key, len(names))
		for _, name := range names {
			key[name] = row[name]
		}
		if recordKey, err := history.RecordKey(k.columns, key); err == nil {
			records = append(records, provenance.Record{Table: k.table, Key: recordKey})
		}
	}
	return records
}

func linesOf(ctx context.Context, backend db.Backend, graph *provenance.Graph, records []provenance.Record, warn func(exitcode.Warning)) ([]samplesheet.Line, error) {
	var all []samplesheet.Line
	for _, sample := range graph.InvalidatedSamples(records) {
		fastqs, err := backend.FastqsOf(ctx, sample)
		if err != nil {
			return nil, err
		}
		lines, problem := samplesheet.LinesOf(sample, fastqs, graph.InvalidatedFile)
		if problem != "" {
			message := fmt.Sprintf("sample %s is not in the samplesheet", sample)
			if len(lines) > 0 {
				message = fmt.Sprintf("a file of sample %s is not in the samplesheet", sample)
			}
			warn(exitcode.Warning{Code: exitcode.CodeSheetIncomplete, Message: message, Context: problem})
		}
		all = append(all, lines...)
	}
	return all, nil
}
