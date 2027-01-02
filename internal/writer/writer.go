package writer

import (
	"context"
	"errors"
	"maps"
	"sort"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/rules"
	"github.com/colligo-go/scribo/internal/validate"
)

type Request struct {
	DB          string
	Table       string
	Key         db.Key
	SampleField string
	Values      db.Values
	Inputs      []Input
	Rules       Rules
	Mode        db.WriteMode
	BusyTimeout int
	Run         db.RunMeta
}

type Record struct {
	Key    db.Key
	Values db.Values
	Inputs []Input
	Name   string
}

type Batch struct {
	DB          string
	Table       string
	SampleField string
	Records     []Record
	MadeAt      time.Time
	Rules       Rules
	Mode        db.WriteMode
	BusyTimeout int
	Run         db.RunMeta
	ColumnsHint exitcode.Public
}

type Change struct {
	Source db.HistorySource
	db.FieldChange
}

type plan struct {
	columns map[string]db.Column
	records []recordPlan
	rules   rulesPlan
}

type recordPlan struct {
	Record
	key       db.Key
	recordKey string
	inputs    []inputPlan
	fastqs    []inputPlan
	reads     rules.Inputs
}

func Upsert(ctx context.Context, backend db.Backend, req Request, warn func(exitcode.Warning)) error {
	return UpsertMany(ctx, backend, req.batch(), warn)
}

func UpsertMany(ctx context.Context, backend db.Backend, batch Batch, warn func(exitcode.Warning)) error {
	return exitcode.Interrupted(ctx, upsertMany(ctx, backend, batch, warn))
}

func (r Request) batch() Batch {
	return Batch{
		DB:          r.DB,
		Table:       r.Table,
		SampleField: r.SampleField,
		Records:     []Record{{Key: r.Key, Values: r.Values, Inputs: r.Inputs}},
		Rules:       r.Rules,
		Mode:        r.Mode,
		BusyTimeout: r.BusyTimeout,
		Run:         r.Run,
	}
}

func DryRun(ctx context.Context, backend db.Backend, req Request, warn func(exitcode.Warning)) ([]Change, error) {
	changes, err := dryRun(ctx, backend, req, warn)
	return changes, exitcode.Interrupted(ctx, err)
}

func open(ctx context.Context, backend db.Backend, path string, busyTimeout int, warn func(exitcode.Warning)) error {
	if err := backend.Open(ctx, path, db.OpenOptions{BusyTimeout: busyTimeout}); err != nil {
		return err
	}
	for _, warning := range backend.Warnings() {
		warn(warning)
	}
	return nil
}

func prepare(ctx context.Context, backend db.Backend, batch Batch, warn func(exitcode.Warning)) (plan, error) {
	names := fieldNames(batch.Records)
	var byName map[string]db.Column
	var err error
	if batch.ColumnsHint != "" {
		byName, err = validate.AllColumns(ctx, backend, batch.Table, names, batch.ColumnsHint)
	} else {
		byName, err = validate.Columns(ctx, backend, batch.Table, names)
	}
	if err != nil {
		return plan{}, err
	}
	uniqueKeys, err := backend.UniqueKeys(ctx, batch.Table)
	if err != nil {
		return plan{}, err
	}

	p := plan{columns: byName, records: make([]recordPlan, len(batch.Records))}
	planned := make(map[string]string, len(batch.Records))
	for i, record := range batch.Records {
		if err := validate.Key(batch.Table, uniqueKeys, record.Key); err != nil {
			return plan{}, err
		}
		if batch.SampleField != "" {
			accession, err := backend.ResolveSample(ctx, record.Key[batch.SampleField].Raw)
			if err != nil {
				return plan{}, inRecord(record, "", err)
			}
			record.Key = maps.Clone(record.Key)
			record.Key[batch.SampleField] = db.Value{Raw: accession}
			if !batch.MadeAt.IsZero() {
				if record.Inputs, err = inputsOf(ctx, backend, batch, accession); err != nil {
					return plan{}, inRecord(record, "", err)
				}
			}
		}
		canonicalKey, err := validate.CanonicalKey(byName, record.Key)
		if err != nil {
			return plan{}, inRecord(record, "", err)
		}
		for _, name := range sortedNames(nil, record.Values) {
			if _, err := db.Coerce(byName[name], record.Values[name]); err != nil {
				return plan{}, inRecord(record, name, err)
			}
		}
		recordKey, err := history.RecordKey(byName, canonicalKey)
		if err != nil {
			return plan{}, inRecord(record, "", err)
		}
		if name, repeated := planned[recordKey]; repeated {
			return plan{}, &exitcode.Error{
				Status: exitcode.Data, Code: exitcode.CodeDuplicateRecord,
				Message: exitcode.Say("%q and %q are the same record of %s", exitcode.Name(name), exitcode.Name(record.Name), exitcode.Public(batch.Table)),
				Context: exitcode.Say("both are %s, and one would overwrite the other", exitcode.Key(recordKey)),
			}
		}
		planned[recordKey] = record.Name
		p.records[i] = recordPlan{Record: record, key: canonicalKey, recordKey: recordKey}
	}
	if p.rules, err = planRules(ctx, backend, batch, byName, warn); err != nil {
		return plan{}, err
	}
	if err := planInputs(ctx, backend, batch, p.records, warn); err != nil {
		return plan{}, err
	}
	if err := p.rules.planReads(ctx, backend, p.records); err != nil {
		return plan{}, err
	}
	return p, nil
}

