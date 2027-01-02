package provenance

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
)

const (
	mate     = "ena/PRJEB0001/SRR0000001_1.fastq.gz"
	mateRoot = "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11"
)

func study(t *testing.T, statements ...string) string {
	t.Helper()
	return studyOf(t, "study.sql", statements...)
}

func studyOf(t *testing.T, dump string, statements ...string) string {
	t.Helper()
	path := dbtest.ColligoStudy(t, dump)
	handle, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	for _, statement := range statements {
		if _, err := handle.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return path
}

func open(t *testing.T, database string) db.Backend {
	t.Helper()
	backend := sqlite.New()
	if err := backend.Open(context.Background(), database, db.OpenOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { backend.Close() })
	return backend
}

func requireFile(t *testing.T, database, path string, want File) {
	t.Helper()
	got, err := ResolveFile(context.Background(), open(t, database), database, path)
	if err != nil || got != want {
		t.Errorf("ResolveFile(%s) = %+v, %v\nwant %+v", path, got, err, want)
	}
}

func TestAFileUnderCustodyIsNotRead(t *testing.T) {
	const recorded = "the root Colligo wrote"
	database := study(t, "UPDATE files SET blake3_root = '"+recorded+"'")
	file := filepath.Join(filepath.Dir(database), mate)

	requireFile(t, database, file, File{Root: recorded})

	link := filepath.Join(t.TempDir(), "study")
	if err := os.Symlink(filepath.Dir(database), link); err != nil {
		t.Fatal(err)
	}
	requireFile(t, filepath.Join(link, "study.db"), file, File{Root: recorded})
	requireFile(t, database, filepath.Join(link, mate), File{Root: recorded})
	requireFile(t, filepath.Join(link, "study.db"), filepath.Join(link, mate), File{Root: recorded})

	t.Chdir(filepath.Dir(database))
	requireFile(t, "study.db", mate, File{Root: recorded})
	requireFile(t, "study.db", "./ena/../"+mate, File{Root: recorded})
}

func TestAnAdoptedFileIsUnderCustodyUntilItChanges(t *testing.T) {
	const adopted = "clinic/patient-7_1.fastq.gz"
	database := studyOf(t, "restricted.sql", "UPDATE files SET blake3_root = 'recorded' WHERE origin = 'adopted'")
	file := filepath.Join(filepath.Dir(database), adopted)
	requireFile(t, database, file, File{Root: "recorded"})

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	requireFile(t, database, file, File{Root: "4675f4447cdeee944d0e9eb6af7d4270ea4ebdcfb5b42f28f7abc82d4e1cc7cc", Unverified: "it changed after Colligo verified it"})
}

func TestAMacOSBaselineHasNoInode(t *testing.T) {
	database := study(t, "UPDATE files SET verified_inode = 0, blake3_root = 'recorded'")
	requireFile(t, database, filepath.Join(filepath.Dir(database), mate), File{Root: "recorded"})
}

func TestAFileOutsideCustodyIsHashedAndSaysWhy(t *testing.T) {
	touched := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		statement string
		prepare   func(t *testing.T, file string)
		want      exitcode.Public
	}{
		{"superseded", "UPDATE files SET status = 'superseded', blake3_root = 'recorded'", nil, "its status in Colligo is superseded"},
		{"never verified", "UPDATE files SET verified_size = NULL, blake3_root = 'recorded'", nil, "Colligo has not verified it"},
		{"no root", "UPDATE files SET blake3_root = NULL", nil, "Colligo has not verified it"},
		{"touched", "UPDATE files SET blake3_root = 'recorded'", func(t *testing.T, file string) {
			if err := os.Chtimes(file, touched, touched); err != nil {
				t.Fatal(err)
			}
		}, "it changed after Colligo verified it"},
		{"another size", "UPDATE files SET verified_size = 7, blake3_root = 'recorded'", nil, "it changed after Colligo verified it"},
		{"another inode", "UPDATE files SET verified_inode = 7, blake3_root = 'recorded'", nil, "it changed after Colligo verified it"},
		{"no row", "UPDATE files SET path = 'other.gz' WHERE pair_id IS NOT NULL AND path LIKE '%_1.fastq.gz'", nil, "Colligo has no file at this path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database := study(t, tt.statement)
			file := filepath.Join(filepath.Dir(database), mate)
			if tt.prepare != nil {
				tt.prepare(t, file)
			}
			requireFile(t, database, file, File{Root: mateRoot, Unverified: tt.want})
		})
	}
}

