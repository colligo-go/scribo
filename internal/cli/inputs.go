package cli

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/writer"
)

type declaration struct {
	flag, text string
}

type declarationFlag struct {
	name     string
	declared *[]declaration
}

func (f declarationFlag) Set(text string) error {
	*f.declared = append(*f.declared, declaration{flag: f.name, text: text})
	return nil
}

func (f declarationFlag) String() string { return "" }
func (f declarationFlag) Type() string   { return "string" }

func parseInputs(declared []declaration, values db.Values) ([]writer.Input, error) {
	var inputs []writer.Input
	field := ""
	followed := true
	for _, declaration := range declared {
		switch {
		case declaration.text == "":
			return nil, usageFor("upsert", "--%s needs a value", exitcode.Public(declaration.flag))
		case declaration.flag == "input-field":
			if !followed {
				return nil, inputFieldAlone(field)
			}
			if _, written := values[declaration.text]; !written {
				return nil, usageFor("upsert", "--input-field %q is not a field this command writes", declaration.text)
			}
			field, followed = declaration.text, false
		case declaration.flag == "input-result":
			result, err := parseResult(declaration.text)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, writer.Input{Result: &result, Field: field})
			followed = true
		default:
			inputs = append(inputs, writer.Input{Path: declaration.text, Field: field})
			followed = true
		}
	}
	if !followed {
		return nil, inputFieldAlone(field)
	}
	return inputs, nil
}

func inputFieldAlone(field string) error {
	return usageFor("upsert", "--input-field %q has no --input or --input-result after it", field)
}

func parseResult(text string) (writer.Result, error) {
	if !utf8.ValidString(text) {
		return writer.Result{}, usageFor("upsert", "--input-result %q is not valid UTF-8", text)
	}
	table, record, found := strings.Cut(text, ":")
	if !found || table == "" {
		return writer.Result{}, resultForm(text)
	}
	if !strings.HasPrefix(record, "[[") {
		name, value, ok := splitAssignment(record)
		if !ok || name == "" {
			return writer.Result{}, resultForm(text)
		}
		return writer.Result{Table: table, Key: db.Key{name: {Raw: value}}}, nil
	}
	var pairs [][]*string
	if err := json.Unmarshal([]byte(record), &pairs); err != nil {
		return writer.Result{}, resultForm(text)
	}
	key := db.Key{}
	for _, pair := range pairs {
		if len(pair) != 2 || pair[0] == nil || *pair[0] == "" {
			return writer.Result{}, resultForm(text)
		}
		if _, repeated := key[*pair[0]]; repeated {
			return writer.Result{}, usageFor("upsert", "--input-result names the key field %q twice", *pair[0])
		}
		value := db.Value{IsNull: pair[1] == nil}
		if pair[1] != nil {
			value.Raw = *pair[1]
		}
		key[*pair[0]] = value
	}
	return writer.Result{Table: table, Key: key}, nil
}

func resultForm(text string) error {
	return usageFor("upsert", `--input-result %q must be TABLE:FIELD=VALUE, or TABLE:[["FIELD","VALUE"],...] for a composite key`, text)
}
