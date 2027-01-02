package cli

import (
	"fmt"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/rules"
	"github.com/colligo-go/scribo/internal/writer"
	"github.com/spf13/cobra"
)

func usageFor(command string, format exitcode.Public, args ...any) *exitcode.Error {
	return exitcode.New(exitcode.Usage, exitcode.CodeUsage,
		exitcode.Say(format, args...), exitcode.Public("run 'scribo "+command+" --help' for usage"))
}

func warnings(command *cobra.Command) func(exitcode.Warning) {
	stderr := command.ErrOrStderr()
	return func(warning exitcode.Warning) { fmt.Fprint(stderr, warning.Format(exitcode.Text.Shown)) }
}

func splitAssignment(text string) (string, string, bool) {
	return strings.Cut(text, "=")
}

func requireGlobals(options *globalOptions, command string) error {
	if err := requireDatabase(options, command); err != nil {
		return err
	}
	if options.table == "" {
		return usageFor(command, "--table is required")
	}
	return nil
}

func requireDatabase(options *globalOptions, command string) error {
	if options.db == "" {
		return usageFor(command, "--db is required")
	}
	if options.busyTimeout <= 0 {
		return usageFor(command, "--busy-timeout must be greater than zero")
	}
	return nil
}

func parseKeys(texts []string, command string) (db.Key, error) {
	key := db.Key{}
	for _, text := range texts {
		name, value, ok := splitAssignment(text)
		if !ok || name == "" {
			return nil, usageFor(command, "--key %q must be FIELD=VALUE", text)
		}
		if _, repeated := key[name]; repeated {
			return nil, usageFor(command, "key field %q is given twice", name)
		}
		key[name] = db.Value{Raw: value}
	}
	if len(key) == 0 {
		return nil, usageFor(command, "--key is required")
	}
	return key, nil
}

func addRulesFlags(command *cobra.Command, chosen *writer.Rules) {
	command.Flags().StringVar(&chosen.Path, "rules", "", "file of rules the values must obey (default "+rules.FileName+" next to the database, when it exists)")
	command.Flags().BoolVar(&chosen.Require, "require-rules", false, "fail when there is no rule for the table or a rule cannot be checked")
}

func requireRulesPath(command *cobra.Command, name string, chosen writer.Rules) error {
	if command.Flags().Changed("rules") && chosen.Path == "" {
		return usageFor(name, "--rules needs a path")
	}
	return nil
}
