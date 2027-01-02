package db

import (
	"math"
	"math/big"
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

// Coerce gives the value that SQLite would store, so that the canonical
// form of a key never differs from the key of the row: in a DATE or STRING
// column, which has NUMERIC affinity, "007" is stored as 7. The literal is
// checked before strconv sees it, because ParseFloat also takes "NaN",
// "Inf", hexadecimal floats and underscores.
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
				exitcode.Say("%s is %s, and SQLite reads %q as a number too large to store", exitcode.Public(column.Name), exitcode.Public(column.DeclaredType), v.Raw),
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

// Number is the exact value of a decimal that Render wrote. A NULL has none,
// and neither has a text that Coerce would refuse in a numeric column.
func Number(v Value) (*big.Rat, bool) {
	canonical, err := Canonical(Column{Affinity: "NUMERIC", DeclaredType: "NUMERIC"}, v)
	if err != nil {
		return nil, false
	}
	return new(big.Rat).SetString(canonical.Raw)
}

// IsNumeric is false for DATE, DATETIME and BOOLEAN, which SQLite makes
// NUMERIC only by elimination: a date must not be refused for not being a
// number.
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
	return &exitcode.Error{
		Status: exitcode.Data, Code: exitcode.CodeInvalidValue,
		Message: exitcode.Say("%s is %s and %q is not a number", exitcode.Public(column.Name), exitcode.Public(column.Affinity), v.Raw),
		Context: numberHint(column, v.Raw),
	}
}

func numberHint(column Column, text string) exitcode.Text {
	integer := column.Affinity == "INTEGER"
	switch {
	case percentText.MatchString(text):
		value := strings.TrimSuffix(text, "%")
		if integer && strings.Contains(value, ".") {
			return exitcode.Say("drop the %% sign")
		}
		return exitcode.Say("drop the %% sign: %s", value)
	case groupedByComma.MatchString(text) || groupedBySpace.MatchString(text):
		value := strings.NewReplacer(",", "", " ", "").Replace(text)
		if integer && strings.Contains(value, ".") {
			return exitcode.Say("drop the thousands separators")
		}
		return exitcode.Say("drop the thousands separators: %s", value)
	case integer:
		return exitcode.Text{}
	case ambiguousGrouping.MatchString(text):
		withoutComma := strings.Replace(text, ",", "", 1)
		withDot := strings.Replace(text, ",", ".", 1)
		return exitcode.Say("use a dot as the decimal separator (%s) or drop the thousands separator (%s)", withDot, withoutComma)
	case commaAsDecimalPoint.MatchString(text):
		return exitcode.Say("use a dot as the decimal separator: %s", strings.Replace(text, ",", ".", 1))
	}
	return exitcode.Text{}
}
