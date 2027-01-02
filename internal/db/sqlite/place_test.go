package sqlite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func openAt(path string, detect func(string) (FSInfo, error), opts db.OpenOptions) (*Backend, error) {
	backend := New()
	backend.detect = detect
	return backend, backend.Open(context.Background(), path, opts)
}

func exposedStudy(t *testing.T, dump, journalMode string) string {
	t.Helper()
	path := dbtest.ColligoStudy(t, dump)
	execAt(t, path, journalMode, "SELECT 1")
	chmod(t, filepath.Dir(path), 0o755, 0o700)
	return path
}

func TestARestrictedStudyIsRefusedBeforeAnythingIsWrittenToIt(t *testing.T) {
	for _, journalMode := range []string{"wal", "delete"} {
		for name, detect := range map[string]func(string) (FSInfo, error){"local": localFS, "network": networkFS} {
			for _, readOnly := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/to read %v", journalMode, name, readOnly), func(t *testing.T) {
					path := exposedStudy(t, "restricted.sql", journalMode)
					before := filesIn(t, filepath.Dir(path))

					backend, err := openAt(path, detect, db.OpenOptions{ReadOnly: readOnly})

					requireCode(t, err, exitcode.System, "insecure_permissions")
					requireSameFiles(t, filepath.Dir(path), before)
					if study, known := backend.Study(); !known || !study.Restricted {
						t.Errorf("Study = %+v, %v, want the restricted study that was refused", study, known)
					}
				})
			}
		}
	}
}

func TestAnExposedStudyThatIsAllowedIsOpenedWithOneWarning(t *testing.T) {
	path := exposedStudy(t, "restricted.sql", "delete")
	backend := New()
	backend.detect = localFS
	for _, journalMode := range []string{"delete", "wal"} {
		if stored, err := storedJournalMode(path); err != nil || stored != journalMode {
			t.Fatalf("the file is in %s, %v, want %s", stored, err, journalMode)
		}
		if err := backend.Open(context.Background(), path, db.OpenOptions{AllowInsecurePermissions: true}); err != nil {
			t.Fatal(err)
		}
		if warnings := backend.Warnings(); len(warnings) != 1 || warnings[0].Code != "insecure_permissions" {
			t.Errorf("from %s: warnings %v, want one, insecure_permissions", journalMode, warnings)
		}
		if err := backend.Close(); err != nil {
			t.Fatal(err)
		}
	}

	chmod(t, filepath.Dir(path), 0o700, 0o700)
	if err := backend.Open(context.Background(), path, db.OpenOptions{AllowInsecurePermissions: true}); err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	if warnings := backend.Warnings(); len(warnings) != 0 {
		t.Errorf("warnings of a private study: %v, want none", warnings)
	}
}

func TestOnlyARestrictedStudyIsKeptFromOthers(t *testing.T) {
	public := exposedStudy(t, "study.sql", "delete")
	alone := newDatabaseFile(t)
	for name, path := range map[string]string{"a public study": public, "no study": alone} {
		t.Run(name, func(t *testing.T) {
			chmod(t, path, 0o666, 0o600)
			chmod(t, filepath.Dir(path), 0o777, 0o700)

			backend := openBackend(t, path, localFS, db.OpenOptions{})
			if warnings := backend.Warnings(); len(warnings) != 0 {
				t.Errorf("warnings %v, want none", warnings)
			}
			backend.Close()

			_, err := openAt(path, localFS, db.OpenOptions{Restricted: true})
			requireCode(t, err, exitcode.System, "insecure_permissions")
		})
	}
}

func exposedCopyWithItsWal(t *testing.T, path string) string {
	t.Helper()
	copied := filepath.Join(t.TempDir(), "study.db")
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(copied+suffix, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	chmod(t, filepath.Dir(copied), 0o755, 0o700)
	return copied
}

func TestARestrictedStudyOfANetworkIsRefusedBeforeItsWalIsApplied(t *testing.T) {
	path := dbtest.ColligoStudy(t, "restricted.sql")
	writer := openBackend(t, path, localFS, db.OpenOptions{})
	if _, err := writer.db.Exec("CREATE TABLE only_in_the_wal (Sample_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	copied := exposedCopyWithItsWal(t, path)
	before := filesIn(t, filepath.Dir(copied))

	_, err := openAt(copied, networkFS, db.OpenOptions{})

	requireCode(t, err, exitcode.System, "insecure_permissions")
	requireSameFiles(t, filepath.Dir(copied), before)
}

func TestAStudyThatIsOnlyInTheWalOfANetworkIsRefusedToo(t *testing.T) {
	path := newDatabaseFile(t)
	writer := openBackend(t, path, localFS, db.OpenOptions{})
	dump, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "colligo", "restricted.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.db.Exec(string(dump)); err != nil {
		t.Fatal(err)
	}
	copied := exposedCopyWithItsWal(t, path)

	backend, err := openAt(copied, networkFS, db.OpenOptions{})

	requireCode(t, err, exitcode.System, "insecure_permissions")
	if study, known := backend.Study(); !known || !study.Present {
		t.Errorf("Study = %+v, %v, want the one that the -wal holds", study, known)
	}
}

func TestWhatIsNotAFileIsRefusedWithoutWaiting(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "study.db")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{pipe, os.DevNull} {
		for _, readOnly := range []bool{false, true} {
			refused := make(chan error, 1)
			go func() {
				_, err := openAt(path, localFS, db.OpenOptions{ReadOnly: readOnly})
				refused <- err
			}()
			select {
			case err := <-refused:
				if domain := requireCode(t, err, exitcode.System, "io_error"); domain.Message.Shown() != "it is not a regular file" || domain.Context.Shown() != path {
					t.Errorf("%s: %s, %s", path, domain.Message.Shown(), domain.Context.Shown())
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("Open waits for %s", path)
			}
		}
	}
}
