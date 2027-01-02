package writer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/validate"
)

type Input struct {
	Path   string
	Result *Result
	Field  string
}

type Result struct {
	Table string
	Key   db.Key
}

type inputPlan struct {
	field   string
	path    string
	root    string
	table   string
	columns map[string]db.Column
	result  recordPlan
}

func (p inputPlan) isResult() bool {
	return p.table != ""
}

func planInputs(ctx context.Context, backend db.Backend, batch Batch, records []recordPlan, warn func(exitcode.Warning)) error {
	roots := map[string]string{}
	for i := range records {
		record := &records[i]
		for _, input := range record.Inputs {
			if input.Result != nil {
				planned, err := planResult(ctx, backend, batch.Table, record.recordKey, input)
				if err != nil {
					return inRecord(record.Record, "", err)
				}
				record.inputs = append(record.inputs, planned)
				continue
			}
			root, known := roots[input.Path]
			if !known {
				var err error
				if root, err = rootOf(ctx, backend, batch.DB, input.Path, warn); err != nil {
					return inRecord(record.Record, "", err)
				}
				roots[input.Path] = root
			}
			record.inputs = append(record.inputs, inputPlan{field: input.Field, path: input.Path, root: root})
		}
	}
	return nil
}

func rootOf(ctx context.Context, backend db.Backend, database, path string, warn func(exitcode.Warning)) (string, error) {
	file, err := provenance.ResolveFile(ctx, backend, database, path)
	if err == nil && file.Unverified != "" {
		warn(exitcode.Warning{
			Code:    exitcode.CodeInputUnverified,
			Message: exitcode.Say("input %s is not under custody: %s", exitcode.Path(path), file.Unverified),
			Context: exitcode.Say("its root was computed from the bytes; Colligo will not tell when they change"),
		})
	}
	return file.Root, err
}

func fastqsOf(ctx context.Context, backend db.Backend, accession string) ([]db.Fastq, error) {
	fastqs, err := backend.FastqsOf(ctx, accession)
	return slices.DeleteFunc(fastqs, func(fastq db.Fastq) bool { return fastq.Root == "" }), err
}

func pathsOf(database string, fastqs []db.Fastq, madeAt time.Time, otherwise exitcode.Public) ([]string, error) {
	if len(fastqs) == 0 {
		return nil, exitcode.New(exitcode.File, exitcode.CodeInputNotFound, exitcode.Say("Colligo holds no FASTQ of this sample"), otherwise)
	}
	paths := make([]string, len(fastqs))
	for i, fastq := range fastqs {
		paths[i] = filepath.Join(filepath.Dir(database), filepath.FromSlash(fastq.Path))
		info, err := os.Stat(paths[i])
		if err == nil && info.ModTime().After(madeAt) {
			return nil, exitcode.New(exitcode.Data, exitcode.CodeStaleResults,
				exitcode.Say("%s is newer than the results, so they were made from another file", exitcode.Path(paths[i])),
				"run the pipeline again on the new file")
		}
	}
	return paths, nil
}

func inputsOf(ctx context.Context, backend db.Backend, batch Batch, accession string) ([]Input, error) {
	fastqs, err := fastqsOf(ctx, backend, accession)
	if err != nil {
		return nil, err
	}
	paths, err := pathsOf(batch.DB, fastqs, batch.MadeAt, "fetch it with Colligo, or import the report with its own sample names")
	inputs := make([]Input, len(paths))
	for i, path := range paths {
		inputs[i].Path = path
	}
	return inputs, err
}

func planResult(ctx context.Context, backend db.Backend, table, recordKey string, input Input) (inputPlan, error) {
	used, err := validate.RecordOf(ctx, backend, input.Result.Table, input.Result.Key)
	if err != nil {
		return inputPlan{}, err
	}
	if input.Result.Table == table && used.RecordKey == recordKey {
		return inputPlan{}, exitcode.New(exitcode.Usage, exitcode.CodeUsage,
			exitcode.Say("record %s of %s cannot be an input of itself", exitcode.Key(recordKey), exitcode.Public(table)),
			"every write to it would make it stale")
	}
	return inputPlan{
		field:   input.Field,
		table:   input.Result.Table,
		columns: used.Columns,
		result:  recordPlan{key: used.Key, recordKey: used.RecordKey},
	}, nil
}

