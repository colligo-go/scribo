package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/format"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/colligo-go/scribo/internal/reader"
	"github.com/colligo-go/scribo/internal/samplesheet"
	"github.com/spf13/cobra"
)

const staleExamples = `  # every record that no longer holds, and why
  scribo stale --db study.db

  # one table, as JSON Lines
  scribo stale --db study.db --table rnaseq_qc --format json | jq .reason

  # the samples to run again, as the input of nf-core/rnaseq
  scribo stale --db study.db --samplesheet again.csv --template nfcore-rnaseq`

type staleFlags struct {
	format      string
	samplesheet string
	template    string
	overwrite   bool
}

func newStaleCommand(options *globalOptions) *cobra.Command {
	flags := &staleFlags{}

	command := &cobra.Command{
		Use:   "stale --db DB [--table T] [--format tsv|json] [--samplesheet PATH --template nfcore-rnaseq [--overwrite]]",
		Short: "List the records that no longer hold, and why",
		Long: `List the records whose inputs no longer hold: a file that Colligo marked
stale, invalid or superseded, a sample its source withdrew, a failed identity
check, a result that changed after it was used, through Scribo or not, or a
result that is itself stale. A record stops being listed when it is written
again with inputs that hold. It needs the database of a Colligo study.

Each line is a record and one cause, with the fields it reaches and the path
from the record to what changed. A record that declared no input is never
listed, since nothing says what it came from; query --with-staleness shows it
with a NULL _stale.

--samplesheet writes a samplesheet with every current FASTQ of the samples to
run again, with absolute paths and strandedness auto. A sample whose FASTQs
would leave its results stale is left out, with a sheet_incomplete
warning that says why. Without a sample to run, the file has only its header.

The exit status is 3, with stale_results, when something is stale, and 0 when
nothing is. stale never writes to the database.`,
		Example: staleExamples,
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if err := checkStale(command, options, flags); err != nil {
				return err
			}
			stderr := command.ErrOrStderr()
			request := reader.StaleRequest{
				DB: options.db, Table: options.table, Samplesheet: flags.samplesheet != "", BusyTimeout: options.busyTimeout,
			}
			result, err := reader.Stale(command.Context(), sqlite.New(), request, func(warning exitcode.Warning) {
				fmt.Fprint(stderr, warning.Format())
			})
			if err != nil {
				return err
			}
			if flags.samplesheet != "" {
				if err := writeSamplesheet(flags.samplesheet, options.db, result.Lines); err != nil {
					return err
				}
			}
			var buffer bytes.Buffer
			if flags.format == "json" {
				err = writeStaleJSON(&buffer, result.Records)
			} else {
				err = writeStaleTSV(&buffer, result.Records)
			}
			if err != nil {
				return err
			}
			if err := writeOutput(command.OutOrStdout(), buffer.Bytes()); err != nil {
				return err
			}
			return staleError(len(result.Records))
		},
	}
	command.Flags().StringVar(&flags.format, "format", "tsv", "output format: tsv or json")
	command.Flags().StringVar(&flags.samplesheet, "samplesheet", "", "file to write with the samples to run again; needs --template")
	command.Flags().StringVar(&flags.template, "template", "", "the pipeline the samplesheet is for: "+samplesheet.Rnaseq)
	command.Flags().BoolVar(&flags.overwrite, "overwrite", false, "replace --samplesheet when it exists")
	return command
}

func checkStale(command *cobra.Command, options *globalOptions, flags *staleFlags) error {
	if err := requireDatabase(options, "stale"); err != nil {
		return err
	}
	if command.Flags().Changed("table") && options.table == "" {
		return usageFor("stale", "--table needs a name")
	}
	if flags.format != "tsv" && flags.format != "json" {
		return usageFor("stale", "--format must be tsv or json, not %q", flags.format)
	}
	if !command.Flags().Changed("samplesheet") {
		if command.Flags().Changed("template") || flags.overwrite {
			return usageFor("stale", "--template and --overwrite are for --samplesheet, which is missing")
		}
		return nil
	}
	if flags.samplesheet == "" {
		return usageFor("stale", "--samplesheet needs a path")
	}
	if flags.template != samplesheet.Rnaseq {
		return usageFor("stale", "--samplesheet needs --template %s, not %q", samplesheet.Rnaseq, flags.template)
	}
	if flags.overwrite {
		return nil
	}
	return refuseExisting(flags.samplesheet)
}

func staleError(records int) error {
	const context = "run what made them again and write the results with their inputs"
	switch records {
	case 0:
		return nil
	case 1:
		return exitcode.New(exitcode.Data, exitcode.CodeStaleResults, "1 record is stale", context)
	}
	return exitcode.New(exitcode.Data, exitcode.CodeStaleResults, fmt.Sprintf("%d records are stale", records), context)
}

func writeSamplesheet(path, database string, lines []samplesheet.Line) error {
	directory, err := filepath.Abs(filepath.Dir(database))
	if err != nil {
		return outputError(err, path)
	}
	var buffer bytes.Buffer
	if err := samplesheet.WriteRnaseq(&buffer, directory, lines); err != nil {
		return err
	}
	return writeFileAtomic(path, buffer.Bytes())
}

func writeStaleTSV(out *bytes.Buffer, records []reader.StaleRecord) error {
	var rows [][]db.Value
	for _, record := range records {
		for _, finding := range record.Findings {
			rows = append(rows, []db.Value{
				{Raw: record.Table}, {Raw: record.Key}, {Raw: strings.Join(finding.Fields, ",")}, {Raw: finding.Reason}, {Raw: pathText(finding)},
			})
		}
	}
	return format.TSV(out, []string{"table", "record_key", "fields", "reason", "path"}, rows)
}

func pathText(finding provenance.Finding) string {
	var nodes []string
	for _, record := range finding.Via {
		nodes = append(nodes, record.Table+":"+record.Key)
	}
	if finding.File.Path != "" {
		nodes = append(nodes, finding.File.Path)
	} else if finding.File.Root != "" {
		nodes = append(nodes, finding.File.Root)
	}
	if finding.Reason == db.ReasonSampleWithdrawn {
		nodes = append(nodes, finding.File.Accession)
	}
	return strings.Join(nodes, " → ")
}

type staleLine struct {
	Table     string          `json:"table"`
	RecordKey json.RawMessage `json:"record_key"`
	Fields    []string        `json:"fields"`
	Reason    string          `json:"reason"`
	Path      []staleNode     `json:"path"`
}

type staleNode struct {
	Table     string          `json:"table,omitempty"`
	RecordKey json.RawMessage `json:"record_key,omitempty"`
	File      string          `json:"file,omitempty"`
	Root      string          `json:"root,omitempty"`
	Accession string          `json:"accession,omitempty"`
}

func writeStaleJSON(out *bytes.Buffer, records []reader.StaleRecord) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	for _, record := range records {
		for _, finding := range record.Findings {
			line := staleLine{
				Table: record.Table, RecordKey: json.RawMessage(record.Key),
				Fields: append([]string{}, finding.Fields...), Reason: finding.Reason,
			}
			for _, used := range finding.Via {
				line.Path = append(line.Path, staleNode{Table: used.Table, RecordKey: json.RawMessage(used.Key)})
			}
			if finding.File.Root != "" {
				line.Path = append(line.Path, staleNode{File: finding.File.Path, Root: finding.File.Root})
			}
			if finding.Reason == db.ReasonSampleWithdrawn {
				line.Path = append(line.Path, staleNode{Accession: finding.File.Accession})
			}
			if err := encoder.Encode(line); err != nil {
				return err
			}
		}
	}
	return nil
}
