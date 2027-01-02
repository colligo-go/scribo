package sqlite

import (
	"context"
	"database/sql/driver"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func TestATraceTellsOfEachStatementWithoutItsValues(t *testing.T) {
	var told []string
	backend := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{Trace: func(statement string, took time.Duration) {
		if took <= 0 {
			t.Errorf("%s took %v", statement, took)
		}
		told = append(told, statement)
	}})
	if len(told) == 0 {
		t.Error("nothing was told of the check of the contract tables")
	}
	told = nil
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	must(backend.db.Exec("CREATE TABLE qc (n INTEGER)"))
	insert, err := backend.db.Prepare("INSERT INTO qc VALUES (?)")
	must(insert, err)
	must(insert.Exec(7007))
	must(insert.Exec(7008))
	must(nil, insert.Close())
	var n int
	must(nil, backend.db.QueryRow("SELECT n FROM qc WHERE n > ?", 7007).Scan(&n))
	kept, err := backend.db.Begin()
	must(kept, err)
	must(kept.Exec("UPDATE qc SET n = ?", 7009))
	must(nil, kept.Commit())
	undone, err := backend.db.Begin()
	must(undone, err)
	must(nil, undone.Rollback())
	if _, err := backend.db.Exec("DELETE FROM gone WHERE n = ?", 7007); err == nil {
		t.Error("a statement on a table that is not there ran")
	}
	if rows, err := backend.db.Query("SELECT n FROM gone WHERE n = ?", 7007); err == nil {
		rows.Close()
		t.Error("a query of a table that is not there ran")
	}
	if _, err := backend.db.Prepare("SELECT n FROM gone"); err == nil {
		t.Error("a statement on a table that is not there was prepared")
	}

	want := []string{
		"CREATE TABLE qc (n INTEGER)", "INSERT INTO qc VALUES (?)", "INSERT INTO qc VALUES (?)", "SELECT n FROM qc WHERE n > ?",
		"BEGIN", "UPDATE qc SET n = ?", "COMMIT", "BEGIN", "ROLLBACK", "DELETE FROM gone WHERE n = ?", "SELECT n FROM gone WHERE n = ?",
	}
	if n != 7008 || !slices.Equal(told, want) {
		t.Errorf("read %d, told of %q\nwant %q", n, told, want)
	}
}

type slowRows struct {
	driver.Rows
	left int
}

const pause = 5 * time.Millisecond

func (r *slowRows) Next([]driver.Value) error {
	time.Sleep(pause)
	if r.left--; r.left < 0 {
		return io.EOF
	}
	return nil
}

func (r *slowRows) Close() error {
	time.Sleep(pause)
	return nil
}

func TestATraceCountsTheTimeOfSQLiteAndNotTheOneOfScribo(t *testing.T) {
	const handling = 20 * time.Millisecond
	var told time.Duration
	trace := &tracer{tell: func(_ string, took time.Duration) { told = took }}
	rows := &tracedRows{Rows: &slowRows{left: 3}, trace: trace, took: pause}

	start := time.Now()
	for rows.Next(nil) == nil {
		time.Sleep(handling)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	if least, most := 6*pause, pause+time.Since(start)-3*handling; told < least || told > most {
		t.Errorf("told of %v, want from %v, for the query, 4 reads and the close, to %v", told, least, most)
	}
}

func TestARestrictedStudyIsNotOpenedWithATrace(t *testing.T) {
	for _, journalMode := range []string{"wal", "delete"} {
		for name, detect := range map[string]func(string) (FSInfo, error){"local": localFS, "network": networkFS} {
			t.Run(journalMode+"/"+name, func(t *testing.T) {
				path := dbtest.ColligoStudy(t, "restricted.sql")
				execAt(t, path, journalMode, "SELECT 1")
				before := filesIn(t, filepath.Dir(path))

				_, err := openAt(path, detect, db.OpenOptions{Trace: func(statement string, _ time.Duration) { t.Errorf("told of %s", statement) }})

				if domain := requireCode(t, err, exitcode.Database, "restricted_study"); domain.Message.Shown() != "--debug is not for a restricted study" {
					t.Errorf("message = %s", domain.Message.Shown())
				}
				requireSameFiles(t, filepath.Dir(path), before)
			})
		}
	}
}

func TestATraceHidesNothingOfTheDriver(t *testing.T) {
	opened := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{})
	conn, err := opened.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	err = conn.Raw(func(raw any) error {
		stmt, err := raw.(sqliteConn).PrepareContext(context.Background(), "SELECT 1")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for what, part := range map[string]any{"connection": raw, "statement": stmt} {
			if _, looks := part.(driver.NamedValueChecker); looks {
				return fmt.Errorf("the %s of the driver looks at the values of a statement, and a trace hides it", what)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}
