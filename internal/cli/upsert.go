package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/format"
	"github.com/colligo-go/scribo/internal/schema"
	"github.com/colligo-go/scribo/internal/writer"
	"github.com/spf13/cobra"
)

const upsertExamples = `  # a new record: the key says which one, the arguments are the values
  scribo upsert --db study.db --table rnaseq_qc \
      --key sample=S1 --key replicate=1 Alignment_Rate=94.3 Mapped_Reads=12

  # the record of a sample of the Colligo study kept in the same database
  scribo upsert --db study.db --table rnaseq_qc \
      --sample SRR0000001 Mapped_Reads=12

  # say what the values were made from: the BAM, and for one of them a table too
  scribo upsert --db study.db --table rnaseq_qc --sample SRR0000001 \
      Mapped_Reads=12 Assigned_Reads=9 --input star/SRR0000001.bam \
      --input-field Assigned_Reads --input genes.gtf

  # a real NULL; FIELD=null would store the text "null"
  scribo upsert --db study.db --table rnaseq_qc \
      --key sample=S1 --key replicate=1 --null note

  # fix a record that must already exist, and fail if it does not
  scribo upsert --db study.db --table rnaseq_qc --update-only \
      --key sample=S1 --key replicate=1 Mapped_Reads=13

  # see what a write would change, without writing anything
  scribo upsert --db study.db --table rnaseq_qc --dry-run \
      --key sample=S1 --key replicate=1 Alignment_Rate=95.1`

type upsertFlags struct {
	keys, nulls            []string
	sample                 string
	inputs                 []declaration
	rules                  writer.Rules
	insertOnly, updateOnly bool
}

func newUpsertCommand(options *globalOptions) *cobra.Command {
	var flags upsertFlags
	var dryRun bool
	var outputFormat string

	command := &cobra.Command{
		Use:   "upsert --db DB --table T {--key K=V | --sample S}... [FIELD=VALUE]... [--null FIELD]... [--input PATH]...",
		Short: "Write values to one record and record what changed",
		Long: `Write values to the record the --key flags name, creating it if it does not exist.
--sample S gives the key field sample: S is the accession or the id of a sample
of the Colligo study in the same database, and the record gets the accession.

Each FIELD=VALUE argument is split at the first "=", so note=a=b stores "a=b".
FIELD=null stores the text "null"; a real NULL is --null FIELD. Values for a
numeric column must be decimal numbers. Only the fields whose stored value
really changes get a row in {table}_history; writing the same value again
writes nothing there. The table must already exist and the key fields must
be exactly one of its unique keys, always the same one. Nothing is printed
on success.

--input names a file the values were made from, and --input-result another
record, as TABLE:FIELD=VALUE or TABLE:[["FIELD","VALUE"],...] for a composite
key. They are kept for every field written; after --input-field F, for F
only. They replace the inputs those fields had, and a write without them
leaves the inputs as they are. A file Colligo verified and that has not
changed is not read again; any other is read whole, with a warning.

The rules of scribo.rules.toml are checked on the record as it would be left.
A value that breaks one, such as more reads mapped than the FASTQs hold,
refuses the whole write, and its inputs are marked suspect for Colligo.

--dry-run does everything up to the write inside a transaction that is
rolled back, and prints the changes the write would record, one per line:
first the changes found made outside Scribo (source reconciled), then its
own (source scribo). It writes nothing at all: no tool_runs row, no
{table}_history created. --format json prints one object per line.`,
		Example: upsertExamples,
		Args:    cobra.ArbitraryArgs,
		RunE: func(command *cobra.Command, args []string) error {
			if command.Flags().Changed("sample") {
				if flags.sample == "" {
					return usageFor("upsert", "--sample needs an accession or an id")
				}
				flags.keys = append(flags.keys, schema.SampleColumn+"="+flags.sample)
			}
			if err := requireRulesPath(command, "upsert", flags.rules); err != nil {
				return err
			}
			request, err := parseUpsert(options, flags, args)
			if err != nil {
				return err
			}
			if command.Flags().Changed("format") && !dryRun {
				return usageFor("upsert", "--format applies to --dry-run only")
			}
			if outputFormat != "tsv" && outputFormat != "json" {
				return usageFor("upsert", "--format must be tsv or json, not %q", outputFormat)
			}
			request.Run = runMeta(argvShape(command, args), "")
			stderr := command.ErrOrStderr()
			warn := func(warning exitcode.Warning) { fmt.Fprint(stderr, warning.Format()) }
			if dryRun {
				changes, err := writer.DryRun(command.Context(), sqlite.New(), request, warn)
				if err != nil {
					return err
				}
				return writeDryRun(command.OutOrStdout(), changes, outputFormat)
			}
			return writer.Upsert(command.Context(), sqlite.New(), request, warn)
		},
	}
	command.Flags().StringArrayVar(&flags.keys, "key", nil, "FIELD=VALUE naming the record; repeat for a composite key")
	command.Flags().StringVar(&flags.sample, "sample", "", "accession or id of a sample of the Colligo study; gives the key field sample")
	command.Flags().StringArrayVar(&flags.nulls, "null", nil, "FIELD to set to a real NULL; repeatable")
	command.Flags().Var(declarationFlag{"input", &flags.inputs}, "input", "file the values were made from; repeatable")
	command.Flags().Var(declarationFlag{"input-result", &flags.inputs}, "input-result", "TABLE:FIELD=VALUE, a record the values were made from; repeatable")
	command.Flags().Var(declarationFlag{"input-field", &flags.inputs}, "input-field", "FIELD the inputs after this flag belong to, instead of every field; repeatable")
	addRulesFlags(command, &flags.rules)
	command.Flags().BoolVar(&flags.insertOnly, "insert-only", false, "fail with key_already_exists if the record exists")
	command.Flags().BoolVar(&flags.updateOnly, "update-only", false, "fail with key_not_found if the record does not exist")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "print the changes the write would record, and write nothing")
	command.Flags().StringVar(&outputFormat, "format", "tsv", "output of --dry-run: tsv or json")
	command.MarkFlagsMutuallyExclusive("insert-only", "update-only")
	return command
}

