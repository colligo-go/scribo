package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only file")
	}
}

func storedDatabase(t *testing.T, journalMode string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "study.db")
	execAt(t, path, journalMode, "CREATE TABLE t (x INTEGER); INSERT INTO t VALUES (1)")
	yesterday := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(path, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	return path
}

func execAt(t *testing.T, path, journalMode, statements string) {
	t.Helper()
	handle, err := sql.Open("sqlite", "file:"+path+"?_busy_timeout=5000&_journal_mode="+journalMode)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, err := handle.Exec(statements); err != nil {
		t.Fatal(err)
	}
}

func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(filepath.Join(dir, name))
		files[name] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func requireSameFiles(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	if after := filesIn(t, dir); !maps.Equal(after, before) {
		t.Errorf("reading changed the directory: %v before, %v after, or their bytes",
			slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
	}
}

func chmod(t *testing.T, path string, mode, restore os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, restore) })
}

func rowsOf(t *testing.T, backend *Backend) int {
	t.Helper()
	var n int
	if err := backend.read.QueryRowContext(context.Background(), "SELECT count(*) FROM t").Scan(&n); err != nil {
		t.Fatalf("reading: %v", err)
	}
	return n
}

func TestOpenToReadLeavesTheDatabaseAsItIs(t *testing.T) {
	for _, journalMode := range []string{"wal", "delete"} {
		t.Run(journalMode, func(t *testing.T) {
			path := storedDatabase(t, journalMode)
			before := filesIn(t, filepath.Dir(path))

			backend := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})
			if n := rowsOf(t, backend); n != 1 {
				t.Errorf("%d rows, want 1", n)
			}
			if got := backend.JournalMode(); got != journalMode {
				t.Errorf("JournalMode() = %q, want %q, the one of the file", got, journalMode)
			}
			if got := pragma(t, backend, "journal_mode"); got != journalMode {
				t.Errorf("PRAGMA journal_mode = %q, want %q", got, journalMode)
			}
			if err := backend.Close(); err != nil {
				t.Fatal(err)
			}
			requireSameFiles(t, filepath.Dir(path), before)
		})
	}
}

func TestOpenToReadAnArchivedDatabase(t *testing.T) {
	skipAsRoot(t)
	for _, journalMode := range []string{"wal", "delete"} {
		for _, archive := range []struct {
			name            string
			file, directory os.FileMode
		}{{"file", 0o444, 0o755}, {"directory", 0o644, 0o555}, {"both", 0o444, 0o555}} {
			for name, detect := range map[string]func(string) (FSInfo, error){"local": localFS, "network": networkFS} {
				t.Run(fmt.Sprintf("%s/%s/%s", journalMode, archive.name, name), func(t *testing.T) {
					path := storedDatabase(t, journalMode)
					before := filesIn(t, filepath.Dir(path))
					chmod(t, path, archive.file, 0o644)
					chmod(t, filepath.Dir(path), archive.directory, 0o755)

					backend := openBackend(t, path, detect, db.OpenOptions{ReadOnly: true})
					if n := rowsOf(t, backend); n != 1 {
						t.Errorf("%d rows, want 1", n)
					}
					if err := backend.Close(); err != nil {
						t.Errorf("Close: %v", err)
					}
					requireSameFiles(t, filepath.Dir(path), before)
				})
			}
		}
	}
}

func TestAnEmptyWalHoldsNothingBack(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	if err := os.WriteFile(path+"-wal", nil, 0o444); err != nil {
		t.Fatal(err)
	}
	chmod(t, path, 0o444, 0o644)
	chmod(t, filepath.Dir(path), 0o555, 0o755)

	backend := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})

	if n := rowsOf(t, backend); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

func TestArchivedDatabaseNeedsNoJournalModeWarning(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	chmod(t, path, 0o444, 0o644)

	backend := openBackend(t, path, networkFS, db.OpenOptions{ReadOnly: true})

	if warnings := backend.Warnings(); len(warnings) != 0 {
		t.Errorf("Warnings() = %v, want none: the file is read without a journal", warnings)
	}
}

