package e2e

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files[name] = string(readBytes(t, filepath.Join(dir, name)))
		}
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

func studyToRead(t *testing.T) string {
	t.Helper()
	path := threeWrites(t)
	mustExec(t, path, starTable)
	mustExec(t, path, nearNinety+", ('S10','liver',5)")
	return path
}

func readings(t *testing.T, path string) map[string]result {
	t.Helper()
	readings := map[string]result{
		"query":        runScribo(t, "query", "--db", path, "--table", "rnaseq_qc", "--where", "Mapped_Reads>0"),
		"export":       runScribo(t, "export", "--db", path, "--table", "rnaseq_qc", "--format", "csv"),
		"log":          logS1(t, path, "--with-runs"),
		"log --at run": logS1(t, path, "--at", "run:2"),
		"diff":         runScribo(t, "diff", "--db", path, "--table", "rnaseq_qc", "--run", "1", "--run", "3"),
		"outliers":     outliers(t, path),
	}
	for name, got := range readings {
		if got.ExitCode != 0 || got.Stderr != "" || got.Stdout == "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, got.ExitCode, got.Stdout, got.Stderr)
		}
	}
	return readings
}

func TestArchivedStudyIsReadAsBefore(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only file")
	}
	path := studyToRead(t)
	dir := filepath.Dir(path)
	want := readings(t, path)
	before := filesIn(t, dir)
	for name, mode := range map[string]os.FileMode{path: 0o444, dir: 0o555} {
		if err := os.Chmod(name, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	if got := readings(t, path); !maps.Equal(got, want) {
		t.Errorf("the archived study reads as\n%v\nbefore it was\n%v", got, want)
	}

	requireSameFiles(t, dir, before)
	requireFailure(t, upsertS1(t, path, "Mapped_Reads=1"), 5, "permission_denied")
}

func TestReadingLeavesADatabaseInDeleteModeAsItIs(t *testing.T) {
	t.Parallel()
	path := studyToRead(t)
	mustExec(t, path, "PRAGMA journal_mode = delete")
	before := filesIn(t, filepath.Dir(path))

	readings(t, path)

	requireSameFiles(t, filepath.Dir(path), before)
}
