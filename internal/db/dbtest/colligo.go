package dbtest

import (
	"database/sql"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// ColligoStudy lays out, in a directory of its own, one of the studies made
// by Colligo in testdata/colligo, and returns the path of its database. Each
// file gets the modification time its row recorded, and the row the inode of
// the copy, as if Colligo had verified the study here.
func ColligoStudy(t testing.TB, dump string) string {
	t.Helper()
	fixture := filepath.Join(repository(t), "testdata", "colligo")
	dir := t.TempDir()
	path := filepath.Join(dir, "study.db")
	must(t, os.CopyFS(filepath.Join(dir, "ena"), os.DirFS(filepath.Join(fixture, "ena"))))
	statements, err := os.ReadFile(filepath.Join(fixture, dump))
	must(t, err)
	handle, err := sql.Open("sqlite", path)
	must(t, err)
	defer handle.Close()
	_, err = handle.Exec(string(statements))
	must(t, err)

	verified := map[string]string{}
	rows, err := handle.Query("SELECT path, verified_mtime FROM files")
	must(t, err)
	for rows.Next() {
		var name, mtime string
		must(t, rows.Scan(&name, &mtime))
		verified[name] = mtime
	}
	must(t, rows.Err())
	for name, mtime := range verified {
		file := filepath.Join(dir, filepath.FromSlash(name))
		at, err := time.Parse(time.RFC3339Nano, mtime)
		must(t, err)
		must(t, os.Chtimes(file, at, at))
		info, err := os.Stat(file)
		must(t, err)
		_, err = handle.Exec("UPDATE files SET verified_inode = ? WHERE path = ?", int64(info.Sys().(*syscall.Stat_t).Ino), name)
		must(t, err)
	}
	return path
}

func repository(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	must(t, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
