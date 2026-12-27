package reader

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/validate"
	"github.com/colligo-go/scribo/internal/writer"
)

func ignore(exitcode.Warning) {}

type interleaved struct {
	db.Backend
	write func()
}

func (b *interleaved) afterTheFirstRead() {
	if b.write != nil {
		b.write()
		b.write = nil
	}
}

func (b *interleaved) HistoryOf(ctx context.Context, table, recordKey, field string) ([]db.HistoryRow, error) {
	defer b.afterTheFirstRead()
	return b.Backend.HistoryOf(ctx, table, recordKey, field)
}

func (b *interleaved) SelectRows(ctx context.Context, table string, where []db.Predicate, fields []string, limit int) (db.Rows, error) {
	defer b.afterTheFirstRead()
	return b.Backend.SelectRows(ctx, table, where, fields, limit)
}

func (b *interleaved) LastRowOfRun(ctx context.Context, table string, runID int64) (int64, bool, error) {
	defer b.afterTheFirstRead()
	return b.Backend.LastRowOfRun(ctx, table, runID)
}

func readable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "study.db")
	handle, err := sql.Open("sqlite", "file:"+path+"?mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	for _, statement := range []string{
		`CREATE TABLE rnaseq_qc (sample TEXT, replicate INTEGER, reads INTEGER, UNIQUE(sample, replicate))`,
		`INSERT INTO rnaseq_qc VALUES ('S2', 1, 5)`,
	} {
		if _, err := handle.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, value := range []string{"1", "2"} {
		writeReads(t, path, value)
	}
	return path
}

func writeReads(t *testing.T, path, value string) {
	t.Helper()
	err := writer.Upsert(context.Background(), sqlite.New(), writer.Request{
		DB: path, Table: "rnaseq_qc",
		Key:    db.Key{"sample": {Raw: "S1"}, "replicate": {Raw: "1"}},
		Values: db.Values{"reads": {Raw: value}},
	}, ignore)
	if err != nil {
		t.Fatal(err)
	}
}

func sweepReads(t *testing.T, read func(backend db.Backend) (int, error)) {
	t.Helper()
	want, err := read(sqlite.New())
	if err != nil {
		t.Fatalf("without failures: %v", err)
	}
	for failAt := 1; ; failAt++ {
		backend := &dbtest.Failing{Backend: sqlite.New(), FailAt: failAt}

		got, err := read(backend)

		if !backend.Reached() {
			if err != nil || got != want {
				t.Fatalf("no failure injected: %d results, error %v", got, err)
			}
			if failAt < 4 {
				t.Fatalf("the read made only %d backend calls", failAt-1)
			}
			return
		}
		if !errors.Is(err, dbtest.ErrInjected) {
			t.Errorf("call %d (%s) failed: error %v is not the injected failure", failAt, backend.Failed, err)
		}
	}
}

func TestEveryBackendFailureOfAQueryIsReturned(t *testing.T) {
	path := readable(t)
	sweepReads(t, func(backend db.Backend) (int, error) {
		result, err := Query(context.Background(), backend, QueryRequest{
			DB: path, Table: "rnaseq_qc", Filters: validate.Filters{Where: []string{"reads>0"}},
		}, ignore)
		return len(result.Rows), err
	})
}

func TestEveryBackendFailureOfALogIsReturned(t *testing.T) {
	path := readable(t)
	key := db.Key{"sample": {Raw: "S1"}, "replicate": {Raw: "1"}}
	for name, request := range map[string]LogRequest{
		"history with runs":      {DB: path, Table: "rnaseq_qc", Key: key, WithRuns: true},
		"state at a moment":      {DB: path, Table: "rnaseq_qc", Key: key, At: "2999-01-01T00:00:00.000Z"},
		"state after a run":      {DB: path, Table: "rnaseq_qc", Key: key, AtRun: 2},
		"record without history": {DB: path, Table: "rnaseq_qc", Key: db.Key{"sample": {Raw: "S2"}, "replicate": {Raw: "1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			sweepReads(t, func(backend db.Backend) (int, error) {
				result, err := Log(context.Background(), backend, request, ignore)
				return len(result.Rows) + len(result.State), err
			})
		})
	}
}