func parseUpsert(options *globalOptions, flags upsertFlags, args []string) (writer.Request, error) {
	if err := requireGlobals(options, "upsert"); err != nil {
		return writer.Request{}, err
	}
	if len(flags.keys) == 0 && len(args) > 0 {
		return writer.Request{}, missingKeyHint(args[0])
	}
	key, err := parseKeys(flags.keys, "upsert")
	if err != nil {
		return writer.Request{}, err
	}

	values := db.Values{}
	for _, text := range args {
		name, value, ok := splitAssignment(text)
		if !ok {
			return writer.Request{}, usageFor("upsert", "%q must be FIELD=VALUE", text)
		}
		if name == "" {
			return writer.Request{}, usageFor("upsert", "%q has an empty field name", text)
		}
		if err := addField(values, key, name, db.Value{Raw: value}); err != nil {
			return writer.Request{}, err
		}
	}
	for _, name := range flags.nulls {
		if name == "" {
			return writer.Request{}, usageFor("upsert", "--null needs a field name")
		}
		if err := addField(values, key, name, db.Value{IsNull: true}); err != nil {
			return writer.Request{}, err
		}
	}
	if len(values) == 0 {
		return writer.Request{}, usageFor("upsert", "nothing to write: give FIELD=VALUE arguments or --null FIELD")
	}
	inputs, err := parseInputs(flags.inputs, values)
	if err != nil {
		return writer.Request{}, err
	}

	mode := db.ModeUpsert
	switch {
	case flags.insertOnly:
		mode = db.ModeInsertOnly
	case flags.updateOnly:
		mode = db.ModeUpdateOnly
	}
	sampleField := ""
	if flags.sample != "" {
		sampleField = schema.SampleColumn
	}
	return writer.Request{
		DB:          options.db,
		Table:       options.table,
		Key:         key,
		SampleField: sampleField,
		Values:      values,
		Inputs:      inputs,
		Rules:       flags.rules,
		Mode:        mode,
		BusyTimeout: options.busyTimeout,
	}, nil
}

func addField(values db.Values, key db.Key, name string, value db.Value) error {
	if _, isKey := key[name]; isKey {
		return usageFor("upsert", "field %q is a key field and cannot also be written", name)
	}
	if _, repeated := values[name]; repeated {
		return usageFor("upsert", "field %q is given more than once", name)
	}
	values[name] = value
	return nil
}

func missingKeyHint(first string) *exitcode.Error {
	example := "sample=S1"
	if name, _, ok := splitAssignment(first); ok && name != "" {
		example = first
	}
	return exitcode.New(exitcode.Usage, exitcode.CodeUsage, "--key is required",
		"the record key goes in --key, for example --key "+example)
}

type dryRunLine struct {
	Source string  `json:"source"`
	Field  string  `json:"field"`
	Old    *string `json:"old"`
	New    *string `json:"new"`
}

func sourceName(source db.HistorySource) string {
	if source == db.SourceReconciled {
		return "reconciled"
	}
	return "scribo"
}

func writeDryRun(out io.Writer, changes []writer.Change, name string) error {
	var buffer bytes.Buffer
	if name == "json" {
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		for _, change := range changes {
			line := dryRunLine{Source: sourceName(change.Source), Field: change.Field, Old: jsonValue(change.OldValue), New: jsonValue(change.NewValue)}
			if err := encoder.Encode(line); err != nil {
				return err
			}
		}
	} else {
		buffer.WriteString("source\tfield\told_value\told_is_null\tnew_value\tnew_is_null\n")
		for _, change := range changes {
			oldValue, oldIsNull := tsvCell(change.OldValue)
			newValue, newIsNull := tsvCell(change.NewValue)
			cells := []string{sourceName(change.Source), format.Escape(change.Field), oldValue, oldIsNull, newValue, newIsNull}
			buffer.WriteString(strings.Join(cells, "\t") + "\n")
		}
	}
	return writeOutput(out, buffer.Bytes())
}
