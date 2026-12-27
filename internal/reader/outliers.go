package reader

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/validate"
)

const smallestGroup = 8

type OutliersRequest struct {
	DB          string
	Table       string
	Field       string
	GroupBy     string
	Limit       *big.Rat
	Signals     bool
	BusyTimeout int
}

type Outlier struct {
	provenance.Record
	Value     db.Value
	Group     db.Value
	GroupSize int
	Median    db.Value
	Deviation db.Value
	Score     db.Value
}

type OutliersResult struct {
	Outliers []Outlier
	Signals  []db.Signal
}

func Outliers(ctx context.Context, backend db.Backend, req OutliersRequest, warn func(exitcode.Warning)) (OutliersResult, error) {
	result, err := outliers(ctx, backend, req, warn)
	return result, finish(ctx, backend, err)
}

func outliers(ctx context.Context, backend db.Backend, req OutliersRequest, warn func(exitcode.Warning)) (OutliersResult, error) {
	if err := backend.Open(ctx, req.DB, db.OpenOptions{BusyTimeout: req.BusyTimeout, ReadOnly: true}); err != nil {
		return OutliersResult{}, err
	}
	for _, warning := range backend.Warnings() {
		warn(warning)
	}
	if req.Signals {
		if err := requirePublic(ctx, backend); err != nil {
			return OutliersResult{}, err
		}
	}
	groups, err := groupsOf(ctx, backend, req, warn)
	if err != nil {
		return OutliersResult{}, err
	}

	var result OutliersResult
	var small, flat []string
	for _, group := range groups {
		if len(group.values) < smallestGroup {
			small = append(small, group.describe(req))
			continue
		}
		found, spread := group.outliers(req.Limit)
		if !spread {
			flat = append(flat, group.describe(req))
		}
		result.Outliers = append(result.Outliers, found...)
	}
	notEvaluated(warn, small, fmt.Sprintf("fewer than %d values of %s", smallestGroup, req.Field))
	notEvaluated(warn, flat, fmt.Sprintf("more than half of the values of %s are the same", req.Field))
	if req.Signals {
		result.Signals, err = signalsOf(ctx, backend, req, result.Outliers, warn)
	}
	return result, err
}

func notEvaluated(warn func(exitcode.Warning), names []string, reason string) {
	if len(names) > 0 {
		warn(exitcode.Warning{Code: exitcode.CodeNotEvaluated, Message: strings.Join(names, ", ") + ": not evaluated, " + reason})
	}
}

type group struct {
	name   db.Value
	values []observation
}

type observation struct {
	record provenance.Record
	value  db.Value
	exact  *big.Rat
}

func groupsOf(ctx context.Context, backend db.Backend, req OutliersRequest, warn func(exitcode.Warning)) ([]*group, error) {
	fields := []string{req.Field}
	if req.GroupBy != "" {
		fields = append(fields, req.GroupBy)
	}
	columns, err := validate.Columns(ctx, backend, req.Table, fields)
	if err != nil {
		return nil, err
	}
	if !db.IsNumeric(columns[req.Field]) {
		return nil, exitcode.New(exitcode.Database, exitcode.CodeUntypedComparison, req.Field+" is not a numeric column, so it has no median", "")
	}
	names, err := keyInUse(ctx, backend, req.Table)
	if err != nil {
		return nil, err
	}
	rows, err := backend.SelectRows(ctx, req.Table, nil, append(fields, names...), 0)
	if err != nil {
		return nil, err
	}

	var groups []*group
	named := map[db.Value]*group{}
	var unreadable []string
	for _, row := range rows {
		key := make(db.Key, len(names))
		for _, name := range names {
			key[name] = row[name]
		}
		recordKey, err := history.RecordKey(columns, key)
		if err != nil {
			return nil, err
		}
		value := row[req.Field]
		exact, isNumber := db.Number(value)
		if !isNumber {
			if !value.IsNull {
				unreadable = append(unreadable, recordKey)
			}
			continue
		}
		name := db.Value{IsNull: true}
		if req.GroupBy != "" {
			name = row[req.GroupBy]
		}
		if named[name] == nil {
			named[name] = &group{name: name}
			groups = append(groups, named[name])
		}
		named[name].values = append(named[name].values, observation{provenance.Record{Table: req.Table, Key: recordKey}, value, exact})
	}
	notEvaluated(warn, unreadable, req.Field+" does not hold a number")
	return groups, nil
}

func keyInUse(ctx context.Context, backend db.Backend, table string) ([]string, error) {
	used, err := backend.KeyInUse(ctx, table)
	if err != nil || used != nil {
		return used, err
	}
	unique, err := backend.UniqueKeys(ctx, table)
	if err != nil {
		return nil, err
	}
	if len(unique) == 0 {
		return nil, validate.Key(table, nil, nil)
	}
	return unique[0], nil
}

