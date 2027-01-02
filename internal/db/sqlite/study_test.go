package sqlite

import (
	"context"
	"os"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func TestTheStudyIsReadWhenTheDatabaseIsOpened(t *testing.T) {
	const runOfTheContract = "01d3012eabdaea74"
	tests := []struct {
		name       string
		dump       string
		statement  string
		opts       db.OpenOptions
		present    bool
		restricted bool
		id         string
	}{
		{name: "public", dump: "study.sql", statement: "SELECT 1", present: true, id: "[REDACTED]"},
		{name: "restricted", dump: "restricted.sql", statement: "SELECT 1", present: true, restricted: true, id: runOfTheContract},
		{name: "restricted, to read", dump: "restricted.sql", statement: "SELECT 1", opts: db.OpenOptions{ReadOnly: true}, present: true, restricted: true, id: runOfTheContract},
		{name: "without a classification", dump: "study.sql", statement: "DELETE FROM study_meta WHERE key = 'classification'", present: true, restricted: true, id: "[REDACTED]"},
		{name: "another classification", dump: "study.sql", statement: "UPDATE study_meta SET value = CAST('open' AS BLOB) WHERE key = 'classification'", present: true, restricted: true, id: "[REDACTED]"},
		{name: "without study_meta", dump: "study.sql", statement: "DROP TABLE study_meta", present: true, restricted: true, id: "[REDACTED]"},
		{name: "another study_meta", dump: "study.sql", statement: "ALTER TABLE study_meta RENAME COLUMN value TO content", present: true, restricted: true, id: "[REDACTED]"},
		{name: "half a salt", dump: "restricted.sql", statement: "UPDATE study_meta SET value = substr(value, 1, 16) WHERE key = 'salt'", present: true, restricted: true, id: "[REDACTED]"},
		{name: "public, and the user says restricted", dump: "study.sql", statement: "SELECT 1", opts: db.OpenOptions{Restricted: true}, present: true, restricted: true, id: "[REDACTED]"},
		{name: "no study", statement: "SELECT 1", id: "[REDACTED]"},
		{name: "no study, and the user says restricted", statement: "SELECT 1", opts: db.OpenOptions{Restricted: true}, restricted: true, id: "[REDACTED]"},
		{name: "a table of the user called samples", statement: "CREATE TABLE samples (accession TEXT)", id: "[REDACTED]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := newDatabaseFile(t)
			if tt.dump != "" {
				path = dbtest.ColligoStudy(t, tt.dump)
			}
			execAt(t, path, "wal", tt.statement)
			backend := openBackend(t, path, localFS, tt.opts)
			if err := backend.Close(); err != nil {
				t.Fatal(err)
			}
			study, known := backend.Study()
			if !known || study.Present != tt.present || study.Restricted != tt.restricted {
				t.Errorf("Study = %+v, %v, want it known, Present %v and Restricted %v", study, known, tt.present, tt.restricted)
			}
			if got := study.Opaque("SRR0000002"); got != tt.id {
				t.Errorf("Opaque = %q, want %q", got, tt.id)
			}
		})
	}
}

func TestTheStudyOfAnOpenThatFailed(t *testing.T) {
	ctx := context.Background()
	half := func(t *testing.T, path string) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, info.Size()/2); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name       string
		status     int
		code       string
		damage     func(t *testing.T, path string)
		known      bool
		restricted bool
	}{
		{"after it was read", exitcode.Database, "contract_mismatch", func(t *testing.T, path string) {
			execAt(t, path, "wal", "CREATE TABLE result_inputs (id INTEGER)")
		}, true, true},
		{"half of the file", exitcode.System, "io_error", half, false, false},
		{"no file", exitcode.File, "file_not_found", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, false, false},
		{"not a database", exitcode.System, "io_error", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("sample\treads\nSRR0000001\t40\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := dbtest.ColligoStudy(t, "restricted.sql")
			backend := openBackend(t, path, localFS, db.OpenOptions{})
			if err := backend.Close(); err != nil {
				t.Fatal(err)
			}
			tt.damage(t, path)
			requireCode(t, backend.Open(ctx, path, db.OpenOptions{}), tt.status, tt.code)
			if study, known := backend.Study(); known != tt.known || study.Restricted != tt.restricted {
				t.Errorf("Study = %+v, %v, want it known %v and Restricted %v", study, known, tt.known, tt.restricted)
			}
		})
	}
}
