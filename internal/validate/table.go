package validate

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func Reserved(table string) bool {
	lower := strings.ToLower(table)
	return lower == "tool_runs" || lower == "result_inputs" || lower == "input_signals" ||
		slices.Contains(db.ColligoTables, lower) ||
		strings.HasSuffix(lower, "_history") ||
		strings.HasPrefix(lower, "sqlite_")
}

func Columns(ctx context.Context, backend db.Backend, table string, names []string) (map[string]db.Column, error) {
	byName, all, err := tableColumns(ctx, backend, table)
	if err != nil {
		return nil, err
	}
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	for _, name := range sorted {
		if _, ok := byName[name]; !ok {
			return nil, exitcode.New(exitcode.Database, exitcode.CodeColumnNotFound,
				exitcode.Say("column %s does not exist in %s", name, exitcode.Public(table)),
				Suggestion(name, all))
		}
	}
	return byName, nil
}

func AllColumns(ctx context.Context, backend db.Backend, table string, names []string, hint exitcode.Public) (map[string]db.Column, error) {
	byName, _, err := tableColumns(ctx, backend, table)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, name := range names {
		if _, ok := byName[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	switch len(missing) {
	case 0:
		return byName, nil
	case 1:
		return nil, exitcode.New(exitcode.Database, exitcode.CodeColumnNotFound,
			exitcode.Say("column %s does not exist in %s", missing[0], exitcode.Public(table)), hint)
	}
	return nil, exitcode.New(exitcode.Database, exitcode.CodeColumnNotFound,
		exitcode.Say("%d columns do not exist in %s: %s", len(missing), exitcode.Public(table), strings.Join(missing, ", ")), hint)
}

func tableColumns(ctx context.Context, backend db.Backend, table string) (map[string]db.Column, []string, error) {
	if Reserved(table) {
		return nil, nil, exitcode.New(exitcode.Database, exitcode.CodeReservedTable,
			exitcode.Say("%s is a reserved table", table),
			"Scribo and Colligo keep this name for themselves; a data table needs another one")
	}
	exists, err := backend.TableExists(ctx, table)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, tableNotFound(ctx, backend, table)
	}

	columns, err := backend.Columns(ctx, table)
	if err != nil {
		return nil, nil, err
	}
	byName := make(map[string]db.Column, len(columns))
	all := make([]string, len(columns))
	for i, column := range columns {
		byName[column.Name] = column
		all[i] = column.Name
	}
	return byName, all, nil
}

func CanonicalKey(columns map[string]db.Column, key db.Key) (db.Key, error) {
	canonical := make(db.Key, len(key))
	for name, value := range key {
		column := columns[name]
		converted, err := db.Canonical(column, value)
		if err != nil {
			return nil, err
		}
		if !converted.Equal(value) && !db.IsNumeric(column) {
			return nil, exitcode.New(exitcode.Data, exitcode.CodeInvalidValue,
				exitcode.Say("%s is %s, and SQLite would store %q as the number %s", exitcode.Public(name), exitcode.Public(column.DeclaredType), value.Raw, converted.Raw),
				"declare the column TEXT to keep the key as it is written")
		}
		canonical[name] = converted
	}
	return canonical, nil
}

func tableNotFound(ctx context.Context, backend db.Backend, table string) error {
	all, err := backend.Tables(ctx)
	if err != nil {
		return err
	}
	var data []string
	for _, name := range all {
		if !Reserved(name) {
			data = append(data, name)
		}
	}
	return exitcode.New(exitcode.Database, exitcode.CodeTableNotFound,
		exitcode.Say("table %s does not exist", table), TableSuggestion(table, data))
}

func PublicStudy(backend db.Backend, message, reason exitcode.Public) error {
	study, _ := backend.Study()
	switch {
	case !study.Present:
		return exitcode.New(exitcode.Database, exitcode.CodeColligoRequired,
			exitcode.Say("there is no input to mark: the database has no Colligo study (tables samples, files and facts)"), "")
	case study.Restricted:
		return exitcode.New(exitcode.Database, exitcode.CodeRestrictedStudy, exitcode.Say("%s", message), reason)
	}
	return nil
}
