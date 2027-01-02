package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func requireCode(t *testing.T, err error, status int, code string) *exitcode.Error {
	t.Helper()
	var domain *exitcode.Error
	if !errors.As(err, &domain) {
		t.Fatalf("error = %v, want an *exitcode.Error", err)
	}
	if domain.Status != status || domain.Code != code {
		t.Errorf("got status %d code %q (%s), want %d %q", domain.Status, domain.Code, domain.Message.Shown(), status, code)
	}
	return domain
}

func TestBusyDatabaseIsTyped(t *testing.T) {
	path := newDatabaseFile(t)
	first := New()
	first.detect = localFS
	if err := first.Open(context.Background(), path, db.OpenOptions{}); err != nil {
		t.Fatal(err)
	}
	first.Close()

	holder, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	conn, err := holder.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")

	backend := openBackend(t, path, localFS, db.OpenOptions{BusyTimeout: 100})
	start := time.Now()
	err = backend.EnsureContractTables(context.Background())
	elapsed := time.Since(start)

	requireCode(t, err, exitcode.System, "db_busy")
	if elapsed > time.Second {
		t.Errorf("EnsureContractTables took %v to fail, want under 1s", elapsed)
	}
}

func TestConstraintFailureIsTyped(t *testing.T) {
	backend := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{})
	if _, err := backend.db.Exec("CREATE TABLE t (x TEXT NOT NULL, y INTEGER)"); err != nil {
		t.Fatal(err)
	}

	_, err := backend.db.Exec("INSERT INTO t (y) VALUES (1)")

	requireCode(t, translate(err), exitcode.Data, "constraint_failed")
}

func TestWhatSQLiteSaysIsHiddenWhenItMayHoldAValue(t *testing.T) {
	path := newDatabaseFile(t)
	execAt(t, path, "delete", `CREATE TABLE study (run TEXT PRIMARY KEY);
		CREATE TABLE qc (x TEXT NOT NULL CHECK (x <> 'patient-7'), u TEXT UNIQUE, n INTEGER, run TEXT REFERENCES study) STRICT;
		CREATE TRIGGER no_patient BEFORE INSERT ON qc WHEN NEW.n = 7 BEGIN SELECT RAISE(ABORT, 'patient-7 is refused'); END;
		INSERT INTO study VALUES ('patient-7');
		INSERT INTO qc (rowid, x, u) VALUES (1, 'a', 'patient-7')`)
	handle, err := sql.Open("sqlite", "file:"+path+"?_foreign_keys=1")
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	tests := []struct {
		name      string
		statement string
		hidden    string
	}{
		{"not null", "INSERT INTO qc (u) VALUES ('patient-7')", "constraint failed: NOT NULL constraint failed: qc.x (1299)"},
		{"unique", "INSERT INTO qc (x, u) VALUES ('a', 'patient-7')", "constraint failed: UNIQUE constraint failed: qc.u (2067)"},
		{"primary key", "INSERT INTO study VALUES ('patient-7')", "constraint failed: UNIQUE constraint failed: study.run (1555)"},
		{"rowid", "INSERT INTO qc (rowid, x) VALUES (1, 'patient-8')", "constraint failed: UNIQUE constraint failed: qc.rowid (2579)"},
		{"type", "INSERT INTO qc (x, n) VALUES ('a', 'patient-7')", "constraint failed: cannot store TEXT value in INTEGER column qc.n (3091)"},
		{"foreign key", "INSERT INTO qc (x, run) VALUES ('a', 'patient-8')", "constraint failed: FOREIGN KEY constraint failed (787)"},
		{"check", "INSERT INTO qc (x) VALUES ('patient-7')", "a CHECK constraint of the table failed"},
		{"trigger", "INSERT INTO qc (x, n) VALUES ('a', 7)", "a trigger of the table refused it"},
		{"any other", "SELECT [patient-7] FROM qc", "SQL logic error (1)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := handle.Exec(tt.statement)
			if err == nil {
				t.Fatal("SQLite accepted it")
			}
			var domain *exitcode.Error
			if !errors.As(translate(err), &domain) {
				t.Fatalf("translate(%v) is not an *exitcode.Error", err)
			}
			if got := domain.Message.Shown(); got != err.Error() {
				t.Errorf("shown %q, want what SQLite said, %q", got, err)
			}
			if got := domain.Message.String(); got != tt.hidden {
				t.Errorf("hidden %q, want %q", got, tt.hidden)
			}
		})
	}

	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	_, err = handle.Exec("INSERT INTO qc (x) VALUES ('a')")
	moved := requireCode(t, translate(err), exitcode.System, "permission_denied")
	if got, want := moved.Message.String(), "attempt to write a readonly database (1032)"; got != want || err.Error() != want {
		t.Errorf("of an error without a detail, hidden %q, want all that SQLite said, %q; it said %q", got, want, err)
	}
}

func TestTranslatePassesOtherErrorsThrough(t *testing.T) {
	plain := errors.New("plain")
	if got := translate(plain); got != plain {
		t.Errorf("translate(plain) = %v", got)
	}
	if translate(nil) != nil {
		t.Error("translate(nil) is not nil")
	}
	typed := exitcode.New(exitcode.Data, exitcode.CodeInvalidValue, exitcode.Say("x"), "")
	if got := translate(typed); got != error(typed) {
		t.Errorf("translate(typed) = %v", got)
	}
}

func TestReadOnlyFileIsPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	path := newDatabaseFile(t)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}

	backend := New()
	backend.detect = localFS
	err := backend.Open(context.Background(), path, db.OpenOptions{})
	if err == nil {
		defer backend.Close()
		err = backend.EnsureContractTables(context.Background())
	}

	requireCode(t, err, exitcode.System, "permission_denied")
}

func TestVerifyPragmasRefusesUnreadableDSN(t *testing.T) {
	err := verifyPragmas(nil, "%zz")

	requireCode(t, err, exitcode.System, "pragma_ineffective")
}

func TestOpenTwiceIsRefused(t *testing.T) {
	backend := openBackend(t, newDatabaseFile(t), localFS, db.OpenOptions{})

	err := backend.Open(context.Background(), newDatabaseFile(t), db.OpenOptions{})

	requireCode(t, err, exitcode.System, "internal")
}
