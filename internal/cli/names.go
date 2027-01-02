package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/provenance"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const lookTimeoutMS = 200

func (o *globalOptions) warnings(command *cobra.Command) func(exitcode.Warning) {
	stderr, write := command.ErrOrStderr(), o.messages(command.Context())
	return func(warning exitcode.Warning) { fmt.Fprint(stderr, warning.Format(write)) }
}

func (o *globalOptions) messages(ctx context.Context) func(exitcode.Text) string {
	studyOnce := sync.OnceValue(func() db.Study { return o.study(ctx) })
	return func(text exitcode.Text) string {
		shown := text.Shown()
		if shown == text.String() {
			return shown
		}
		study := studyOnce()
		if !study.Restricted {
			return shown
		}
		return text.Hidden(func(private any) string { return o.opaque(study, private) })
	}
}

func (o *globalOptions) study(ctx context.Context) db.Study {
	study, known := o.backend.Study()
	if !known {
		info, err := os.Stat(o.db)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			return db.Study{Restricted: o.open.Restricted}
		}
		if o.backend.Open(ctx, o.db, db.OpenOptions{BusyTimeout: lookTimeoutMS, ReadOnly: true}) == nil {
			o.backend.Close()
		}
		if study, known = o.backend.Study(); !known {
			study.Restricted = true
		}
	}
	study.Restricted = study.Restricted || o.open.Restricted
	return study
}

func (o *globalOptions) opaque(study db.Study, private any) string {
	switch private := private.(type) {
	case exitcode.Name:
		return study.Opaque(string(private))
	case exitcode.Path:
		if relative := provenance.RelativePaths(o.db, string(private)); len(relative) > 0 {
			return study.Opaque(relative[0])
		}
	case exitcode.Key:
		if key, isKey := history.OpaqueKey(study, string(private)); isKey {
			return key
		}
	}
	return exitcode.Redacted
}

func (o *globalOptions) readUnparsed(args []string) {
	flags := pflag.NewFlagSet("", pflag.ContinueOnError)
	flags.ParseErrorsAllowlist.UnknownFlags = true
	flags.BoolP("help", "h", false, "")
	path := flags.String("db", "", "")
	restricted := flags.Bool("restricted", false, "")
	flags.Parse(args)
	if o.db == "" {
		o.db = *path
	}
	o.open.Restricted = o.open.Restricted || *restricted
}