func TestArchivedDatabaseThatChangesWhileItIsRead(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	chmod(t, path, 0o444, 0o644)
	backend := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})
	rowsOf(t, backend)

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	execAt(t, path, "wal", "INSERT INTO t VALUES (2)")

	var domain *exitcode.Error
	if err := backend.Close(); !errors.As(err, &domain) || domain.Code != "db_busy" {
		t.Errorf("Close = %v, want db_busy: the rows were read without a lock", err)
	}
	if err := backend.Close(); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
}

func TestArchivedDatabaseThatDisappearsWhileItIsRead(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	chmod(t, path, 0o444, 0o644)
	backend := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	var domain *exitcode.Error
	if err := backend.Close(); !errors.As(err, &domain) || domain.Code != "file_not_found" {
		t.Errorf("Close = %v, want file_not_found", err)
	}
}

func TestOpenToReadSeesWhatIsStillInTheWal(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	writer := openBackend(t, path, localFS, db.OpenOptions{})
	if _, err := writer.db.Exec("INSERT INTO t VALUES (2)"); err != nil {
		t.Fatal(err)
	}
	chmod(t, path, 0o444, 0o644)

	reader := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})
	if n := rowsOf(t, reader); n != 2 {
		t.Errorf("%d rows, want 2: the second is only in the -wal file", n)
	}
	if err := reader.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestWalLeftByAKilledProcessIsNeverSkipped(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	writer := openBackend(t, path, localFS, db.OpenOptions{})
	if _, err := writer.db.Exec("INSERT INTO t VALUES (2)"); err != nil {
		t.Fatal(err)
	}
	archive := t.TempDir()
	for name, content := range filesIn(t, filepath.Dir(path)) {
		if err := os.WriteFile(filepath.Join(archive, name), []byte(content), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	before := filesIn(t, archive)
	if len(before) != 3 {
		t.Fatalf("the archive holds %v, want the database, its -wal and its -shm", slices.Sorted(maps.Keys(before)))
	}
	chmod(t, archive, 0o555, 0o755)

	local := openBackend(t, filepath.Join(archive, "study.db"), localFS, db.OpenOptions{ReadOnly: true})
	if n := rowsOf(t, local); n != 2 {
		t.Errorf("%d rows, want 2: the second is only in the -wal file", n)
	}
	if err := local.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}

	remote := New()
	remote.detect = networkFS
	err := remote.Open(context.Background(), filepath.Join(archive, "study.db"), db.OpenOptions{ReadOnly: true})
	var domain *exitcode.Error
	if !errors.As(err, &domain) || domain.Code != "permission_denied" {
		t.Errorf("on a network filesystem: %v, want permission_denied, neither WAL nor an answer without the second row", err)
		remote.Close()
	}
	requireSameFiles(t, archive, before)
}

func TestOpenToReadAnEmptyFile(t *testing.T) {
	path := newDatabaseFile(t)

	backend := openBackend(t, path, localFS, db.OpenOptions{ReadOnly: true})

	tables, err := backend.Tables(context.Background())
	if err != nil || len(tables) != 0 {
		t.Errorf("Tables = %v, %v, want none", tables, err)
	}
}

func TestOpenToReadAFolder(t *testing.T) {
	folder := t.TempDir()
	backend := New()
	backend.detect = localFS

	err := backend.Open(context.Background(), folder, db.OpenOptions{ReadOnly: true})

	domain := requireCode(t, err, exitcode.System, "io_error")
	if !strings.Contains(domain.Message.Shown(), "is a directory") {
		t.Errorf("message %q does not say that it is a directory", domain.Message.Shown())
	}
}

func TestOpenToReadWithoutPermissionToRead(t *testing.T) {
	skipAsRoot(t)
	path := storedDatabase(t, "wal")
	chmod(t, path, 0, 0o644)
	backend := New()
	backend.detect = localFS

	err := backend.Open(context.Background(), path, db.OpenOptions{ReadOnly: true})

	var domain *exitcode.Error
	if !errors.As(err, &domain) || domain.Code != "permission_denied" {
		t.Errorf("Open = %v, want permission_denied", err)
	}
}
