package writer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/history"
	"github.com/colligo-go/scribo/internal/validate"
)

var spellings = []string{
	"S1", "s1", "S1 ", "s1  ", " S1", "É1", "é1", "", "null", "NULL",
	"7", "007", "+7", "7.0", " 7", "7 ", "-0", "0", "1.10", "1.1",
	"9007199254740992", "9007199254740993", "9007199254740993.0",
	"4611686018427387904", "4.611686018427387904e18", "9223372036854775807", "9223372036854775808",
	"-9223372036854775808", "-9.223372036854775808e18", "1e19", "1E19",
	"2026-12-23t10:00", "2026-12-23T10:00", "12e456", "13e456",
}

func TestARowAndARecordKeyAreTheSameThing(t *testing.T) {
	for _, declared := range []string{"TEXT", "", "INTEGER", "REAL", "DECIMAL(10,2)", "STRING"} {
		for _, template := range []string{
			"CREATE TABLE %[2]s (k %[1]s, note TEXT, UNIQUE(k))",
			"CREATE TABLE %[2]s (k %[1]s COLLATE nocase, note TEXT, UNIQUE(k))",
			"CREATE TABLE %[2]s (k %[1]s COLLATE RTRIM PRIMARY KEY, note TEXT) WITHOUT ROWID",
			"CREATE TABLE %[2]s (k %[1]s, note TEXT); CREATE UNIQUE INDEX %[2]s_k ON %[2]s(k COLLATE NOCASE)",
			"CREATE TABLE %[2]s (k %[1]s COLLATE NOCASE, note TEXT); CREATE UNIQUE INDEX %[2]s_k ON %[2]s(k COLLATE BINARY)",
		} {
			t.Run(fmt.Sprintf(template, declared, "qc"), func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), "study.db")
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				execute(t, path, fmt.Sprintf(template, declared, "qc"), fmt.Sprintf(template, declared, "plain"))
				columns := columnsOf(t, path, "qc")

				var accepted []string
				var batches [][]Record
				spelled := map[string]int{}
				for i, spelling := range spellings {
					key := db.Key{"k": {Raw: spelling}}
					canonical, err := validate.CanonicalKey(columns, key)
					if err != nil {
						continue
					}
					accepted = append(accepted, spelling)
					recordKey, err := history.RecordKey(columns, canonical)
					if err != nil {
						t.Fatal(err)
					}
					batch := spelled[recordKey]
					spelled[recordKey]++
					if batch == len(batches) {
						batches = append(batches, nil)
					}
					batches[batch] = append(batches[batch], Record{Key: key, Values: db.Values{"note": {Raw: fmt.Sprint(i)}}})
				}
				for _, records := range batches {
					err := UpsertMany(context.Background(), sqlite.New(), Batch{DB: path, Table: "qc", Records: records},
						func(warning exitcode.Warning) { t.Errorf("warning %+v", warning) })
					if err != nil {
						t.Fatal(err)
					}
				}

				raw, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer raw.Close()
				for _, spelling := range accepted {
					if _, err := raw.Exec("INSERT OR IGNORE INTO plain (k) VALUES (?)", spelling); err != nil {
						t.Fatal(err)
					}
				}
				var want, rows, keys int
				if err := raw.QueryRow(`SELECT (SELECT count(*) FROM plain), (SELECT count(*) FROM qc),
					(SELECT count(DISTINCT record_key) FROM qc_history)`).Scan(&want, &rows, &keys); err != nil {
					t.Fatal(err)
				}
				if len(accepted) < 8 || rows != want || keys != want {
					t.Errorf("%d spellings are %d records to SQLite; Scribo wrote %d rows and %d record keys", len(accepted), want, rows, keys)
				}
			})
		}
	}
}

type interleaved struct {
	db.Backend
	write func()
}

func (b interleaved) BeginTx(ctx context.Context) (db.Tx, error) {
	b.write()
	return b.Backend.BeginTx(ctx)
}

func TestAKeyUsedJustBeforeTheTransactionIsSeenInsideIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "study.db")
	execute(t, path, "CREATE TABLE qc (id INTEGER PRIMARY KEY, sample TEXT UNIQUE, note TEXT)")
	by := func(name, value string) Request {
		return Request{DB: path, Table: "qc", Key: db.Key{name: {Raw: value}}, Values: db.Values{"note": {Raw: "x"}}}
	}
	backend := interleaved{Backend: sqlite.New(), write: func() {
		if err := Upsert(context.Background(), sqlite.New(), by("id", "1"), ignore); err != nil {
			t.Fatal(err)
		}
	}}

	err := Upsert(context.Background(), backend, by("sample", "S1"), ignore)

	var domain *exitcode.Error
	if !errors.As(err, &domain) || domain.Code != "key_mismatch" {
		t.Errorf("error = %v, want key_mismatch", err)
	}
	if got, want := dump(t, path, "SELECT record_key FROM qc_history"), "[[\"id\",\"1\"]]\n"; got != want {
		t.Errorf("record keys = %q, want %q", got, want)
	}
}

func columnsOf(t *testing.T, path, table string) map[string]db.Column {
	t.Helper()
	backend := sqlite.New()
	if err := backend.Open(context.Background(), path, db.OpenOptions{}); err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	columns, err := validate.Columns(context.Background(), backend, table, nil)
	if err != nil {
		t.Fatal(err)
	}
	return columns
}
