package schema

import (
	"bufio"
	"errors"
	"io"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/multiqc"
	"github.com/colligo-go/scribo/internal/validate"
)

const SampleColumn = "sample"

var realColumn = db.Column{Name: "value", DeclaredType: "REAL", Affinity: "REAL", Declared: true}

func FromMultiQC(name string, table multiqc.Table, withVersion bool) (db.TableDefinition, error) {
	columns := []db.ColumnDefinition{{Name: SampleColumn, Type: multiqc.TypeText, NotNull: true}}
	if withVersion {
		columns = append(columns, db.ColumnDefinition{Name: db.VersionColumn, Type: multiqc.TypeText})
	}
	for _, column := range table.Columns {
		columns = append(columns, db.ColumnDefinition{Name: column.Name, Type: column.Type})
	}
	if err := refuseCollisions(columns, "metric"); err != nil {
		return db.TableDefinition{}, err
	}
	return db.TableDefinition{Name: name, Columns: columns, Unique: []string{SampleColumn}}, nil
}

func FromTSV(name string, r io.Reader, keys []string) (db.TableDefinition, error) {
	lines := bufio.NewReader(r)
	header, err := readLine(lines)
	if errors.Is(err, io.EOF) && header == nil {
		return db.TableDefinition{}, invalidTSV(exitcode.Say("the file is empty; the first line must be the header"))
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return db.TableDefinition{}, err
	}

	for _, key := range keys {
		if !containsExactly(header, key) {
			return db.TableDefinition{}, &exitcode.Error{
				Status: exitcode.Database, Code: exitcode.CodeColumnNotFound,
				Message: exitcode.Say("key %s is not a column of the header", key),
				Context: exitcode.Say("%s", string(validate.Suggestion(key, header))),
			}
		}
	}

	kinds := make([]string, len(header))
	for number := 2; ; number++ {
		cells, err := readLine(lines)
		if cells != nil {
			if len(cells) != len(header) {
				return db.TableDefinition{}, invalidTSV(exitcode.Say("line %d has %d cells and the header has %d", number, len(cells), len(header)))
			}
			for i, cell := range cells {
				kinds[i] = widen(kinds[i], cell)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return db.TableDefinition{}, err
		}
	}

	isKey := map[string]bool{}
	for _, key := range keys {
		isKey[key] = true
	}
	columns := make([]db.ColumnDefinition, len(header))
	for i, name := range header {
		columns[i] = db.ColumnDefinition{Name: name, Type: kinds[i], NotNull: isKey[name]}
		if kinds[i] == "" || isKey[name] {
			columns[i].Type = multiqc.TypeText
		}
	}
	if err := refuseCollisions(columns, "column"); err != nil {
		return db.TableDefinition{}, err
	}
	return db.TableDefinition{Name: name, Columns: columns, Unique: keys}, nil
}

func readLine(lines *bufio.Reader) ([]string, error) {
	text, err := lines.ReadString('\n')
	if text == "" {
		return nil, err
	}
	text = strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r")
	return strings.Split(text, "\t"), err
}

func widen(current, cell string) string {
	if cell == "" || current == multiqc.TypeText {
		return current
	}
	if _, err := db.Coerce(realColumn, db.Value{Raw: cell}); err != nil || !realKeepsDigits(cell) {
		return multiqc.TypeText
	}
	return multiqc.TypeReal
}

func realKeepsDigits(cell string) bool {
	digits := strings.TrimLeft(cell, "+-")
	if strings.Trim(digits, "0123456789") != "" {
		return true
	}
	canonical, err := db.Canonical(realColumn, db.Value{Raw: digits})
	return err == nil && canonical.Raw == digits
}

func containsExactly(list []string, text string) bool {
	for _, item := range list {
		if item == text {
			return true
		}
	}
	return false
}

func refuseCollisions(columns []db.ColumnDefinition, noun string) error {
	seen := map[string]string{}
	for _, column := range columns {
		if column.Name == "" {
			return invalidFormat(exitcode.Say("a %s has an empty name", exitcode.Public(noun)), "")
		}
		if strings.ContainsRune(column.Name, 0) {
			return invalidFormat(exitcode.Say("the name of %s %q holds a NUL byte", exitcode.Public(noun), column.Name),
				"SQLite ends a statement at a NUL byte, so no column can be named with one")
		}
		lower := strings.ToLower(column.Name)
		if first, taken := seen[lower]; taken {
			return invalidFormat(exitcode.Say("%s %s and %s name the same column", exitcode.Public(noun), first, column.Name),
				"SQLite compares column names without regard to case")
		}
		seen[lower] = column.Name
	}
	return nil
}

func invalidTSV(message exitcode.Text) *exitcode.Error {
	return invalidFormat(message, "a TSV with the header on the first line and one tab between cells")
}

func invalidFormat(message exitcode.Text, context exitcode.Public) *exitcode.Error {
	return exitcode.New(exitcode.File, exitcode.CodeInvalidFormat, message, context)
}
