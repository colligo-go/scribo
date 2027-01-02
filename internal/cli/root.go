package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type handler func(*cobra.Command, []string) error

type globalOptions struct {
	db      string
	table   string
	debug   bool
	open    db.OpenOptions
	backend db.Backend
}

func newRootCommand() (*cobra.Command, *globalOptions) {
	options := &globalOptions{backend: sqlite.New()}
	root := &cobra.Command{
		Use:           "scribo",
		Short:         "Ledger of pipeline results: values per sample, with provenance and staleness",
		Args:          cobra.NoArgs,
		Version:       versionText(),
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRun: func(command *cobra.Command, _ []string) {
			if options.debug {
				options.open.Trace = statementsTo(command.ErrOrStderr())
			}
		},
		RunE: func(command *cobra.Command, _ []string) error {
			return command.Help()
		},
	}
	root.PersistentFlags().StringVar(&options.db, "db", "", "path of the SQLite database file")
	root.PersistentFlags().StringVar(&options.table, "table", "", "name of the data table")
	root.PersistentFlags().IntVar(&options.open.BusyTimeout, "busy-timeout", 5000, "milliseconds to wait for a lock held by another process")
	root.PersistentFlags().BoolVar(&options.open.Restricted, "restricted", false, "treat the study as restricted, also when it is recorded as public")
	root.PersistentFlags().BoolVar(&options.open.AllowSyncedPath, "allow-synced-path", false, "accept a restricted study in a folder that is copied to a cloud")
	root.PersistentFlags().BoolVar(&options.open.AllowInsecurePermissions, "allow-insecure-permissions", false, "accept a restricted study that others may read or change")
	root.PersistentFlags().BoolVar(&options.debug, "debug", false, "write each SQL statement and its time to stderr, without the values")
	root.AddCommand(newUpsertCommand(options))
	root.AddCommand(newLogCommand(options))
	root.AddCommand(newQueryCommand(options))
	root.AddCommand(newExportCommand(options))
	root.AddCommand(newStaleCommand(options))
	root.AddCommand(newDiffCommand(options))
	root.AddCommand(newOutliersCommand(options))
	root.AddCommand(newSchemaCommand(options))
	root.AddCommand(newIngestCommand(options))
	root.AddCommand(newExitCodesTopic())
	root.SetVersionTemplate("scribo {{.Version}}\n")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError(err)
	})
	return root, options
}

func Execute(ctx context.Context) int {
	root, options := newRootCommand()
	err := execute(ctx, root, os.Args[1:])
	if err == nil {
		return exitcode.OK
	}
	options.readUnparsed(os.Args[1:])
	fmt.Fprint(root.ErrOrStderr(), err.Format(options.messages(ctx)))
	return err.Status
}

func execute(ctx context.Context, root *cobra.Command, args []string) *exitcode.Error {
	typeHandlerErrors(root)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return nil
	}
	var domain *exitcode.Error
	if errors.As(err, &domain) {
		return domain
	}
	return usageError(err)
}

func typeHandlerErrors(command *cobra.Command) {
	if command.RunE != nil {
		command.RunE = typed(command.RunE)
	}
	for _, child := range command.Commands() {
		typeHandlerErrors(child)
	}
}

func typed(run handler) handler {
	return func(command *cobra.Command, args []string) error {
		err := run(command, args)
		if err == nil {
			return nil
		}
		var domain *exitcode.Error
		if errors.As(err, &domain) {
			return domain
		}
		return exitcode.New(exitcode.System, exitcode.CodeInternal, exitcode.Say("%v", err), "an error Scribo did not classify: this is a bug, please report it")
	}
}

func usageError(err error) *exitcode.Error {
	return exitcode.New(exitcode.Usage, exitcode.CodeUsage, exitcode.Say("%s", commandLine(err)), "run 'scribo --help' for usage")
}

func commandLine(err error) exitcode.Reported {
	said := exitcode.Reported{Text: err.Error()}
	var missing *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	var unknown *pflag.NotExistError
	switch {
	case errors.As(err, &missing):
		said.Public = exitcode.Public("flag needs an argument: --" + missing.GetFlag().Name)
	case errors.As(err, &invalid):
		said.Public = exitcode.Public("invalid argument " + exitcode.Redacted + " for --" + invalid.GetFlag().Name)
	case errors.As(err, &unknown):
		said.Public = "unknown flag: " + exitcode.Redacted
	case strings.HasPrefix(said.Text, "unknown command "):
		said.Public = "unknown command " + exitcode.Redacted
	case strings.HasPrefix(said.Text, "accepts "), strings.HasPrefix(said.Text, "required flag(s) "), strings.HasPrefix(said.Text, "if any flags in the group "):
		said.Public = exitcode.Public(said.Text)
	}
	return said
}
