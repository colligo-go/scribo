package writer

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/rules"
	"github.com/colligo-go/scribo/internal/validate"
)

type Rules struct {
	Path    string
	Require bool
}

type rulesPlan struct {
	hash    string
	table   []rules.Rule
	require bool
}

var fastqName = regexp.MustCompile(`(?i)\.(fastq|fq)(\.(gz|bz2|xz|zst))?$`)

func planRules(ctx context.Context, backend db.Backend, batch Batch, columns map[string]db.Column, warn func(exitcode.Warning)) (rulesPlan, error) {
	planned := rulesPlan{require: batch.Rules.Require}
	path := batch.Rules.Path
	if path == "" {
		path = filepath.Join(filepath.Dir(batch.DB), rules.FileName)
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && batch.Rules == (Rules{}) {
		return planned, nil
	}
	if err != nil {
		return rulesPlan{}, rulesFileError(path, err)
	}
	all, err := rules.Parse(content)
	if err != nil {
		return rulesPlan{}, exitcode.In(path, err)
	}
	if planned.hash, err = rules.Hash(all); err != nil {
		return rulesPlan{}, err
	}
	for _, rule := range all {
		if rule.Table != batch.Table {
			continue
		}
		if err := checkColumns(rule, columns); err != nil {
			return rulesPlan{}, exitcode.In(path, err)
		}
		if !slices.ContainsFunc(planned.table, func(known rules.Rule) bool { return known.Check == rule.Check }) {
			planned.table = append(planned.table, rule)
		}
	}
	if err := misspelledTables(ctx, backend, path, all, planned.require, warn); err != nil {
		return rulesPlan{}, err
	}
	if planned.require && len(planned.table) == 0 {
		return rulesPlan{}, exitcode.New(exitcode.Data, exitcode.CodeRuleUnavailable,
			exitcode.Say("%s has no rule for %s", path, exitcode.Public(batch.Table)), "--require-rules writes nothing that no rule checks")
	}
	return planned, nil
}

func rulesFileError(path string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return exitcode.New(exitcode.File, exitcode.CodeFileNotFound, exitcode.Say("rules file %s does not exist", path), "")
	case errors.Is(err, fs.ErrPermission):
		return exitcode.New(exitcode.System, exitcode.CodePermissionDenied, exitcode.Say("rules file %s cannot be read", path), "")
	}
	return exitcode.New(exitcode.File, exitcode.CodeInvalidRules, exitcode.Say("cannot read rules file: %v", err), "")
}

func checkColumns(rule rules.Rule, columns map[string]db.Column) error {
	names := make([]string, 0, len(columns))
	for name := range columns {
		names = append(names, name)
	}
	for _, field := range rule.Fields() {
		column, exists := columns[field]
		if !exists {
			return exitcode.New(exitcode.File, exitcode.CodeInvalidRules,
				exitcode.Say("line %d: column %s does not exist in %s", rule.Line, field, exitcode.Public(rule.Table)), validate.Suggestion(field, names))
		}
		if !db.IsNumeric(column) {
			return exitcode.New(exitcode.File, exitcode.CodeInvalidRules,
				exitcode.Say("line %d: %s is not a numeric column of %s", rule.Line, exitcode.Public(field), exitcode.Public(rule.Table)), "a rule compares numbers")
		}
	}
	return nil
}

func misspelledTables(ctx context.Context, backend db.Backend, path string, all []rules.Rule, require bool, warn func(exitcode.Warning)) error {
	if len(all) == 0 {
		return nil
	}
	tables, err := backend.Tables(ctx)
	if err != nil {
		return err
	}
	tables = slices.DeleteFunc(tables, validate.Reserved)
	told := map[string]bool{}
	for _, rule := range all {
		if told[rule.Table] || slices.Contains(tables, rule.Table) {
			continue
		}
		told[rule.Table] = true
		suggestion := validate.Suggestion(rule.Table, tables)
		if !strings.HasPrefix(string(suggestion), "did you mean") {
			continue
		}
		message := exitcode.Say("%s: line %d: table %s does not exist, so its rules check nothing", path, rule.Line, rule.Table)
		if require {
			return exitcode.New(exitcode.Data, exitcode.CodeRuleUnavailable, message, suggestion)
		}
		warn(exitcode.Warning{Code: exitcode.CodeRuleUnavailable, Message: message, Context: exitcode.Say("%s", suggestion)})
	}
	return nil
}