func upsertMany(ctx context.Context, backend db.Backend, batch Batch, warn func(exitcode.Warning)) error {
	if err := open(ctx, backend, batch.DB, batch.BusyTimeout, warn); err != nil {
		return err
	}
	defer backend.Close()
	p, err := prepare(ctx, backend, batch, warn)
	if err != nil {
		return err
	}

	if err := backend.EnsureContractTables(ctx); err != nil {
		return err
	}
	if err := backend.EnsureHistoryTable(ctx, batch.Table); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	meta := batch.Run
	meta.ArgvShape.Declares = declares(p.records)
	meta.ConfigHash = p.rules.hash
	runID, err := backend.BeginRun(ctx, meta)
	if err != nil {
		return err
	}
	var checked verdict
	writeErr := exitcode.Interrupted(ctx, write(ctx, backend, batch, p, runID, &checked, warn))
	endCtx, cancel := endContext(ctx)
	defer cancel()
	if checked.refused {
		recordSignals(endCtx, backend, batch.Table, runID, checked, warn)
	}
	endRun(endCtx, backend, runID, writeErr, "the data and its history are written", warn)
	return writeErr
}

func endRun(ctx context.Context, backend db.Backend, runID int64, writeErr error, written exitcode.Public, warn func(exitcode.Warning)) {
	if writeErr != nil {
		if endErr := backend.EndRun(ctx, runID, statusOf(writeErr)); endErr != nil {
			warn(exitcode.Warning{
				Code:    exitcode.CodeInternal,
				Message: exitcode.Say("could not close run %d in tool_runs: %v", runID, endErr),
			})
		}
		return
	}
	if endErr := backend.EndRun(ctx, runID, exitcode.OK); endErr != nil {
		warn(exitcode.Warning{
			Code:    exitcode.CodeInternal,
			Message: exitcode.Say("the write was committed, but run %d could not be closed in tool_runs: %v", runID, endErr),
			Context: exitcode.Say("%s; the run stays with ended_at NULL", written),
		})
	}
}

