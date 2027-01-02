package cli

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/place"
	"github.com/colligo-go/scribo/internal/reader"
	"github.com/colligo-go/scribo/internal/validate"
	"github.com/spf13/cobra"
)

type readFlags struct {
	where     []string
	isNull    []string
	notNull   []string
	fields    []string
	format    string
	forceText bool
	staleness bool
}

func (f *readFlags) register(command *cobra.Command, formats string) {
	command.Flags().StringArrayVar(&f.where, "where", nil, "FIELD<op>VALUE with op one of = != > < >= <=; repeatable, joined by AND")
	command.Flags().StringArrayVar(&f.isNull, "is-null", nil, "keep only the records where FIELD is NULL; repeatable")
	command.Flags().StringArrayVar(&f.notNull, "not-null", nil, "keep only the records where FIELD is not NULL; repeatable")
	command.Flags().BoolVar(&f.forceText, "force-text", false, "compare every --where as text, also with > < >= <=")
	command.Flags().BoolVar(&f.staleness, "with-staleness", false, "add the column _stale: 1, 0, or NULL for a record that declared no input")
	command.Flags().StringVar(&f.format, "format", "tsv", "output format: "+formats)
}

func parseRead(options *globalOptions, flags *readFlags, name string, formats []string) (reader.QueryRequest, error) {
	if err := requireGlobals(options, name); err != nil {
		return reader.QueryRequest{}, err
	}
	if !contains(formats, flags.format) {
		return reader.QueryRequest{}, usageFor(name, "--format must be %s, not %q", exitcode.List[exitcode.Public](formats), flags.format)
	}
	fields, err := parseFields(flags.fields, name)
	if err != nil {
		return reader.QueryRequest{}, err
	}
	for _, field := range append(append([]string(nil), flags.isNull...), flags.notNull...) {
		if field == "" {
			return reader.QueryRequest{}, usageFor(name, "--is-null and --not-null need a field name")
		}
	}
	filters := validate.Filters{Where: flags.where, IsNull: flags.isNull, NotNull: flags.notNull, ForceText: flags.forceText}
	if _, err := filters.Fields(); err != nil {
		return reader.QueryRequest{}, err
	}
	return reader.QueryRequest{
		DB:        options.db,
		Table:     options.table,
		Fields:    fields,
		Filters:   filters,
		Staleness: flags.staleness,
		Open:      options.open,
	}, nil
}

func parseFields(texts []string, name string) ([]string, error) {
	var fields []string
	seen := map[string]bool{}
	for _, text := range texts {
		for _, field := range strings.Split(text, ",") {
			if field == "" {
				return nil, usageFor(name, "--fields %q has an empty field name", text)
			}
			if seen[field] {
				return nil, usageFor(name, "field %q is given more than once in --fields", field)
			}
			seen[field] = true
			fields = append(fields, field)
		}
	}
	return fields, nil
}

func contains(list []string, text string) bool {
	for _, item := range list {
		if item == text {
			return true
		}
	}
	return false
}

func writeTable(out io.Writer, name string, result reader.QueryResult) error {
	switch name {
	case "json":
		return writeJSON(out, result.Columns, result.Rows)
	case "csv":
		return writeCSV(out, result.Columns, result.Rows)
	case "pretty":
		return writePretty(out, result.Columns, result.Rows)
	}
	return writeTSV(out, result.Columns, result.Rows)
}

func writeOutput(out io.Writer, content []byte) error {
	if _, err := out.Write(content); err != nil {
		return outputError(err, exitcode.Public("the standard output"))
	}
	return nil
}

func refuseExisting(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return exitcode.New(exitcode.File, exitcode.CodeFileExists,
			exitcode.Say("%s already exists", path), "pass --overwrite to replace it")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return outputError(err, path)
	}
	return nil
}

func (o *globalOptions) writeFile(path string, content []byte, warn func(exitcode.Warning)) error {
	study, _ := o.backend.Study()
	if study.Restricted {
		warnings, err := place.CheckOutput(path, place.Allowed{SyncedPath: o.open.AllowSyncedPath})
		if err != nil {
			return outputError(err, path)
		}
		for _, warning := range warnings {
			warn(warning)
		}
	}
	return writeFileAtomic(path, content, study.Restricted)
}

func writeFileAtomic(path string, content []byte, onlyForMe bool) error {
	mode, overwrite := fs.FileMode(0o666), false
	if info, err := os.Stat(path); err == nil {
		mode, overwrite = info.Mode().Perm(), true
	}
	if onlyForMe {
		mode = 0o600
	}
	name := "." + filepath.Base(path) + ".scribo-" + rand.Text()[:10]
	temp, err := os.OpenFile(filepath.Join(filepath.Dir(path), name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return outputError(err, path)
	}
	if overwrite {
		err = temp.Chmod(mode)
	}
	if err == nil {
		err = fillAndRename(temp, path, content)
	}
	if err != nil {
		temp.Close()
		if removeErr := os.Remove(temp.Name()); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return outputError(removeErr, temp.Name())
		}
		return outputError(err, path)
	}
	return nil
}

func fillAndRename(temp *os.File, path string, content []byte) error {
	if _, err := temp.Write(content); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func outputError(err error, where any) error {
	var domain *exitcode.Error
	switch {
	case errors.As(err, &domain):
		return domain
	case errors.Is(err, fs.ErrPermission):
		return exitcode.New(exitcode.System, exitcode.CodePermissionDenied,
			exitcode.Say("cannot write %s: permission denied", where), "the file and its directory must be writable")
	case errors.Is(err, fs.ErrNotExist):
		return exitcode.New(exitcode.File, exitcode.CodeFileNotFound,
			exitcode.Say("the directory of %s does not exist", where), "")
	}
	return exitcode.New(exitcode.System, exitcode.CodeIOError, exitcode.Say("cannot write %s: %v", where, err), "")
}
