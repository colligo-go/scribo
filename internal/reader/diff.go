package reader

import (
	"context"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/validate"
)

type DiffRequest struct {
	DB          string
	Table       string
	From        int64
	To          int64
	Tolerances  map[string]validate.Tolerance
	BusyTimeout int
}

type Change struct {
	RecordKey  string
	Field      string
	Old        db.Value
	New        db.Value
	Difference db.Value
	Percent    db.Value
	Cause      string
	Detail     string
}

func Diff(ctx context.Context, backend db.Backend, req DiffRequest, warn func(exitcode.Warning)) ([]Change, error) {
	changes, err := diff(ctx, backend, req, warn)
	return changes, finish(ctx, backend, err)
}

func diff(ctx context.Context, backend db.Backend, req DiffRequest, warn func(exitcode.Warning)) ([]Change, error) {
	if err := backend.Open(ctx, req.DB, db.OpenOptions{BusyTimeout: req.BusyTimeout, ReadOnly: true}); err != nil {
		return nil, err
	}
	for _, warning := range backend.Warnings() {
		warn(warning)
	}
	tolerated := slices.Sorted(maps.Keys(req.Tolerances))
	columns, err := validate.Columns(ctx, backend, req.Table, tolerated)
	if err != nil {
		return nil, err
	}
	for _, field := range tolerated {
		if !db.IsNumeric(columns[field]) {
			return nil, exitcode.New(exitcode.Database, exitcode.CodeUntypedComparison,
				exitcode.Say("%s is not a numeric column, so a tolerance says nothing of it", exitcode.Public(field)), "")
		}
	}

	from, err := stateAfter(ctx, backend, req.Table, req.From, warn)
	if err != nil {
		return nil, err
	}
	to, err := stateAfter(ctx, backend, req.Table, req.To, warn)
	if err != nil {
		return nil, err
	}
	var changes []Change
	var changed [][2]db.HistoryRow
	for _, before := range from.rows {
		after, both := to.last[cellOf(before)]
		if !both || before.Field == db.VersionColumn || before.New.Equal(after.New) {
			continue
		}
		change := Change{RecordKey: before.RecordKey, Field: before.Field, Old: before.New, New: after.New,
			Difference: db.Value{IsNull: true}, Percent: db.Value{IsNull: true}}
		older, isNumber := db.Number(before.New)
		newer, areNumbers := db.Number(after.New)
		if isNumber && areNumbers && db.IsNumeric(columns[before.Field]) {
			if tolerance, given := req.Tolerances[before.Field]; given && tolerance.Within(older, newer) {
				continue
			}
			change.Difference, change.Percent = measure(older, newer)
		}
		changes = append(changes, change)
		changed = append(changed, [2]db.HistoryRow{before, after})
	}
	if len(changes) == 0 {
		return nil, nil
	}

	known, err := readEvidence(ctx, backend, req.Table, columns, changed)
	if err != nil {
		return nil, err
	}
	for i, rows := range changed {
		changes[i].Cause, changes[i].Detail = provenance.CauseOf(known.originOf(from, rows[0]), known.originOf(to, rows[1]))
	}
	return changes, nil
}

func measure(older, newer *big.Rat) (difference, percent db.Value) {
	change := new(big.Rat).Sub(newer, older)
	if older.Sign() == 0 {
		return numberValue(change), db.Value{IsNull: true}
	}
	share := new(big.Rat).Quo(change, new(big.Rat).Abs(older))
	return numberValue(change), fourDigits(share.Mul(share, big.NewRat(100, 1)))
}

func fourDigits(number *big.Rat) db.Value {
	nearest, _ := number.Float64()
	rounded, _ := new(big.Rat).SetString(strconv.FormatFloat(nearest, 'g', 4, 64))
	return numberValue(rounded)
}

func numberValue(number *big.Rat) db.Value {
	if number == nil {
		return db.Value{IsNull: true}
	}
	if number.IsInt() && number.Num().IsInt64() {
		return db.Value{Raw: number.Num().String()}
	}
	nearest, _ := number.Float64()
	if math.IsInf(nearest, 0) {
		return db.Value{IsNull: true}
	}
	value, _ := db.Render(nearest)
	return value
}

type cell struct {
	recordKey string
	field     string
}

func cellOf(row db.HistoryRow) cell {
	return cell{row.RecordKey, row.Field}
}

type tableState struct {
	run   int64
	wrote bool
	end   db.HistoryRow
	rows  []db.HistoryRow
	last  map[cell]db.HistoryRow
}

func stateAfter(ctx context.Context, backend db.Backend, table string, run int64, warn func(exitcode.Warning)) (tableState, error) {
	end, wrote, err := backend.LastRowOfRun(ctx, table, run)
	if err != nil {
		return tableState{}, err
	}
	if !wrote {
		if err := requireSuccessOf(ctx, backend, table, run); err != nil {
			return tableState{}, err
		}
		warn(exitcode.Warning{
			Code:    exitcode.CodeRunUnchanged,
			Message: exitcode.Say("run %d changed nothing in %s", run, exitcode.Public(table)),
			Context: exitcode.Say("it repeated the values that were there, or wrote to another table; it stands for %s as the runs before it left it", exitcode.Public(table)),
		})
	}
	rows, err := backend.HistoryAt(ctx, table, end)
	if err != nil {
		return tableState{}, err
	}
	state := tableState{run: run, wrote: wrote, rows: rows, last: make(map[cell]db.HistoryRow, len(rows))}
	for _, row := range rows {
		state.last[cellOf(row)] = row
		if row.ID == end {
			state.end = row
		}
	}
	return state, nil
}