func (p rulesPlan) of(record recordPlan) []rules.Rule {
	var touched []rules.Rule
	for _, rule := range p.table {
		if slices.ContainsFunc(rule.Fields(), func(field string) bool { _, written := record.Values[field]; return written }) {
			touched = append(touched, rule)
		}
	}
	return touched
}

func (p rulesPlan) planReads(ctx context.Context, backend db.Backend, records []recordPlan) error {
	for i := range records {
		record := &records[i]
		if !slices.ContainsFunc(p.of(*record), func(rule rules.Rule) bool { return rule.Input != "" }) {
			continue
		}
		files := record.files()
		roots := make([]string, len(files))
		for i, file := range files {
			roots[i] = file.root
		}
		known, err := backend.FastqReads(ctx, roots)
		if err != nil {
			return inRecord(record.Record, "", err)
		}
		for _, file := range files {
			if _, isFastq := known[file.root]; isFastq || fastqName.MatchString(file.path) {
				record.fastqs = append(record.fastqs, file)
			}
		}
		record.reads = sumReads(record.fastqs, known)
	}
	return nil
}

func sumReads(fastqs []inputPlan, known map[string]db.Reads) rules.Inputs {
	if len(fastqs) == 0 {
		return rules.Inputs{Unavailable: exitcode.Say("the write declares no FASTQ as an input")}
	}
	var total rules.Inputs
	for _, fastq := range fastqs {
		reads := known[fastq.root]
		if !reads.Counted {
			return rules.Inputs{Unavailable: exitcode.Say("Colligo has not counted the reads of %s", exitcode.Path(fastq.path))}
		}
		total.Reads += reads.Reads
		total.Bases += reads.Bases
	}
	return total
}

func (r recordPlan) files() []inputPlan {
	var files []inputPlan
	for _, input := range r.inputs {
		if !input.isResult() && !slices.ContainsFunc(files, func(known inputPlan) bool { return known.root == input.root }) {
			files = append(files, input)
		}
	}
	return files
}

type violation struct {
	record  recordPlan
	rule    rules.Rule
	outcome rules.Outcome
}

type unavailable struct {
	rule    rules.Rule
	reason  exitcode.Text
	records []string
}

type verdict struct {
	violations  []violation
	unavailable []unavailable
	refused     bool
}

func (v *verdict) evaluate(ctx context.Context, tx db.Tx, table string, plan rulesPlan, record recordPlan) error {
	touched := plan.of(record)
	if len(touched) == 0 {
		return nil
	}
	var fields []string
	for _, rule := range touched {
		fields = append(fields, rule.Fields()...)
	}
	slices.Sort(fields)
	row, _, err := tx.SelectRow(ctx, table, record.key, slices.Compact(fields))
	if err != nil {
		return err
	}
	for _, rule := range touched {
		outcome := rule.Evaluate(row, record.reads)
		switch {
		case outcome.Violated:
			v.violations = append(v.violations, violation{record: record, rule: rule, outcome: outcome})
		case !outcome.Unavailable.IsZero():
			v.addUnavailable(rule, outcome.Unavailable, record.recordKey)
		}
	}
	return nil
}

func (v *verdict) addUnavailable(rule rules.Rule, reason exitcode.Text, recordKey string) {
	at := slices.IndexFunc(v.unavailable, func(known unavailable) bool {
		return known.rule.Check == rule.Check && known.reason.Shown() == reason.Shown()
	})
	if at < 0 {
		v.unavailable = append(v.unavailable, unavailable{rule: rule, reason: reason})
		at = len(v.unavailable) - 1
	}
	v.unavailable[at].records = append(v.unavailable[at].records, recordKey)
}