func requireResult(ctx context.Context, tx db.Tx, input inputPlan) error {
	if !input.isResult() {
		return nil
	}
	_, found, err := tx.SelectRow(ctx, input.table, input.result.key, nil)
	if err == nil && !found {
		return exitcode.New(exitcode.Data, exitcode.CodeKeyNotFound,
			exitcode.Say("input result %s of %s does not exist", exitcode.Key(input.result.recordKey), exitcode.Public(input.table)), "")
	}
	return err
}

func reconcileResults(ctx context.Context, tx db.Tx, inputs []inputPlan, runID int64, at time.Time) ([]reconciledRecord, error) {
	var found []reconciledRecord
	for _, input := range inputs {
		if !input.isResult() {
			continue
		}
		if err := requireResult(ctx, tx, input); err != nil {
			return nil, err
		}
		changes, deleted, err := reconcile(ctx, tx, input.table, input.columns, input.result, runID, at)
		if err != nil {
			return nil, err
		}
		if len(changes) > 0 {
			found = append(found, reconciledRecord{table: input.table, record: input.result, changes: changes, deleted: deleted})
		}
	}
	return found, nil
}

func appendInputs(ctx context.Context, tx db.Tx, table string, record recordPlan, runID int64, at time.Time) error {
	if len(record.inputs) == 0 {
		return nil
	}
	declared, err := declaredInputs(ctx, tx, record)
	if err != nil {
		return err
	}
	current, err := tx.CurrentInputs(ctx, table, record.recordKey)
	if err != nil {
		return err
	}
	var edges []db.InputEdge
	for _, field := range sortedNames(nil, record.Values) {
		if sameInputs(declared[field], current[field]) {
			continue
		}
		for _, input := range declared[field] {
			edges = append(edges, db.InputEdge{Table: table, RecordKey: record.recordKey, Field: field, Input: input})
		}
	}
	return tx.AppendInputs(ctx, edges, runID, at)
}

func declaredInputs(ctx context.Context, tx db.Tx, record recordPlan) (map[string][]db.Input, error) {
	declared := map[string][]db.Input{}
	for _, planned := range record.inputs {
		input := db.Input{Kind: db.InputFile, Root: planned.root}
		if planned.isResult() {
			lastID, err := tx.LastHistoryID(ctx, planned.table, planned.result.recordKey)
			if err != nil {
				return nil, err
			}
			root, err := history.ResultRoot(planned.table, planned.result.recordKey, lastID)
			if err != nil {
				return nil, err
			}
			input = db.Input{Kind: db.InputResult, Root: root}
		}
		for field := range record.Values {
			if planned.field != "" && planned.field != field || slices.Contains(declared[field], input) {
				continue
			}
			declared[field] = append(declared[field], input)
		}
	}
	return declared, nil
}

func declares(records []recordPlan) []string {
	inputs, version := true, true
	for _, record := range records {
		_, versioned := record.Values[db.VersionColumn]
		version = version && versioned
		for field := range record.Values {
			inputs = inputs && slices.ContainsFunc(record.inputs, func(input inputPlan) bool {
				return input.field == "" || input.field == field
			})
		}
	}
	var words []string
	if inputs {
		words = append(words, db.DeclaresInputs)
	}
	if version {
		words = append(words, db.DeclaresVersion)
	}
	return words
}

func sameInputs(declared, current []db.Input) bool {
	if len(declared) != len(current) {
		return false
	}
	for _, input := range declared {
		if !slices.Contains(current, input) {
			return false
		}
	}
	return true
}
