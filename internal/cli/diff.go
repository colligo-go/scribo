package cli

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/reader"
	"github.com/colligo-go/scribo/internal/validate"
	"github.com/spf13/cobra"
)

const diffExamples = `  # the run_id behind each value of a record
  scribo log --db study.db --table star_qc --key sample=S1

  # what changed between two imports, and why
  scribo diff --db study.db --table star_qc --run 3 --run 7

  # without the differences that are too small to matter
  scribo diff --db study.db --table star_qc --run 3 --run 7 \
      --tolerance uniquely_mapped_percent=0.01 --tolerance total_reads=1%

  # only what changed for no reason, as JSON Lines
  scribo diff --db study.db --table star_qc --run 3 --run 7 --format json | jq 'select(.cause == "none")'`

func newDiffCommand(options *globalOptions) *cobra.Command {
	var runs []int
	var tolerances []string
	var format string

	command := &cobra.Command{
		Use:   "diff --db DB --table T --run A --run B [--tolerance F=NUMBER[%]]... [--format tsv|json]",
		Short: "Show what changed in a table between two runs, and why",
		Long: `Compare a table as run A left it with the same table as run B left it. Each
line is a value that both have and that differs, with the difference, the
difference in percent of the value A left, and the cause:

  input    the inputs declared for it are not the same
  tool     its tool_version is not the same
  outside  it was changed outside Scribo
  none     the same inputs and the same tool_version gave another value
  unknown  what was declared is not enough to tell; detail says what is missing

input and tool come together, as input,tool, when both differ. none is only
said when both runs declared the same inputs and the same version: write with
--input and tool_version, or import with --module and --map-sample colligo.
The version of Scribo itself is never a cause. The run_id of scribo log is the
number of a run.

--tolerance leaves out the changes up to NUMBER, in the unit of the field, or
with % up to that part of the value A left. A value that became NULL, or came
from NULL, is always listed. A record or a field that only one of the two has
is not a change.

The exit status is 3, with nondeterministic_change, when a cause is none, and
0 otherwise. diff never writes to the database.`,
		Example: diffExamples,
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			request, err := parseDiff(options, runs, tolerances, format)
			if err != nil {
				return err
			}
			stderr := command.ErrOrStderr()
			changes, err := reader.Diff(command.Context(), sqlite.New(), request, func(warning exitcode.Warning) {
				fmt.Fprint(stderr, warning.Format())
			})
			if err != nil {
				return err
			}
			var buffer bytes.Buffer
			if format == "json" {
				err = writeDiffJSON(&buffer, changes)
			} else {
				err = writeDiffTSV(&buffer, changes)
			}
			if err != nil {
				return err
			}
			if err := writeOutput(command.OutOrStdout(), buffer.Bytes()); err != nil {
				return err
			}
			return nondeterministicError(changes)
		},
	}
	command.Flags().IntSliceVar(&runs, "run", nil, "run to compare; give it twice, first A and then B")
	command.Flags().StringArrayVar(&tolerances, "tolerance", nil, "FIELD=NUMBER or FIELD=NUMBER%: leave out the changes up to it; repeatable")
	command.Flags().StringVar(&format, "format", "tsv", "output format: tsv or json")
	return command
}

func parseDiff(options *globalOptions, runs []int, tolerances []string, format string) (reader.DiffRequest, error) {
	if err := requireGlobals(options, "diff"); err != nil {
		return reader.DiffRequest{}, err
	}
	if len(runs) != 2 {
		return reader.DiffRequest{}, usageFor("diff", "--run is given twice, once for each of the two runs to compare")
	}
	if runs[0] <= 0 || runs[1] <= 0 {
		return reader.DiffRequest{}, usageFor("diff", "--run %d and --run %d: a run id is greater than zero", runs[0], runs[1])
	}
	if runs[0] == runs[1] {
		return reader.DiffRequest{}, usageFor("diff", "run %d is given twice; compare it with another run", runs[0])
	}
	if format != "tsv" && format != "json" {
		return reader.DiffRequest{}, usageFor("diff", "--format must be tsv or json, not %q", format)
	}
	request := reader.DiffRequest{
		DB: options.db, Table: options.table, From: int64(runs[0]), To: int64(runs[1]),
		Tolerances: map[string]validate.Tolerance{}, BusyTimeout: options.busyTimeout,
	}
	for _, text := range tolerances {
		field, tolerance, err := validate.ParseTolerance(text)
		if err != nil {
			return reader.DiffRequest{}, err
		}
		if _, repeated := request.Tolerances[field]; repeated {
			return reader.DiffRequest{}, usageFor("diff", "%s has two --tolerance", field)
		}
		request.Tolerances[field] = tolerance
	}
	return request, nil
}

func nondeterministicError(changes []reader.Change) error {
	unexplained := 0
	for _, change := range changes {
		if change.Cause == provenance.CauseNone {
			unexplained++
		}
	}
	if unexplained == 0 {
		return nil
	}
	noun := "values"
	if unexplained == 1 {
		noun = "value"
	}
	return exitcode.New(exitcode.Data, exitcode.CodeNondeterministic,
		fmt.Sprintf("%d %s changed with the same input and the same %s", unexplained, noun, db.VersionColumn),
		"what made it does not always give the same result, or something nobody declared changed")
}

func writeDiffTSV(out *bytes.Buffer, changes []reader.Change) error {
	rows := make([][]db.Value, len(changes))
	for i, change := range changes {
		rows[i] = []db.Value{
			{Raw: change.RecordKey}, {Raw: change.Field}, change.Old, change.New, change.Difference, change.Percent, {Raw: change.Cause}, {Raw: change.Detail},
		}
	}
	return writeTSV(out, []string{"record_key", "field", "old", "new", "difference", "percent", "cause", "detail"}, rows)
}

type diffLine struct {
	RecordKey  json.RawMessage `json:"record_key"`
	Field      string          `json:"field"`
	Old        *string         `json:"old"`
	New        *string         `json:"new"`
	Difference *string         `json:"difference"`
	Percent    *string         `json:"percent"`
	Cause      string          `json:"cause"`
	Detail     string          `json:"detail"`
}

func writeDiffJSON(out *bytes.Buffer, changes []reader.Change) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	for _, change := range changes {
		err := encoder.Encode(diffLine{
			RecordKey: json.RawMessage(change.RecordKey), Field: change.Field, Old: jsonValue(change.Old), New: jsonValue(change.New),
			Difference: jsonValue(change.Difference), Percent: jsonValue(change.Percent), Cause: change.Cause, Detail: change.Detail,
		})
		if err != nil {
			return err
		}
	}
	return nil
}
