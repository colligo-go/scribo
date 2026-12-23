package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func TestAReaderSeesTheDatabaseAtOneMoment(t *testing.T) {
	path := storedDatabase(t, "wal")
	execAt(t, path, "wal", `CREATE TABLE seen (x TEXT UNIQUE); INSERT INTO seen VALUES ('before')`)
	backend := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})
	count := func() int {
		t.Helper()
		rows, err := backend.SelectRows(context.Background(), "seen", nil, []string{"x"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if got := count(); got != 1 {
		t.Fatalf("%d rows, want 1", got)
	}

	execAt(t, path, "wal", `INSERT INTO seen VALUES ('after')`)

	if got := count(); got != 1 {
		t.Errorf("%d rows after a write between two reads, want the 1 of the first read", got)
	}
}

func TestABackendOpenedToReadRefusesToWrite(t *testing.T) {
	backend := openBackend(t, storedDatabase(t, "wal"), localFS, db.OpenOptions{ReadOnly: true})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := backend.BeginTx(ctx)
	requireCode(t, err, exitcode.System, "internal")
	requireCode(t, backend.EnsureContractTables(ctx), exitcode.System, "internal")
}