func (g *group) describe(req OutliersRequest) string {
	switch {
	case req.GroupBy == "":
		return req.Table
	case g.name.IsNull:
		return req.GroupBy + " NULL"
	}
	return req.GroupBy + " " + g.name.Raw
}

func (g *group) outliers(limit *big.Rat) (found []Outlier, spread bool) {
	numbers := make([]*big.Rat, len(g.values))
	for i, value := range g.values {
		numbers[i] = value.exact
	}
	median := medianOf(numbers)
	distances := make([]*big.Rat, len(numbers))
	for i, number := range numbers {
		distance := new(big.Rat).Sub(number, median)
		distances[i] = distance.Abs(distance)
	}
	deviation := medianOf(distances)
	if deviation.Sign() == 0 {
		return nil, false
	}
	for _, value := range g.values {
		score := scoreOf(value.exact, median, deviation)
		if new(big.Rat).Abs(score).Cmp(limit) <= 0 {
			continue
		}
		found = append(found, Outlier{
			Record: value.record, Value: value.value, Group: g.name, GroupSize: len(g.values),
			Median: numberValue(median), Deviation: numberValue(deviation), Score: fourDigits(score),
		})
	}
	return found, true
}

func scoreOf(value, median, deviation *big.Rat) *big.Rat {
	score := new(big.Rat).Sub(value, median)
	score.Quo(score, deviation)
	return score.Mul(score, big.NewRat(6745, 10000))
}

func medianOf(numbers []*big.Rat) *big.Rat {
	sorted := slices.SortedFunc(slices.Values(numbers), (*big.Rat).Cmp)
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	sum := new(big.Rat).Add(sorted[middle-1], sorted[middle])
	return sum.Quo(sum, big.NewRat(2, 1))
}

func requirePublic(ctx context.Context, backend db.Backend) error {
	public, err := backend.IsPublic(ctx)
	if err != nil || public {
		return err
	}
	return exitcode.New(exitcode.Database, exitcode.CodeRestrictedStudy, "--signal is only for a study that Colligo records as public",
		"a mark holds the key of the record, which may be the real name of a sample")
}

func signalsOf(ctx context.Context, backend db.Backend, req OutliersRequest, found []Outlier, warn func(exitcode.Warning)) ([]db.Signal, error) {
	graph, err := provenance.LoadGraph(ctx, backend)
	if err != nil {
		return nil, err
	}
	var signals []db.Signal
	var edited, unlinked []string
	for _, outlier := range found {
		written, err := lastWritten(ctx, backend, outlier.Record, req.Field)
		if err != nil {
			return nil, err
		}
		if !written.Equal(outlier.Value) {
			edited = append(edited, outlier.Key)
			continue
		}
		roots := graph.FilesOf(outlier.Record, req.Field)
		fastqs, err := backend.FastqReads(ctx, roots)
		if err != nil {
			return nil, err
		}
		if len(fastqs) == 0 {
			unlinked = append(unlinked, outlier.Key)
			continue
		}
		detail, err := detailOf(req, outlier)
		if err != nil {
			return nil, err
		}
		for _, root := range roots {
			if _, isFastq := fastqs[root]; isFastq {
				signals = append(signals, db.Signal{Root: root, Signal: db.SignalSuspect, Source: "outlier:" + req.Field, Detail: detail})
			}
		}
	}
	unmarked(warn, edited, "the value was put there outside Scribo")
	unmarked(warn, unlinked, "the value is linked to no FASTQ of the study")
	return signals, nil
}

func unmarked(warn func(exitcode.Warning), records []string, reason string) {
	if len(records) > 0 {
		warn(exitcode.Warning{Code: exitcode.CodeOutlierUnmarked, Message: strings.Join(records, ", ") + ": no input marked, " + reason})
	}
}

func lastWritten(ctx context.Context, backend db.Backend, record provenance.Record, field string) (db.Value, error) {
	rows, err := backend.HistoryOf(ctx, record.Table, record.Key, field)
	if err != nil || len(rows) == 0 || rows[len(rows)-1].Source != "scribo" {
		return db.Value{IsNull: true}, err
	}
	return rows[len(rows)-1].New, nil
}

func detailOf(req OutliersRequest, outlier Outlier) (string, error) {
	detail := map[string]any{
		"field": req.Field, "limit": json.Number(numberValue(req.Limit).Raw), "mad": json.Number(outlier.Deviation.Raw),
		"median": json.Number(outlier.Median.Raw), "record_key": json.RawMessage(outlier.Key), "table": req.Table,
		"value": json.Number(outlier.Value.Raw), "z": json.Number(outlier.Score.Raw),
	}
	if req.GroupBy != "" {
		detail["group_by"], detail["group"] = req.GroupBy, outlier.Group.Raw
		if outlier.Group.IsNull {
			detail["group"] = nil
		}
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(detail)
	return strings.TrimSuffix(out.String(), "\n"), err
}
