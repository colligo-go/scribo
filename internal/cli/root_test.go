package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func rootWithChildren() *cobra.Command {
	root, _ := newRootCommand()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.AddCommand(
		&cobra.Command{
			Use:  "ok",
			Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return nil },
		},
		&cobra.Command{
			Use:  "untyped",
			RunE: func(*cobra.Command, []string) error { return errors.New("disk on fire") },
		},
		&cobra.Command{
			Use: "wrapped",
			RunE: func(*cobra.Command, []string) error {
				return fmt.Errorf("opening: %w", exitcode.New(exitcode.Data, exitcode.CodeInvalidValue, exitcode.Say("not a number"), ""))
			},
		},
		&cobra.Command{
			Use: "domain",
			RunE: func(*cobra.Command, []string) error {
				return exitcode.New(exitcode.Data, exitcode.CodeInvalidValue, exitcode.Say("not a number"), "")
			},
		},
	)
	nested := &cobra.Command{Use: "group"}
	nested.AddCommand(&cobra.Command{
		Use:  "deep",
		RunE: func(*cobra.Command, []string) error { return errors.New("deep failure") },
	})
	root.AddCommand(nested)
	return root
}

func TestExecuteClassifiesEveryErrorSource(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantNil    bool
		wantStatus int
		wantCode   string
	}{
		{name: "success", args: []string{"ok"}, wantNil: true},
		{name: "root without arguments", args: nil, wantNil: true},
		{name: "unknown flag", args: []string{"--no-such-flag"}, wantStatus: exitcode.Usage, wantCode: exitcode.CodeUsage},
		{name: "unknown flag on child", args: []string{"ok", "--no-such-flag"}, wantStatus: exitcode.Usage, wantCode: exitcode.CodeUsage},
		{name: "unknown command", args: []string{"bogus"}, wantStatus: exitcode.Usage, wantCode: exitcode.CodeUsage},
		{name: "unknown command of ingest", args: []string{"ingest", "bogus"}, wantStatus: exitcode.Usage, wantCode: exitcode.CodeUsage},
		{name: "extra argument", args: []string{"ok", "extra"}, wantStatus: exitcode.Usage, wantCode: exitcode.CodeUsage},
		{name: "untyped handler error", args: []string{"untyped"}, wantStatus: exitcode.System, wantCode: exitcode.CodeInternal},
		{name: "untyped error in nested command", args: []string{"group", "deep"}, wantStatus: exitcode.System, wantCode: exitcode.CodeInternal},
		{name: "domain error kept", args: []string{"domain"}, wantStatus: exitcode.Data, wantCode: exitcode.CodeInvalidValue},
		{name: "wrapped domain error kept", args: []string{"wrapped"}, wantStatus: exitcode.Data, wantCode: exitcode.CodeInvalidValue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := execute(context.Background(), rootWithChildren(), tt.args)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("execute(%q) = %+v, want nil", tt.args, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("execute(%q) = nil, want status %d", tt.args, tt.wantStatus)
			}
			if got.Status != tt.wantStatus || got.Code != tt.wantCode {
				t.Errorf("execute(%q) = status %d code %q, want status %d code %q", tt.args, got.Status, got.Code, tt.wantStatus, tt.wantCode)
			}
		})
	}
}

func TestExecuteIsIdempotentOverTheSameTree(t *testing.T) {
	root := rootWithChildren()
	first := execute(context.Background(), root, []string{"untyped"})
	second := execute(context.Background(), root, []string{"untyped"})
	if first == nil || second == nil || first.Code != second.Code || first.Message.Shown() != second.Message.Shown() {
		t.Errorf("first = %+v, second = %+v, want the same internal error", first, second)
	}
}

func TestTheCommandLineHidesWhatWasTypedAndNotWhatScriboHas(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		shown  string
		hidden string
	}{
		{"unknown flag", []string{"query", "--patient-7"}, "unknown flag: --patient-7", "unknown flag: [REDACTED]"},
		{"unknown short flag", []string{"query", "-p7"}, "unknown shorthand flag: 'p' in -p7", "unknown flag: [REDACTED]"},
		{"no flag at all", []string{"query", "--=patient-7"}, "bad flag syntax: --=patient-7", "[REDACTED]"},
		{"a flag without its value", []string{"query", "--db"}, "flag needs an argument: --db", "flag needs an argument: --db"},
		{
			"a value of another kind", []string{"query", "--busy-timeout", "patient-7"},
			`invalid argument "patient-7" for "--busy-timeout" flag: must be an integer`,
			"invalid argument [REDACTED] for --busy-timeout",
		},
		{"unknown command", []string{"patient-7"}, `unknown command "patient-7" for "scribo"`, "unknown command [REDACTED]"},
		{"an argument too many", []string{"query", "patient-7"}, `unknown command "patient-7" for "scribo query"`, "unknown command [REDACTED]"},
		{"a file too many", []string{"ingest", "multiqc", "a", "b"}, "accepts 1 arg(s), received 2", "accepts 1 arg(s), received 2"},
		{"a flag that is missing", []string{"log"}, `required flag(s) "key" not set`, `required flag(s) "key" not set`},
		{
			"flags that exclude each other", []string{"upsert", "--insert-only", "--update-only"},
			"if any flags in the group [insert-only update-only] are set none of the others can be; [insert-only update-only] were all set",
			"if any flags in the group [insert-only update-only] are set none of the others can be; [insert-only update-only] were all set",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := execute(context.Background(), rootWithChildren(), tt.args)
			if got == nil || got.Code != exitcode.CodeUsage {
				t.Fatalf("execute(%q) = %v, want a usage error", tt.args, got)
			}
			if got.Message.Shown() != tt.shown {
				t.Errorf("shown %q, want %q", got.Message.Shown(), tt.shown)
			}
			if got.Message.String() != tt.hidden {
				t.Errorf("hidden %q, want %q", got.Message.String(), tt.hidden)
			}
		})
	}
}

func TestTheSpecListsTheGlobalFlags(t *testing.T) {
	spec, err := os.ReadFile("../../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	section := regexp.MustCompile("(?s)\n### Global flags\n\n```\n(.*?)```").FindString(string(spec))
	var listed, accepted []string
	for _, line := range regexp.MustCompile(`(?m)^--([a-z-]+) `).FindAllStringSubmatch(section, -1) {
		listed = append(listed, line[1])
	}
	slices.Sort(listed)
	root, _ := newRootCommand()
	root.InitDefaultVersionFlag()
	root.LocalFlags().VisitAll(func(flag *pflag.Flag) { accepted = append(accepted, flag.Name) })

	if !slices.Equal(listed, accepted) {
		t.Errorf("SPEC §10 lists %q, and scribo accepts %q", listed, accepted)
	}
}