func TestAPathThatOnlyLooksLikeTheRecordedOneIsNotTakenForIt(t *testing.T) {
	database := study(t, "UPDATE files SET blake3_root = 'recorded'")
	directory := filepath.Dir(database)
	elsewhere := t.TempDir()
	for _, dir := range []string{"inner", "ena/PRJEB0001"} {
		if err := os.MkdirAll(filepath.Join(elsewhere, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(elsewhere, mate)
	if err := os.WriteFile(other, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "inner"), filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	const abc = "6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85"

	requireFile(t, database, directory+"/link/../"+mate, File{Root: abc, Unverified: "Colligo has no file at this path"})
}

func TestTheRootIsTheOneColligoComputes(t *testing.T) {
	database := study(t)
	backend := open(t, database)
	for _, name := range []string{mate, "ena/PRJEB0001/SRR0000001_2.fastq.gz", "ena/PRJEB0001/SRR0000002.fastq.gz", "ena/PRJEB0001/SRR0000003.fastq.gz"} {
		recorded, found, err := backend.FileAt(context.Background(), name)
		if err != nil || !found {
			t.Fatal(found, err)
		}
		root, err := hash(context.Background(), filepath.Join(filepath.Dir(database), name))
		if err != nil || root != recorded.Root {
			t.Errorf("%s: root %s, %v, Colligo wrote %s", name, root, err, recorded.Root)
		}
	}
}

func TestAFileLargerThanTheBufferIsReadWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.bam")
	content := []byte(strings.Repeat("0123456789abcdef", (2*readBufferSize+4096)/16))
	root := func() string {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := hash(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := root()
	content[len(content)-1] = 'X'
	if root() == first {
		t.Error("the last byte does not change the root")
	}
}

func TestInputsThatCannotBeRead(t *testing.T) {
	database := study(t)
	directory := t.TempDir()
	regular := filepath.Join(directory, "a.bam")
	if err := os.WriteFile(regular, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(directory, "pipe")
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(directory, "secret.bam")
	if err := os.WriteFile(secret, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(directory, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, path string
		status     int
		code       string
	}{
		{"missing", filepath.Join(directory, "missing.bam"), exitcode.File, "input_not_found"},
		{"below a file", filepath.Join(regular, "x"), exitcode.File, "input_not_found"},
		{"a directory", directory, exitcode.File, "input_not_found"},
		{"a pipe", pipe, exitcode.File, "input_not_found"},
		{"without permission", secret, exitcode.System, "permission_denied"},
		{"a link to itself", loop, exitcode.System, "io_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.path == secret && os.Geteuid() == 0 {
				t.Skip("root reads every file")
			}
			_, err := ResolveFile(context.Background(), open(t, database), database, tt.path)
			var domain *exitcode.Error
			if !errors.As(err, &domain) || domain.Status != tt.status || domain.Code != tt.code || !strings.Contains(domain.Message.Shown(), tt.path) {
				t.Errorf("error = %v, want %s (%d) naming the path", err, tt.code, tt.status)
			}
		})
	}
}

type cancelOnRead struct {
	context.Context
	reads  int
	onRead func(reads int) error
}

func (c *cancelOnRead) Err() error {
	c.reads++
	return c.onRead(c.reads)
}

func TestHashStopsWithTheContextAndRefusesAFileThatChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.bam")
	if err := os.WriteFile(path, make([]byte, 3*readBufferSize), 0o644); err != nil {
		t.Fatal(err)
	}
	stopped := &cancelOnRead{Context: context.Background(), onRead: func(reads int) error {
		if reads == 2 {
			return context.Canceled
		}
		return nil
	}}
	if _, err := hash(stopped, path); !errors.Is(err, context.Canceled) || stopped.reads != 2 {
		t.Errorf("error %v after %d reads, want the cancellation at the second", err, stopped.reads)
	}

	later := time.Now().Add(time.Hour)
	for name, change := range map[string]func() error{
		"grew":    func() error { return os.Truncate(path, 3*readBufferSize+1) },
		"touched": func() error { return os.Chtimes(path, later, later) },
	} {
		growing := &cancelOnRead{Context: context.Background(), onRead: func(reads int) error {
			if reads == 2 {
				return change()
			}
			return nil
		}}
		_, err := hash(growing, path)
		var domain *exitcode.Error
		if !errors.As(err, &domain) || domain.Code != "io_error" || !strings.Contains(domain.Message.Shown(), "changed while it was read") {
			t.Errorf("%s: error = %v", name, err)
		}
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := hash(context.Background(), path); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file removed meanwhile: %v, want a typed error", err)
	}
}

func TestAFailureToReadColligoIsReturned(t *testing.T) {
	database := study(t)
	backend := &dbtest.Failing{Backend: open(t, database), FailNamed: "FileAt"}
	_, err := ResolveFile(context.Background(), backend, database, filepath.Join(filepath.Dir(database), mate))
	if !errors.Is(err, dbtest.ErrInjected) {
		t.Errorf("error = %v, want the injected failure", err)
	}
}
