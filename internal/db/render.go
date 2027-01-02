package db

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/colligo-go/scribo/internal/exitcode"
)

// Render gives the text that record_key and the history keep for good, so
// its format can never change. Negative zero is "0": SQLite takes the two
// for the same number, and "-0" would give one record two keys.
func Render(x any) (Value, error) {
	switch v := x.(type) {
	case nil:
		return Value{IsNull: true}, nil
	case int64:
		return Value{Raw: strconv.FormatInt(v, 10)}, nil
	case float64:
		return Value{Raw: formatFloat(v)}, nil
	case string:
		return Value{Raw: v}, nil
	case []byte:
		return Value{Raw: string(v)}, nil
	default:
		return Value{}, exitcode.New(exitcode.System, exitcode.CodeInternal,
			exitcode.Say("cannot render a value of type %s", exitcode.Public(fmt.Sprintf("%T", x))), "")
	}
}

func formatFloat(v float64) string {
	if v == 0 {
		return "0"
	}
	if magnitude := math.Abs(v); magnitude >= 1e-7 && magnitude < 1e21 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// CanonicalJSON gives the text that the contract tables and the record keys
// keep for good: one line, the keys of a map in order, and no HTML escapes.
func CanonicalJSON(value any) (string, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", exitcode.New(exitcode.System, exitcode.CodeInternal, exitcode.Say("cannot encode a record: %v", err), "")
	}
	return strings.TrimSuffix(buffer.String(), "\n"), nil
}

func Canonical(column Column, v Value) (Value, error) {
	bound, err := Coerce(column, v)
	if err != nil {
		return Value{}, err
	}
	return Render(bound)
}

// Fold gives two values the same text exactly when the unique key of the
// table takes them for the same one. The text is kept for good in
// record_key, so NOCASE must always fold to upper case. The row keeps the
// spelling it was written with.
func Fold(column Column, v Value) Value {
	if v.IsNull || IsNumeric(column) {
		return v
	}
	switch column.Collation {
	case "NOCASE":
		text := []byte(v.Raw)
		for i, c := range text {
			if 'a' <= c && c <= 'z' {
				text[i] = c - 'a' + 'A'
			}
		}
		v.Raw = string(text)
	case "RTRIM":
		v.Raw = strings.TrimRight(v.Raw, " ")
	}
	return v
}
