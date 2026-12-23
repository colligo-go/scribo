package db

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/colligo-go/scribo/internal/exitcode"
)

var (
	decimalLiteral = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
	integerLiteral = regexp.MustCompile(`^[+-]?[0-9]+$`)

	percentText         = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)%$`)
	groupedByComma      = regexp.MustCompile(`^[+-]?\d{1,3}(,\d{3}){2,}(\.\d+)?$`)
	groupedBySpace      = regexp.MustCompile(`^[+-]?\d{1,3}( \d{3}){2,}(\.\d+)?$`)
	ambiguousGrouping   = regexp.MustCompile(`^[+-]?\d{1,3},\d{3}$`)
	commaAsDecimalPoint = regexp.MustCompile(`^[+-]?\d+,\d+$`)
)

const sqliteSpaces = " \t\n\v\f\r"

// Coerce turns a user-supplied Value into the Go value to bind to column,
// which is the value SQLite then stores: nothing is left for its own
// conversion to decide, so the canonical form of a key never differs from the
// key of the row.
//
// A real NULL becomes nil. A numeric column (INTEGER or REAL affinity, or a
// NUMERIC column declared as NUMERIC or DECIMAL) takes a number, and anything
// that is not a plain decimal literal is an invalid_value error. An INTEGER
// column binds an int64 and refuses an integer that overflows; a REAL column
// binds a float64, integers included; a NUMERIC column binds an int64 when
// the number is an integer that fits in 64 bits and a float64 otherwise.
// Render writes a float such as 1e19 as the plain "10000000000000000000", and
// that text is accepted back.
//
// Every other column takes the text unchanged, with one exception. SQLite
// gives DATE, DATETIME, BOOLEAN and STRING columns NUMERIC affinity by
// elimination, and stores a text that reads as a number, such as "007", as
// that number. Coerce binds the number it would store. Refusing a date for
// not being a number would be wrong; a number too large to store would become
// infinite in silence, and is refused.
//
// The literal grammar is checked before strconv sees the text, because
// strconv.ParseFloat also accepts "NaN", "Inf", hexadecimal floats and
// underscores, none of which belong in a result table.
func Coerce(column Column, v Value) (any, error) {
	if v.IsNull {
		return nil, nil
	}
	if !IsNumeric(column) {
		text := strings.Trim(v.Raw, sqliteSpaces)
		if column.Affinity != "NUMERIC" || !decimalLiteral.MatchString(text) {
			return v.Raw, nil
		}
		number, err := storedNumber(column.Affinity, text)
		if err != nil {
			return nil, exitcode.New(exitcode.Data, exitcode.CodeInvalidValue,
				fmt.Sprintf("%s is %s, and SQLite reads %q as a number too large to store", column.Name, column.DeclaredType, v.Raw),
				"declare the column TEXT to keep the text as it is written")
		}
		return number, nil
	}

	if column.Affinity == "INTEGER" {
		if !integerLiteral.MatchString(v.Raw) {
			return nil, notANumber(column, v)
		}
		n, err := strconv.ParseInt(v.Raw, 10, 64)
		if err != nil {
			return nil, notANumber(column, v)
		}
		return n, nil
	}

	if !decimalLiteral.MatchString(v.Raw) {
		return nil, notANumber(column, v)
	}
	number, err := storedNumber(column.Affinity, v.Raw)
	if err != nil {
		return nil, notANumber(column, v)
	}
	return number, nil
}

func storedNumber(affinity, text string) (any, error) {
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || affinity == "REAL" {
		return f, err
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, nil
	}
	if f == math.Trunc(f) && f >= math.MinInt64 && f < math.MaxInt64 {
		return int64(f), nil
	}
	return f, nil
}

// IsNumeric reports whether column takes numbers: INTEGER or REAL affinity,
// or a NUMERIC column declared as NUMERIC or DECIMAL. A DATE, DATETIME or
// BOOLEAN column is NUMERIC only by elimination and is not numeric here.
// Coercion on write and comparison in a filter use this one definition.
func IsNumeric(column Column) bool {
	switch column.Affinity {
	case "INTEGER", "REAL":
		return true
	case "NUMERIC":
		declared := strings.ToUpper(column.DeclaredType)
		return strings.Contains(declared, "NUM") || strings.Contains(declared, "DEC")
	}
	return false
}

func notANumber(column Column, v Value) *exitcode.Error {
	return exitcode.New(exitcode.Data, exitcode.CodeInvalidValue,
		fmt.Sprintf("%s is %s and %q is not a number", column.Name, column.Affinity, v.Raw), numberHint(column, v.Raw))
}

func numberHint(column Column, text string) string {
	integer := column.Affinity == "INTEGER"
	switch {
	case percentText.MatchString(text):
		value := strings.TrimSuffix(text, "%")
		if integer && strings.Contains(value, ".") {
			return "drop the % sign"
		}
		return "drop the % sign: " + value
	case groupedByComma.MatchString(text) || groupedBySpace.MatchString(text):
		value := strings.NewReplacer(",", "", " ", "").Replace(text)
		if integer && strings.Contains(value, ".") {
			return "drop the thousands separators"
		}
		return "drop the thousands separators: " + value
	case integer:
		return ""
	case ambiguousGrouping.MatchString(text):
		withoutComma := strings.Replace(text, ",", "", 1)
		withDot := strings.Replace(text, ",", ".", 1)
		return fmt.Sprintf("use a dot as the decimal separator (%s) or drop the thousands separator (%s)", withDot, withoutComma)
	case commaAsDecimalPoint.MatchString(text):
		return "use a dot as the decimal separator: " + strings.Replace(text, ",", ".", 1)
	}
	return ""
}
