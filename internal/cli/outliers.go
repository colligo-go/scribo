package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/reader"
	"github.com/colligo-go/scribo/internal/writer"
	"github.com/spf13/cobra"
)

const outliersExamples = `  # the samples whose alignment rate is far from the others
  scribo outliers --db study.db --table star_qc --field uniquely_mapped_percent

  # each tissue compared with itself
  scribo outliers --db study.db --table star_qc --field uniquely_mapped_percent --group-by tissue

  # mark the FASTQs of the ones far beyond doubt as suspect, for colligo status
  scribo outliers --db study.db --table star_qc --field uniquely_mapped_percent --z 7 --signal`

type outliersFlags struct {
	field   string
	groupBy string
	z       string
	signal  bool
	format  string
}

func newOutliersCommand(options *globalOptions) *cobra.Command {
	flags := &outliersFlags{}

	command := &cobra.Command{
		Use:   "outliers --db DB --table T --field F [--group-by COLUMN] [--z NUMBER] [--signal] [--format tsv|json]",
		Short: "List the records whose value is far from the others",
		Long: `List the records whose value of a numeric field is far from the values of the
others, all of them or those with the same --group-by. The distance is
z = 0.6745 * (value - median) / mad, where mad is the median of the distances
to the median: one bad sample moves neither, as it would move a mean.

A value is an outlier when z, without its sign, is greater than --z. A good
sample can be on the list: about one group in ten has a value beyond 3.5 with
nothing wrong in it. Beyond 7 it is fewer than one in 60.

A group with fewer than 8 values, or with the same value in more than half of
them, is not evaluated, with a not_evaluated warning. NULL is not a value.

--signal marks the FASTQs behind each outlier as suspect, for colligo status
to show. It needs the database of a Colligo study that is not restricted, and
the value must be linked to its FASTQs, by --input or --map-sample colligo.
A mark warns and blocks nothing, and it cannot be taken back: look at the
list without --signal first.

The exit status is 0 with or without outliers. Without --signal, outliers
never writes to the database.`,
		Example: outliersExamples,
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			request, err := parseOutliers(command, options, flags)
			if err != nil {
				return err
			}
			stderr := command.ErrOrStderr()
			warn := func(warning exitcode.Warning) { fmt.Fprint(stderr, warning.Format()) }
			result, err := reader.Outliers(command.Context(), sqlite.New(), request, warn)
			if err != nil {
				return err
			}
			if len(result.Signals) > 0 {
				err := writer.Signal(command.Context(), sqlite.New(), writer.SignalRequest{
					DB: options.db, Signals: result.Signals, BusyTimeout: options.busyTimeout, Run: runMeta(argvShape(command, args), ""),
				}, warn)
				if err != nil {
					return err
				}
			}
			var buffer bytes.Buffer
			if flags.format == "json" {
				err = writeOutliersJSON(&buffer, flags.field, result.Outliers)
			} else {
				err = writeOutliersTSV(&buffer, flags.field, result.Outliers)
			}
			if err != nil {
				return err
			}
			return writeOutput(command.OutOrStdout(), buffer.Bytes())
		},
	}
	command.Flags().StringVar(&flags.field, "field", "", "numeric field to look at")
	command.Flags().StringVar(&flags.groupBy, "group-by", "", "column whose equal values make a group (default the whole table)")
	command.Flags().StringVar(&flags.z, "z", "3.5", "distance beyond which a value is an outlier")
	command.Flags().BoolVar(&flags.signal, "signal", false, "mark the FASTQs behind each outlier as suspect")
	command.Flags().StringVar(&flags.format, "format", "tsv", "output format: tsv or json")
	return command
}

func parseOutliers(command *cobra.Command, options *globalOptions, flags *outliersFlags) (reader.OutliersRequest, error) {
	if err := requireGlobals(options, "outliers"); err != nil {
		return reader.OutliersRequest{}, err
	}
	if flags.field == "" {
		return reader.OutliersRequest{}, usageFor("outliers", "--field is required")
	}
	if command.Flags().Changed("group-by") && flags.groupBy == "" {
		return reader.OutliersRequest{}, usageFor("outliers", "--group-by needs a column")
	}
	limit, isNumber := db.Number(db.Value{Raw: flags.z})
	if !isNumber || limit.Sign() <= 0 {
		return reader.OutliersRequest{}, usageFor("outliers", "--z must be a number greater than zero, not %q", flags.z)
	}
	if flags.format != "tsv" && flags.format != "json" {
		return reader.OutliersRequest{}, usageFor("outliers", "--format must be tsv or json, not %q", flags.format)
	}
	return reader.OutliersRequest{
		DB: options.db, Table: options.table, Field: flags.field, GroupBy: flags.groupBy, Limit: limit,
		Signals: flags.signal, BusyTimeout: options.busyTimeout,
	}, nil
}

func writeOutliersTSV(out *bytes.Buffer, field string, outliers []reader.Outlier) error {
	rows := make([][]db.Value, len(outliers))
	for i, outlier := range outliers {
		rows[i] = []db.Value{
			{Raw: outlier.Key}, {Raw: field}, outlier.Value, outlier.Group, {Raw: strconv.Itoa(outlier.GroupSize)}, outlier.Median, outlier.Deviation, outlier.Score,
		}
	}
	return writeTSV(out, []string{"record_key", "field", "value", "group", "group_size", "median", "mad", "z"}, rows)
}

type outlierLine struct {
	RecordKey json.RawMessage `json:"record_key"`
	Field     string          `json:"field"`
	Value     *string         `json:"value"`
	Group     *string         `json:"group"`
	GroupSize int             `json:"group_size"`
	Median    *string         `json:"median"`
	Deviation *string         `json:"mad"`
	Score     *string         `json:"z"`
}

func writeOutliersJSON(out *bytes.Buffer, field string, outliers []reader.Outlier) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	for _, outlier := range outliers {
		err := encoder.Encode(outlierLine{
			RecordKey: json.RawMessage(outlier.Key), Field: field, Value: jsonValue(outlier.Value), Group: jsonValue(outlier.Group),
			GroupSize: outlier.GroupSize, Median: jsonValue(outlier.Median), Deviation: jsonValue(outlier.Deviation), Score: jsonValue(outlier.Score),
		})
		if err != nil {
			return err
		}
	}
	return nil
}