func (v *verdict) conclude(require bool, warn func(exitcode.Warning)) error {
	if len(v.violations) > 0 {
		v.refused = true
		return v.violated()
	}
	for _, missing := range v.unavailable {
		message := exitcode.Say("%s was not checked: %s", exitcode.Public(missing.rule.Check), missing.reason)
		noun := exitcode.Public("record")
		if len(missing.records) > 1 {
			noun = "records"
		}
		records := exitcode.Say("%s %s", noun, exitcode.List[exitcode.Key](missing.records))
		if require {
			return &exitcode.Error{Status: exitcode.Data, Code: exitcode.CodeRuleUnavailable, Message: message, Context: records}
		}
		warn(exitcode.Warning{Code: exitcode.CodeRuleUnavailable, Message: message, Context: records})
	}
	return nil
}

func (v *verdict) violated() error {
	told := make([]exitcode.Text, len(v.violations))
	for i, found := range v.violations {
		told[i] = found.describe()
	}
	message := told[0]
	if len(told) > 1 {
		message = exitcode.Say("%d values are impossible: %s", len(told), exitcode.Join(told, "; "))
	}
	return exitcode.New(exitcode.Data, exitcode.CodeInvariantViolated, message, "nothing was written")
}

func (v violation) describe() exitcode.Text {
	comparison := exitcode.Public("greater")
	if v.outcome.Below {
		comparison = "less"
	}
	limit := exitcode.Say("%s", v.outcome.Limit)
	switch {
	case v.rule.Input != "":
		paths := make([]string, len(v.record.fastqs))
		for i, fastq := range v.record.fastqs {
			paths[i] = fastq.path
		}
		limit = exitcode.Say("the %s %s of %s", limit, exitcode.Public(v.rule.Input), exitcode.List[exitcode.Path](paths))
	case v.rule.Other != "":
		limit = exitcode.Say("%s %s", exitcode.Public(v.rule.Other), limit)
	}
	told := exitcode.Say("%s %s is %s than %s (%s)", exitcode.Public(v.rule.Field), v.outcome.Value, comparison, limit, exitcode.Public(v.rule.Check))
	if v.record.Name == "" {
		return told
	}
	return exitcode.Say("%s: %s", describeKey(v.record.Key), told)
}

func (v violation) suspects() []inputPlan {
	if v.rule.Input != "" {
		return v.record.fastqs
	}
	return v.record.files()
}

func recordSignals(ctx context.Context, backend db.Backend, table string, runID int64, checked verdict, warn func(exitcode.Warning)) {
	study, _ := backend.Study()
	signals, err := checked.signals(study, table)
	if err == nil && len(signals) > 0 {
		err = backend.RecordSignals(ctx, runID, signals)
	}
	if err != nil {
		warn(exitcode.Warning{
			Code:    exitcode.CodeInternal,
			Message: exitcode.Say("the inputs could not be marked suspect in input_signals: %v", err),
			Context: exitcode.Say("the write was refused all the same"),
		})
	}
}

type signalDetail struct {
	Field     string          `json:"field"`
	Limit     json.Number     `json:"limit"`
	RecordKey json.RawMessage `json:"record_key"`
	Table     string          `json:"table"`
	Value     json.Number     `json:"value"`
}

func (v *verdict) signals(study db.Study, table string) ([]db.Signal, error) {
	var signals []db.Signal
	for _, found := range v.violations {
		detail, err := db.CanonicalJSON(signalDetail{
			Field: found.rule.Field, Limit: json.Number(found.outcome.Limit), RecordKey: json.RawMessage(history.KeyName(study, found.record.recordKey)),
			Table: table, Value: json.Number(found.outcome.Value),
		})
		if err != nil {
			return nil, err
		}
		for _, input := range found.suspects() {
			signals = append(signals, db.Signal{
				Root: input.root, Signal: db.SignalSuspect, Source: "invariant:" + found.rule.Check,
				Detail: detail,
			})
		}
	}
	return signals, nil
}
