package sqlite

import (
	"context"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/contract"
	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func colligoBackend(t *testing.T, statements ...string) *Backend {
	t.Helper()
	path := dbtest.ColligoStudy(t, "study.sql")
	for _, statement := range statements {
		execAt(t, path, "wal", statement)
	}
	return openBackend(t, path, localFS, db.OpenOptions{})
}

func TestResolveSample(t *testing.T) {
	const id = "f4cab35ccc55bec4c9d1606a9ea71d76"
	sameRunInAnotherStudy := `INSERT INTO experiments SELECT 'PRJEB0002', source, type, condition, organism, declared_at, fetched_at, expected_file_count, expected_set_hash, status FROM experiments;
		INSERT INTO samples SELECT 'other', 'PRJEB0002', accession, role, replicate, paired, confidence, source_status, source_checked_at FROM samples WHERE accession = 'SRR0000001'`
	tests := []struct {
		name       string
		statements []string
		ref        string
		want       string
	}{
		{"by accession", nil, "SRR0000001", "SRR0000001"},
		{"by id", nil, id, "SRR0000001"},
		{"a run of two studies", []string{sameRunInAnotherStudy}, "SRR0000001", "SRR0000001"},
		{"an accession before an id", []string{"UPDATE samples SET id = 'SRR0000003' WHERE accession = 'SRR0000001'"}, "SRR0000003", "SRR0000003"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := colligoBackend(t, tt.statements...).ResolveSample(context.Background(), tt.ref)
			if err != nil || got != tt.want {
				t.Errorf("ResolveSample(%q) = %q, %v, want %q", tt.ref, got, err, tt.want)
			}
		})
	}
}

func TestResolveSampleRefusals(t *testing.T) {
	tests := []struct {
		name    string
		backend func(t *testing.T) *Backend
		ref     string
		status  int
		code    string
		mention string
	}{
		{"unknown", func(t *testing.T) *Backend { return colligoBackend(t) }, "SRR9", exitcode.Data, "unknown_sample", "samples in the study: 3, such as SRR0000001"},
		{"another letter case", func(t *testing.T) *Backend { return colligoBackend(t) }, "srr0000001", exitcode.Data, "unknown_sample", `"srr0000001"`},
		{"empty study", func(t *testing.T) *Backend {
			return colligoBackend(t, "DELETE FROM files", "DELETE FROM rnaseq_samples", "DELETE FROM samples")
		}, "SRR0000001", exitcode.Data, "unknown_sample", "samples in the study: 0"},
		{"no Colligo", func(t *testing.T) *Backend { return newQCBackend(t, qcDDL) }, "SRR0000001", exitcode.Database, "colligo_required", "samples, files and facts"},
		{"a table of the user called samples", func(t *testing.T) *Backend { return newQCBackend(t, "CREATE TABLE samples (accession TEXT, id TEXT)") }, "SRR0000001", exitcode.Database, "colligo_required", "samples, files and facts"},
		{"another version of Colligo", func(t *testing.T) *Backend { return colligoBackend(t, "ALTER TABLE samples DROP COLUMN source_status") }, "SRR0000001", exitcode.Database, "contract_mismatch", "samples has no column source_status"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.backend(t).ResolveSample(context.Background(), tt.ref)
			if domain := requireCode(t, err, tt.status, tt.code); !strings.Contains(domain.Message+"\n"+domain.Context, tt.mention) {
				t.Errorf("message %q context %q, want %q", domain.Message, domain.Context, tt.mention)
			}
		})
	}
}

func TestColligoIsLookedForOncePerDatabase(t *testing.T) {
	ctx := context.Background()
	backend := colligoBackend(t)
	if _, err := backend.ResolveSample(ctx, "SRR0000001"); err != nil {
		t.Fatal(err)
	}
	if err := backend.Close(); err != nil {
		t.Fatal(err)
	}
	if err := backend.Open(ctx, newDatabaseFile(t), db.OpenOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err := backend.ResolveSample(ctx, "SRR0000001")
	requireCode(t, err, exitcode.Database, "colligo_required")
}

func TestColligoColumnsAreOnesColligoCreates(t *testing.T) {
	backend := colligoBackend(t)
	for table, columns := range contract.ColligoColumns {
		created, err := backend.Columns(context.Background(), table)
		if err != nil {
			t.Fatal(err)
		}
		byName := columnIndex(created)
		for _, name := range columns {
			if _, ok := byName[name]; !ok {
				t.Errorf("Colligo's %s has no column %s", table, name)
			}
		}
	}
}

func TestFileAt(t *testing.T) {
	ctx := context.Background()
	const mate = "ena/PRJEB0001/SRR0000001_1.fastq.gz"
	backend := colligoBackend(t)

	file, found, err := backend.FileAt(ctx, mate)
	if err != nil || !found {
		t.Fatalf("FileAt(%s) = %v, %v", mate, found, err)
	}
	if file.Verified == nil || file.Verified.Inode == 0 {
		t.Fatalf("no baseline: %+v", file)
	}
	file.Verified.Inode = 0
	want := db.File{Root: "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11", Path: mate, Status: "done"}
	baseline := db.Baseline{Size: 221, ModTime: "2026-12-23T20:45:51.498826875Z"}
	if *file.Verified != baseline {
		t.Errorf("baseline = %+v, want %+v", *file.Verified, baseline)
	}
	if file.Verified = nil; file != want {
		t.Errorf("file = %+v, want %+v", file, want)
	}

	if _, found, err := backend.FileAt(ctx, "ena/other.fastq.gz"); found || err != nil {
		t.Errorf("a path Colligo has no file at: %v, %v", found, err)
	}
	if _, found, err := newQCBackend(t, qcDDL).FileAt(ctx, mate); found || err != nil {
		t.Errorf("a database without Colligo: %v, %v", found, err)
	}
	never := colligoBackend(t, "UPDATE files SET blake3_root = NULL, verified_mtime = NULL, status = 'pending'")
	if file, found, err := never.FileAt(ctx, mate); !found || err != nil || file != (db.File{Path: mate, Status: "pending"}) {
		t.Errorf("a file never read = %+v, %v, %v", file, found, err)
	}
	changed := colligoBackend(t, "ALTER TABLE samples DROP COLUMN source_status")
	_, _, err = changed.FileAt(ctx, mate)
	requireCode(t, err, exitcode.Database, "contract_mismatch")
}
