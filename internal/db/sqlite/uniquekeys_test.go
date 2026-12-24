package sqlite

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/history"
)

func TestUniqueKeys(t *testing.T) {
	tests := []struct {
		name string
		ddl  []string
		want string
	}{
		{"unique constraint", []string{`CREATE TABLE t (sample TEXT, replicate INTEGER, UNIQUE(sample, replicate))`}, "[[replicate sample]]"},
		{"integer primary key is a rowid alias", []string{`CREATE TABLE t (id INTEGER PRIMARY KEY, sample TEXT, UNIQUE(sample))`}, "[[id] [sample]]"},
		{"lower case integer primary key", []string{`CREATE TABLE t (id integer PRIMARY KEY, sample TEXT)`}, "[[id]]"},
		{"composite primary key without rowid", []string{`CREATE TABLE t (a TEXT, b TEXT, PRIMARY KEY(a, b)) WITHOUT ROWID`}, "[[a b]]"},
		{"integer primary key without rowid is listed once", []string{`CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT) WITHOUT ROWID`}, "[[id]]"},
		{"unique index", []string{`CREATE TABLE t (x TEXT)`, `CREATE UNIQUE INDEX t_x ON t(x)`}, "[[x]]"},
		{"partial unique index", []string{`CREATE TABLE t (x TEXT)`, `CREATE UNIQUE INDEX t_x ON t(x) WHERE x IS NOT NULL`}, "[]"},
		{"unique index on an expression", []string{`CREATE TABLE t (x TEXT)`, `CREATE UNIQUE INDEX t_x ON t(lower(x))`}, "[]"},
		{"INT primary key is not a rowid alias but has an index", []string{`CREATE TABLE t (id INT PRIMARY KEY, v TEXT)`}, "[[id]]"},
		{"composite integer primary key is no alias", []string{`CREATE TABLE t (a INTEGER, b INTEGER, PRIMARY KEY(a, b))`}, "[[a b]]"},
		{"plain index is not unique", []string{`CREATE TABLE t (x TEXT)`, `CREATE INDEX t_x ON t(x)`}, "[]"},
		{"nothing", []string{`CREATE TABLE t (x TEXT, y TEXT)`}, "[]"},
		{"index that compares a column in another way than the key before it", []string{`CREATE TABLE t (x TEXT UNIQUE, y TEXT)`, `CREATE UNIQUE INDEX t_xy ON t(x COLLATE NOCASE, y)`}, "[[x]]"},
		{"column with a collation of its own", []string{`CREATE TABLE t (x TEXT, y TEXT COLLATE NOCASE, UNIQUE(x), UNIQUE(y, x))`}, "[[x] [x y]]"},
		{"same set twice is listed once", []string{`CREATE TABLE t (x TEXT, UNIQUE(x))`, `CREATE UNIQUE INDEX t_x ON t(x)`}, "[[x]]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := newQCBackend(t, tt.ddl[0])
			for _, statement := range tt.ddl[1:] {
				if _, err := backend.db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}

			keys, err := backend.UniqueKeys(context.Background(), "t")

			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprint(keys); got != tt.want {
				t.Errorf("UniqueKeys = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestUniqueKeysUseTheSpellingOfTheTable(t *testing.T) {
	backend := newQCBackend(t, `CREATE TABLE t (Sample TEXT, Replicate INTEGER, UNIQUE(sample, REPLICATE))`)

	keys, err := backend.UniqueKeys(context.Background(), "t")

	if err != nil || fmt.Sprint(keys) != "[[Replicate Sample]]" {
		t.Errorf("UniqueKeys = %v, %v, want [[Replicate Sample]]", keys, err)
	}
}

func TestColumnsCarryTheCollationOfTheirUniqueKey(t *testing.T) {
	backend := newQCBackend(t, `CREATE TABLE t (a TEXT COLLATE nocase, b TEXT, c TEXT, d TEXT COLLATE NOCASE, UNIQUE(a, b))`)
	for _, statement := range []string{
		`CREATE UNIQUE INDEX t_c ON t(c COLLATE rtrim)`,
		`CREATE UNIQUE INDEX t_later ON t(b COLLATE NOCASE, d)`,
		`CREATE UNIQUE INDEX t_expression ON t(lower(d), d)`,
		`CREATE UNIQUE INDEX t_partial ON t(d) WHERE d IS NOT NULL`,
		`CREATE INDEX t_plain ON t(d)`,
	} {
		if _, err := backend.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}

	columns, err := backend.Columns(context.Background(), "t")

	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, column := range columns {
		got[column.Name] = column.Collation
	}
	if want := "map[a:NOCASE b:BINARY c:RTRIM d:]"; fmt.Sprint(got) != want {
		t.Errorf("collations = %v, want %s", got, want)
	}
}

func TestKeyInUse(t *testing.T) {
	const table = `a "b" <&>`
	const byID, bySample, byOldName, unreadable = `[["id","1"]]`, `[["sample","S1"]]`, `[["name","S1"]]`, `R`
	own := func(recordKey string) db.InputEdge {
		return db.InputEdge{Table: table, RecordKey: recordKey, Field: "note", Input: db.Input{Kind: db.InputFile, Root: "abc"}}
	}
	use := func(table, recordKey string) db.InputEdge {
		root, err := history.ResultRoot(table, recordKey, 0)
		if err != nil {
			t.Fatal(err)
		}
		return db.InputEdge{Table: "cohort", RecordKey: `[["name","all"]]`, Field: "n", Input: db.Input{Kind: db.InputResult, Root: root}}
	}
	id, sample := []string{"id"}, []string{"sample"}
	for _, tt := range []struct {
		name    string
		history []string
		edges   []db.InputEdge
		want    []string
	}{
		{"none", nil, nil, nil},
		{"the first of two", []string{bySample, byID}, nil, sample},
		{"the first of two, in the other order", []string{byID, bySample}, nil, id},
		{"a key the table no longer has", []string{byOldName}, nil, nil},
		{"a key the table no longer has, and then one it has", []string{byOldName, byOldName, bySample}, nil, sample},
		{"a record key nobody can read", []string{unreadable}, nil, nil},
		{"the history before the edges", []string{bySample}, []db.InputEdge{own(byID), use(table, byID)}, sample},
		{"a record with inputs", nil, []db.InputEdge{own(bySample)}, sample},
		{"a record used as an input", nil, []db.InputEdge{use("another", byID), use(table, bySample)}, sample},
		{"records of other tables", nil, []db.InputEdge{use("another", byID), use(table+"2", byID)}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			backend := newQCBackend(t, `CREATE TABLE "a ""b"" <&>" (id INTEGER PRIMARY KEY, sample TEXT UNIQUE, note TEXT)`)
			if err := backend.EnsureHistoryTable(ctx, table); err != nil {
				t.Fatal(err)
			}
			if _, err := backend.BeginRun(ctx, db.RunMeta{ToolVersion: "test"}); err != nil {
				t.Fatal(err)
			}
			tx, err := backend.BeginTx(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			change := []db.FieldChange{{Field: "note", OldValue: db.Value{IsNull: true}, NewValue: db.Value{Raw: "a"}}}
			for _, recordKey := range tt.history {
				if err := tx.AppendHistory(ctx, table, recordKey, change, 1, time.Now(), db.SourceScribo); err != nil {
					t.Fatal(err)
				}
			}
			if err := tx.AppendInputs(ctx, tt.edges, 1, time.Now()); err != nil {
				t.Fatal(err)
			}

			inside, err := tx.KeyInUse(ctx, table)

			if err != nil || !slices.Equal(inside, tt.want) {
				t.Errorf("Tx.KeyInUse = %v, %v, want %v", inside, err, tt.want)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if outside, err := backend.KeyInUse(ctx, table); err != nil || !slices.Equal(outside, tt.want) {
				t.Errorf("Backend.KeyInUse = %v, %v, want %v", outside, err, tt.want)
			}
		})
	}
}

func TestKeyInUseWithoutAChoice(t *testing.T) {
	ctx := context.Background()
	backend := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{})
	for table, ddl := range map[string]string{
		"one":  "CREATE TABLE one (id INTEGER, sample TEXT UNIQUE)",
		"two":  "CREATE TABLE two (id INTEGER PRIMARY KEY, sample TEXT UNIQUE)",
		"none": "CREATE TABLE none (sample TEXT)",
	} {
		if _, err := backend.db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
		if key, err := backend.KeyInUse(ctx, table); key != nil || err != nil {
			t.Errorf("%s, in a database Scribo never wrote to: %v, %v, want nil", table, key, err)
		}
	}
}
