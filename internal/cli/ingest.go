package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/multiqc"
	"github.com/colligo-go/scribo/internal/schema"
	"github.com/colligo-go/scribo/internal/writer"
	"github.com/spf13/cobra"
)

const ingestMultiQCExamples = `  # the General Statistics, into a table made by scribo schema
  scribo schema --from-multiqc multiqc_data.json --table qc | sqlite3 study.db
  scribo ingest multiqc --db study.db --table qc multiqc_data.json

  # every per-sample field of fastp, with the fastp version
  scribo schema --from-multiqc multiqc_data.json --table fastp_qc --module fastp | sqlite3 study.db
  scribo ingest multiqc --db study.db --table fastp_qc --module fastp multiqc_data.json

  # the samples of a Colligo study, linked to their FASTQs
  scribo ingest multiqc --db study.db --table fastp_qc --module fastp --map-sample colligo multiqc_data.json`

const regenerateHint = "regenerate the table with scribo schema or add the columns with ALTER TABLE"

func newIngestCommand(options *globalOptions) *cobra.Command {
	command := &cobra.Command{
		Use:   "ingest",
		Short: "Import the results of another tool",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}
	command.AddCommand(newIngestMultiQCCommand(options))
	command.AddCommand(newIngestSomalierCommand(options))
	command.AddCommand(newIngestNGSCheckMateCommand(options))
	return command
}

func newIngestMultiQCCommand(options *globalOptions) *cobra.Command {
	var module, toolVersion string
	var chosenRules writer.Rules
	mapSample := "as-is"

	command := &cobra.Command{
		Use:   "multiqc --db DB --table T FILE [--module NAME [--tool-version V]] [--map-sample colligo|as-is]",
		Short: "Write the per-sample metrics of a MultiQC report, in one transaction",
		Long: `Write the per-sample metrics of multiqc_data.json to an existing table, one
record per sample keyed by the MultiQC sample name, verbatim. Every sample is
written in one transaction and one run: an error on any sample writes
nothing, and names the sample and the metric. Two samples that are the same
record of the table are an error too.

Without --module it writes the General Statistics, as columns named
<module>.<metric>; with --module NAME, every per-sample field of that module,
plus tool_version. Read the table from scribo schema: every metric of the
report must be a column of the table, and the table must have
UNIQUE ("sample"). Columns of the table that the report does not have, and
samples of the table that it does not list, are left as they are. Nothing is
printed on success; warnings go to stderr.

The tool_version of a sample is the one its data records; without one, the
one in multiqc_software_versions.txt, which MultiQC writes beside
multiqc_data.json, when it has a single version of the tool; without that,
--tool-version. A version given that the report contradicts is an error. When
none of them has it, tool_version is NULL, with a warning, so that a new
value never stands beside the version that made the one before.

With --map-sample colligo each sample name must be the accession or the id of
a sample of the Colligo study in the same database, and the FASTQs Colligo
holds for it are kept as the inputs of its values, as upsert --input does. A
name that is not in the study refuses the whole report, and so does a FASTQ
newer than the report, which cannot have been made from it.

The rules of scribo.rules.toml are checked on every sample; one value that
breaks a rule refuses the whole report, and every such value is named.`,
		Example: ingestMultiQCExamples,
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if err := requireGlobals(options, "ingest multiqc"); err != nil {
				return err
			}
			if command.Flags().Changed("module") && module == "" {
				return usageFor("ingest multiqc", "--module needs a module name")
			}
			if command.Flags().Changed("tool-version") {
				if module == "" {
					return usageFor("ingest multiqc", "--tool-version is for --module, which is missing")
				}
				if toolVersion == "" {
					return usageFor("ingest multiqc", "--tool-version needs a version")
				}
			}
			if err := requireRulesPath(command, "ingest multiqc", chosenRules); err != nil {
				return err
			}
			if mapSample != "as-is" && mapSample != "colligo" {
				return usageFor("ingest multiqc", "--map-sample must be colligo or as-is, not %q", mapSample)
			}
			report, err := readReport(args[0])
			if err != nil {
				return err
			}
			table, err := multiqcTable(report, module)
			if err != nil {
				return err
			}
			var unversioned *exitcode.Warning
			if module != "" {
				if unversioned, err = completeVersions(table, args[0], module, toolVersion); err != nil {
					return err
				}
			}

			stderr := command.ErrOrStderr()
			warn := func(warning exitcode.Warning) { fmt.Fprint(stderr, warning.Format()) }
			batch := writer.Batch{
				DB:          options.db,
				Table:       options.table,
				Records:     ingestRecords(table, module != ""),
				Rules:       chosenRules,
				Mode:        db.ModeUpsert,
				BusyTimeout: options.busyTimeout,
				Run:         runMeta(argvShape(command, args), ""),
				ColumnsHint: regenerateHint,
			}
			if mapSample == "colligo" {
				info, err := os.Stat(args[0])
				if err != nil {
					return inputError(err, args[0])
				}
				batch.SampleField, batch.MadeAt = schema.SampleColumn, info.ModTime()
			}
			if err := writer.UpsertMany(command.Context(), sqlite.New(), batch, warn); err != nil {
				return err
			}
			if len(table.Skipped) > 0 {
				warn(exitcode.Warning{
					Code:    exitcode.CodeMetricsSkipped,
					Message: fmt.Sprintf("%s: %d metrics left out: %s", options.table, len(table.Skipped), strings.Join(table.Skipped, ", ")),
					Context: "their values are objects or lists, which have no column",
				})
			}
			if unversioned != nil {
				warn(*unversioned)
			}
			return nil
		},
	}
	command.Flags().StringVar(&module, "module", "", "MultiQC module whose per-sample data is written, such as fastp")
	command.Flags().StringVar(&toolVersion, "tool-version", "", "version of the tool of --module, when the report does not record it")
	command.Flags().StringVar(&mapSample, "map-sample", mapSample, "colligo: every sample is one of the Colligo study, and its FASTQs are the inputs; as-is: the names of the report")
	addRulesFlags(command, &chosenRules)
	return command
}

func ingestRecords(table multiqc.Table, withVersion bool) []writer.Record {
	samples := table.Samples()
	records := make([]writer.Record, len(samples))
	for i, sample := range samples {
		values := db.Values{}
		for column, text := range table.Rows[sample] {
			values[column] = db.Value{Raw: text}
		}
		if withVersion {
			version := table.Versions[sample]
			values[db.VersionColumn] = db.Value{Raw: version, IsNull: version == ""}
		}
		records[i] = writer.Record{
			Key:    db.Key{schema.SampleColumn: db.Value{Raw: sample}},
			Values: values,
			Name:   sample,
		}
	}
	return records
}