func dryRun(ctx context.Context, backend db.Backend, req Request, warn func(exitcode.Warning)) ([]Change, error) {
	if err := open(ctx, backend, req.DB, req.BusyTimeout, warn); err != nil {
		return nil, err
	}
	defer backend.Close()
	p, err := prepare(ctx, backend, req.batch(), warn)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	tx, err := backend.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := requireKeysInUse(ctx, tx, req.Table, p.records); err != nil {
		return nil, err
	}
	record := p.records[0]
	for _, input := range record.inputs {
		if err := requireResult(ctx, tx, input); err != nil {
			return nil, err
		}
	}
	reconciled, _, err := reconciliation(ctx, tx, req.Table, p.columns, record)
	if err != nil {
		return nil, err
	}
	written, err := tx.Upsert(ctx, req.Table, record.key, req.Values, req.Mode)
	if err != nil {
		return nil, err
	}
	var checked verdict
	if err := checked.evaluate(ctx, tx, req.Table, p.rules, record); err != nil {
		return nil, err
	}
	if err := checked.conclude(p.rules.require, warn); err != nil {
		return nil, err
	}
	if err := tx.Rollback(); err != nil {
		return nil, err
	}

	changes := make([]Change, 0, len(reconciled)+len(written))
	for _, change := range reconciled {
		changes = append(changes, Change{Source: db.SourceReconciled, FieldChange: change})
	}
	for _, change := range written {
		changes = append(changes, Change{Source: db.SourceScribo, FieldChange: change})
	}
	return changes, nil
}

func requireKeysInUse(ctx context.Context, tx db.Tx, table string, records []recordPlan) error {
	inUse := map[string][]string{}
	require := func(name string, key db.Key) error {
		used, known := inUse[name]
		if !known {
			var err error
			if used, err = tx.KeyInUse(ctx, name); err != nil {
				return err
			}
			if used == nil {
				used = sortedNames(key, nil)
			}
			inUse[name] = used
		}
		return validate.KeyInUse(name, used, key)
	}
	for _, record := range records {
		if err := require(table, record.key); err != nil {
			return err
		}
		for _, input := range record.inputs {
			if !input.isResult() {
				continue
			}
			if err := require(input.table, input.result.key); err != nil {
				return err
			}
		}
	}
	return nil
}

type reconciledRecord struct {
	table   string
	record  recordPlan
	changes []db.FieldChange
	deleted bool
}

func write(ctx context.Context, backend db.Backend, batch Batch, p plan, runID int64, checked *verdict, warn func(exitcode.Warning)) error {
	tx, err := backend.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireKeysInUse(ctx, tx, batch.Table, p.records); err != nil {
		return err
	}
	at := time.Now()

	var found, usedAndFound []reconciledRecord
	for _, record := range p.records {
		used, err := reconcileResults(ctx, tx, record.inputs, runID, at)
		if err != nil {
			return inRecord(record.Record, "", err)
		}
		usedAndFound = append(usedAndFound, used...)
		reconciled, deleted, err := writeRecord(ctx, tx, batch, p.columns, record, runID, at)
		if err != nil {
			return inRecord(record.Record, "", err)
		}
		if len(reconciled) > 0 {
			found = append(found, reconciledRecord{table: batch.Table, record: record, changes: reconciled, deleted: deleted})
		}
		if err := checked.evaluate(ctx, tx, batch.Table, p.rules, record); err != nil {
			return inRecord(record.Record, "", err)
		}
	}
	if err := checked.conclude(p.rules.require, warn); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, used := range usedAndFound {
		warn(reconciledWarning(used.table, used.record.recordKey, used.changes, used.deleted))
	}
	switch {
	case len(found) == 0:
	case len(found) == 1 && len(batch.Records) == 1:
		warn(reconciledWarning(batch.Table, found[0].record.recordKey, found[0].changes, found[0].deleted))
	default:
		warn(reconciledRecordsWarning(batch.Table, found))
	}
	return nil
}

func writeRecord(ctx context.Context, tx db.Tx, batch Batch, columns map[string]db.Column, record recordPlan, runID int64, at time.Time) ([]db.FieldChange, bool, error) {
	reconciled, deleted, err := reconcile(ctx, tx, batch.Table, columns, record, runID, at)
	if err != nil {
		return nil, false, err
	}

	changes, err := tx.Upsert(ctx, batch.Table, record.key, record.Values, batch.Mode)
	if err != nil {
		return nil, false, err
	}
	if len(changes) > 0 {
		if err := tx.AppendHistory(ctx, batch.Table, record.recordKey, changes, runID, at, db.SourceScribo); err != nil {
			return nil, false, err
		}
	}
	if err := appendInputs(ctx, tx, batch.Table, record, runID, at); err != nil {
		return nil, false, err
	}
	return reconciled, deleted, nil
}

