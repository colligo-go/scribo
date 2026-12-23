package validate

import (
	"context"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/history"
)

type Record struct {
	Columns   map[string]db.Column
	Key       db.Key
	RecordKey string
}

func RecordOf(ctx context.Context, backend db.Backend, table string, key db.Key, fields ...string) (Record, error) {
	names := append([]string(nil), fields...)
	for name := range key {
		names = append(names, name)
	}
	columns, err := Columns(ctx, backend, table, names)
	if err != nil {
		return Record{}, err
	}
	uniqueKeys, err := backend.UniqueKeys(ctx, table)
	if err != nil {
		return Record{}, err
	}
	if err := Key(table, uniqueKeys, key); err != nil {
		return Record{}, err
	}
	canonical, err := CanonicalKey(columns, key)
	if err != nil {
		return Record{}, err
	}
	recordKey, err := history.RecordKey(columns, canonical)
	if err != nil {
		return Record{}, err
	}
	return Record{Columns: columns, Key: canonical, RecordKey: recordKey}, nil
}
