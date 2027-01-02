package history

import (
	"encoding/json"
	"sort"
	"unicode/utf8"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func RecordKey(columns map[string]db.Column, key db.Key) (string, error) {
	if len(key) == 0 {
		return "", exitcode.New(exitcode.Usage, exitcode.CodeUsage,
			exitcode.Say("record key has no fields"),
			"give at least one key field")
	}

	names := make([]string, 0, len(key))
	for name := range key {
		names = append(names, name)
	}
	sort.Strings(names)

	pairs := make([][]any, 0, len(names))
	for _, name := range names {
		value := db.Fold(columns[name], key[name])
		if !utf8.ValidString(name) {
			return "", invalidUTF8(exitcode.Say("a field name"))
		}
		if value.IsNull {
			pairs = append(pairs, []any{name, nil})
			continue
		}
		if !utf8.ValidString(value.Raw) {
			return "", invalidUTF8(exitcode.Say("the value of field %q", exitcode.Public(name)))
		}
		pairs = append(pairs, []any{name, value.Raw})
	}

	return db.CanonicalJSON(pairs)
}

func ParseRecordKey(recordKey string) (db.Key, bool) {
	var pairs [][]*string
	if json.Unmarshal([]byte(recordKey), &pairs) != nil {
		return nil, false
	}
	key := make(db.Key, len(pairs))
	for _, pair := range pairs {
		if len(pair) != 2 || pair[0] == nil {
			return nil, false
		}
		value := db.Value{IsNull: true}
		if pair[1] != nil {
			value = db.Value{Raw: *pair[1]}
		}
		key[*pair[0]] = value
	}
	if len(key) == 0 || len(key) != len(pairs) {
		return nil, false
	}
	return key, true
}

func KeyName(study db.Study, recordKey string) string {
	if !study.Restricted {
		return recordKey
	}
	key, _ := ParseRecordKey(recordKey)
	for name, value := range key {
		if !value.IsNull {
			key[name] = db.Value{Raw: study.Name(value.Raw)}
		}
	}
	named, err := RecordKey(nil, key)
	if err != nil {
		return exitcode.Redacted
	}
	return named
}

func ResultRoot(table, recordKey string, lastID int64) (string, error) {
	return db.CanonicalJSON([]any{table, json.RawMessage(recordKey), lastID})
}

func ParseResultRoot(root string) (table, recordKey string, lastID int64, err error) {
	var parts []json.RawMessage
	var named bool
	if json.Unmarshal([]byte(root), &parts) == nil && len(parts) == 3 {
		_, named = ParseRecordKey(string(parts[1]))
	}
	if !named || json.Unmarshal(parts[0], &table) != nil || table == "" || json.Unmarshal(parts[2], &lastID) != nil {
		return "", "", 0, exitcode.New(exitcode.Database, exitcode.CodeContractMismatch,
			exitcode.Say("result_inputs holds an input that is not the one of CONTRACT.md §3: %s", root), "")
	}
	return table, string(parts[1]), lastID, nil
}

func invalidUTF8(what exitcode.Text) *exitcode.Error {
	return exitcode.New(exitcode.Data, exitcode.CodeInvalidValue,
		exitcode.Say("%s is not valid UTF-8", what),
		"record keys must be valid UTF-8 text")
}