func reconcile(ctx context.Context, tx db.Tx, table string, columns map[string]db.Column, record recordPlan, runID int64, at time.Time) ([]db.FieldChange, bool, error) {
	changes, deleted, err := reconciliation(ctx, tx, table, columns, record)
	if err != nil || len(changes) == 0 {
		return nil, false, err
	}
	err = tx.AppendHistory(ctx, table, record.recordKey, changes, runID, at, db.SourceReconciled)
	return changes, deleted, err
}

func reconciliation(ctx context.Context, tx db.Tx, table string, columns map[string]db.Column, record recordPlan) ([]db.FieldChange, bool, error) {
	projected, err := tx.ProjectedRow(ctx, table, record.recordKey)
	if err != nil {
		return nil, false, err
	}
	for field := range projected {
		if _, ok := columns[field]; !ok {
			delete(projected, field)
		}
	}
	if len(projected) == 0 {
		return nil, false, nil
	}
	fields := make([]string, 0, len(projected))
	for field := range projected {
		fields = append(fields, field)
	}
	sort.Strings(fields)

	current, found, err := tx.SelectRow(ctx, table, record.key, fields)
	if err != nil {
		return nil, false, err
	}
	changes := history.Reconcile(projected, current, found)
	return changes, !found && len(changes) > 0, nil
}

func reconciledWarning(table, recordKey string, changes []db.FieldChange, deleted bool) exitcode.Warning {
	message := exitcode.Say("%s: record deleted outside Scribo; history reconciled", exitcode.Public(table))
	if !deleted {
		fields := make([]string, len(changes))
		for i, change := range changes {
			fields[i] = change.Field
		}
		noun := exitcode.Public("fields")
		if len(fields) == 1 {
			noun = "field"
		}
		message = exitcode.Say("%s: %d %s changed outside Scribo: %s; history reconciled",
			exitcode.Public(table), len(fields), noun, exitcode.List[exitcode.Public](fields))
	}
	return exitcode.Warning{
		Code:    exitcode.CodeHistoryReconciled,
		Message: message,
		Context: exitcode.Say("record %s", exitcode.Key(recordKey)),
	}
}

func reconciledRecordsWarning(table string, found []reconciledRecord) exitcode.Warning {
	names := make([]string, len(found))
	for i, record := range found {
		names[i] = record.record.Name
	}
	noun := exitcode.Public("records")
	if len(names) == 1 {
		noun = "record"
	}
	return exitcode.Warning{
		Code:    exitcode.CodeHistoryReconciled,
		Message: exitcode.Say("%s: %d %s reconciled: %s", exitcode.Public(table), len(names), noun, exitcode.List[exitcode.Name](names)),
		Context: exitcode.Say("changes made outside Scribo were found and recorded in the history"),
	}
}

func inRecord(record Record, field string, err error) error {
	if record.Name == "" {
		return err
	}
	where := describeKey(record.Key)
	if field != "" {
		where = exitcode.Say("%s, metric %q", where, exitcode.Public(field))
	}
	return exitcode.In(where, err)
}

func describeKey(key db.Key) exitcode.Text {
	names := sortedNames(key, nil)
	parts := make([]exitcode.Text, len(names))
	for i, name := range names {
		parts[i] = exitcode.Say("%s %s", exitcode.Public(name), exitcode.Name(key[name].Raw))
	}
	return exitcode.Join(parts, ", ")
}

func fieldNames(records []Record) []string {
	seen := map[string]bool{}
	var names []string
	for _, record := range records {
		for _, name := range sortedNames(record.Key, record.Values) {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

func statusOf(err error) int {
	var domain *exitcode.Error
	if errors.As(err, &domain) {
		return domain.Status
	}
	return exitcode.System
}

func sortedNames(key db.Key, values db.Values) []string {
	names := make([]string, 0, len(key)+len(values))
	for name := range key {
		names = append(names, name)
	}
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