func replacedStudy(t *testing.T) string {
	t.Helper()
	path := dbtest.ColligoStudy(t, "replaced.sql")
	handle, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := handle.Exec("CREATE TABLE qc (sample TEXT UNIQUE, reads INTEGER)"); err != nil {
		t.Fatal(err)
	}
	replaced := writer.Input{Path: filepath.Join(filepath.Dir(path), "ena/PRJEB0001/SRR0000002.fastq.gz")}
	used := writer.Input{Result: &writer.Result{Table: "qc", Key: db.Key{"sample": {Raw: "SRR0000002"}}}}
	for _, record := range []struct {
		sample string
		input  writer.Input
	}{{"SRR0000002", replaced}, {"all", used}} {
		err := writer.Upsert(context.Background(), sqlite.New(), writer.Request{
			DB: path, Table: "qc", Key: db.Key{"sample": {Raw: record.sample}},
			Values: db.Values{"reads": {Raw: "30"}}, Inputs: []writer.Input{record.input},
		}, ignore)
		if err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestEveryBackendFailureOfStalenessIsReturned(t *testing.T) {
	path := replacedStudy(t)
	sweepReads(t, func(backend db.Backend) (int, error) {
		result, err := Stale(context.Background(), backend, StaleRequest{DB: path, Table: "qc", Samplesheet: true}, ignore)
		return len(result.Records) + len(result.Lines), err
	})
	sweepReads(t, func(backend db.Backend) (int, error) {
		result, err := Query(context.Background(), backend, QueryRequest{DB: path, Table: "qc", Staleness: true}, ignore)
		return len(result.Rows), err
	})
}

func TestAnArchiveThatChangesWhileItIsReadGivesNoAnswer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only file")
	}
	key := db.Key{"sample": {Raw: "S1"}, "replicate": {Raw: "1"}}
	for name, read := range map[string]func(backend db.Backend, path string) error{
		"query": func(backend db.Backend, path string) error {
			_, err := Query(context.Background(), backend, QueryRequest{DB: path, Table: "rnaseq_qc"}, ignore)
			return err
		},
		"log": func(backend db.Backend, path string) error {
			_, err := Log(context.Background(), backend, LogRequest{DB: path, Table: "rnaseq_qc", Key: key}, ignore)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := readable(t)
			yesterday := time.Now().Add(-24 * time.Hour)
			if err := os.Chtimes(path, yesterday, yesterday); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o444); err != nil {
				t.Fatal(err)
			}
			if err := read(sqlite.New(), path); err != nil {
				t.Fatalf("reading the archive: %v", err)
			}
			backend := &interleaved{Backend: sqlite.New(), write: func() {
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
				writeReads(t, path, "3")
			}}

			err := read(backend, path)

			var domain *exitcode.Error
			if !errors.As(err, &domain) || domain.Code != "db_busy" {
				t.Errorf("error = %v, want db_busy", err)
			}
		})
	}
}

func TestLogAtRunIsNotMixedWithAWriteThatLandsMidway(t *testing.T) {
	for run, want := range map[int64]string{2: "2", 3: "run_not_found"} {
		path := readable(t)
		backend := &interleaved{Backend: sqlite.New(), write: func() { writeReads(t, path, "3") }}

		result, err := Log(context.Background(), backend, LogRequest{
			DB: path, Table: "rnaseq_qc", Key: db.Key{"sample": {Raw: "S1"}, "replicate": {Raw: "1"}}, AtRun: run,
		}, ignore)

		if backend.write != nil {
			t.Fatal("the write never landed between the two reads")
		}
		got := result.State["reads"].Raw
		var domain *exitcode.Error
		if errors.As(err, &domain) {
			got = domain.Code
		}
		if got != want {
			t.Errorf("--at run:%d with run 3 written midway: %s, want %s", run, got, want)
		}
	}
}

func TestEveryBackendFailureOfTheSearchForOutliersIsReturned(t *testing.T) {
	path := dbtest.ColligoStudy(t, "study.sql")
	change(t, path, `CREATE TABLE qc (sample TEXT UNIQUE, rate REAL)`)
	change(t, path, `INSERT INTO qc VALUES ('a', 1), ('b', 2), ('c', 3), ('d', 4), ('e', 5), ('f', 6), ('g', 7), ('h', 8)`)
	err := writer.Upsert(context.Background(), sqlite.New(), writer.Request{
		DB: path, Table: "qc", Key: db.Key{"sample": {Raw: "SRR0000001"}}, Values: db.Values{"rate": {Raw: "90"}},
		Inputs: []writer.Input{{Path: filepath.Join(filepath.Dir(path), "ena/PRJEB0001/SRR0000001_1.fastq.gz")}},
	}, ignore)
	if err != nil {
		t.Fatal(err)
	}
	limit, _ := db.Number(db.Value{Raw: "3.5"})

	sweepReads(t, func(backend db.Backend) (int, error) {
		result, err := Outliers(context.Background(), backend, OutliersRequest{DB: path, Table: "qc", Field: "rate", Limit: limit, Signals: true}, ignore)
		return len(result.Outliers) + len(result.Signals), err
	})
}