func requireSuccessOf(ctx context.Context, backend db.Backend, table string, run int64) error {
	runs, err := backend.Runs(ctx, []int64{run})
	if err != nil {
		return err
	}
	info, found := runs[run]
	var message exitcode.Text
	switch {
	case !found:
		message = exitcode.Say("run %d is not a run of Scribo in this database", run)
	case !info.ExitCode.Valid:
		message = exitcode.Say("run %d did not end and wrote nothing to %s", run, exitcode.Public(table))
	case info.ExitCode.Int64 != exitcode.OK:
		message = exitcode.Say("run %d failed with exit %d and wrote nothing", run, info.ExitCode.Int64)
	default:
		return nil
	}
	return exitcode.New(exitcode.Data, exitcode.CodeRunNotFound, message, "scribo log shows the run_id behind each value")
}

func (s tableState) holds(edge db.RecordedEdge) (held, known bool) {
	switch {
	case edge.LastRow != 0:
		return edge.LastRow <= s.end.ID, true
	case !s.wrote:
		return edge.RunID <= s.run, true
	}
	return precedes(edge, s.end)
}

func precedes(edge db.RecordedEdge, row db.HistoryRow) (earlier, known bool) {
	if edge.LastRow != 0 {
		return edge.LastRow < row.ID, true
	}
	earlier = edge.RunID < row.RunID
	return earlier, edge.RecordedAt != row.ChangedAt && earlier == (edge.RecordedAt < row.ChangedAt)
}

type evidence struct {
	table     string
	versioned bool
	runs      map[int64]db.RunInfo
	edges     map[cell][]db.RecordedEdge
}

func readEvidence(ctx context.Context, backend db.Backend, table string, columns map[string]db.Column, changed [][2]db.HistoryRow) (evidence, error) {
	_, versioned := columns[db.VersionColumn]
	known := evidence{table: table, versioned: versioned, edges: map[cell][]db.RecordedEdge{}}
	var records []string
	var written []db.HistoryRow
	for _, rows := range changed {
		if len(records) == 0 || records[len(records)-1] != rows[0].RecordKey {
			records = append(records, rows[0].RecordKey)
		}
		written = append(written, rows[0], rows[1])
	}
	edges, err := backend.EdgeHistory(ctx, table, records)
	if err != nil {
		return evidence{}, err
	}
	for _, edge := range edges {
		of := cell{edge.RecordKey, edge.Field}
		known.edges[of] = append(known.edges[of], edge)
	}
	known.runs, err = backend.Runs(ctx, runIDs(written))
	return known, err
}

func (e evidence) originOf(state tableState, row db.HistoryRow) provenance.Origin {
	if row.Source == "reconciled" {
		return provenance.Origin{FoundBy: row.RunID}
	}
	var origin provenance.Origin
	var noInput, noVersion string
	origin.Inputs, noInput = e.inputsOf(state, row)
	origin.Version, noVersion = e.versionOf(state, row)
	for _, missing := range []string{noInput, noVersion} {
		if missing != "" {
			origin.Missing = append(origin.Missing, missing)
		}
	}
	return origin
}

func (e evidence) declared(run int64, word string) bool {
	return slices.Contains(e.runs[run].Declares, word)
}

func (e evidence) inputsOf(state tableState, row db.HistoryRow) (inputs []db.Input, missing string) {
	edges := e.edges[cellOf(row)]
	last, unsure := -1, -1
	for i, edge := range edges {
		held, known := state.holds(edge)
		if !known {
			unsure = i
		} else if held {
			last = i
		}
	}
	if unsure > last {
		return nil, fmt.Sprintf("the order of runs %d and %d is not known", edges[unsure].RunID, state.end.RunID)
	}
	if last < 0 {
		return nil, fmt.Sprintf("run %d recorded no input", row.RunID)
	}
	earlier, known := precedes(edges[last], row)
	if (earlier || !known) && !e.declared(row.RunID, db.DeclaresInputs) {
		return nil, fmt.Sprintf("run %d recorded no input", row.RunID)
	}
	for _, edge := range edges {
		if edge.RunID == edges[last].RunID {
			inputs = append(inputs, edge.Input)
		}
	}
	return inputs, ""
}

func (e evidence) versionOf(state tableState, row db.HistoryRow) (version, missing string) {
	last, found := state.last[cell{row.RecordKey, db.VersionColumn}]
	if !found {
		if version := keyVersion(row.RecordKey); version != "" {
			return version, ""
		}
		if !e.versioned {
			return "", fmt.Sprintf("%s has no %s column", e.table, db.VersionColumn)
		}
	}
	later := last.ID > row.ID
	speaker := row.RunID
	if later {
		speaker = last.RunID
	}
	nothing := fmt.Sprintf("run %d recorded no %s", speaker, db.VersionColumn)
	if last.New.IsNull || last.New.Raw == "" {
		return "", nothing
	}
	if !later && e.declared(row.RunID, db.DeclaresVersion) {
		return last.New.Raw, ""
	}
	if last.RunID != speaker {
		return "", nothing
	}
	if last.Source == "reconciled" {
		return "", fmt.Sprintf("%s was changed outside Scribo, found by run %d", db.VersionColumn, last.RunID)
	}
	return last.New.Raw, ""
}

func keyVersion(recordKey string) string {
	key, _ := history.ParseRecordKey(recordKey)
	return key[db.VersionColumn].Raw
}
