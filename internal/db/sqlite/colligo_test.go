package sqlite

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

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
			if domain := requireCode(t, err, tt.status, tt.code); !strings.Contains(domain.Message.Shown()+"\n"+domain.Context.Shown(), tt.mention) {
				t.Errorf("message %q context %q, want %q", domain.Message.Shown(), domain.Context.Shown(), tt.mention)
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
	for table, columns := range db.ColligoColumns {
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
	const (
		mate       = "ena/PRJEB0001/SRR0000001_1.fastq.gz"
		verifiedAt = "2026-01-02T15:04:05.123456789Z"
	)
	backend := colligoBackend(t, "UPDATE files SET verified_mtime = '"+verifiedAt+"'")

	file, found, err := backend.FileAt(ctx, mate)
	if err != nil || !found {
		t.Fatalf("FileAt(%s) = %v, %v", mate, found, err)
	}
	if file.Verified == nil || file.Verified.Inode == 0 {
		t.Fatalf("no baseline: %+v", file)
	}
	file.Verified.Inode = 0
	want := db.File{Root: "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11", Path: mate, Status: "done"}
	baseline := db.Baseline{Size: 221, ModTime: verifiedAt}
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

func TestFastqReads(t *testing.T) {
	const (
		mate   = "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11"
		second = "80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d"
		third  = "ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c"
	)
	fact := func(root, version, value, at string) string {
		return fmt.Sprintf("INSERT INTO facts VALUES ('%s', 'records', '%s', CAST('%s' AS BLOB), '%s', 1)", root, version, value, at)
	}
	ctx := context.Background()
	backend := colligoBackend(t,
		fact(mate, "fastq-4", `{"records":1,"bases":2}`, "2020-01-01T00:00:00.000Z"),
		fact(mate, "fastq-99", `{"records":41,"bases":2050}`, "2030-01-01T00:00:00.000Z"),
		fact(mate, "bam-1", `{"records":7,"bases":7}`, "2031-01-01T00:00:00.000Z"),
		fact("bam", "bam-1", `{"records":7,"bases":7}`, "2031-01-01T00:00:00.000Z"),
		fact("gone", "fastq-5", `{"records":9,"bases":90}`, "2026-01-01T00:00:00.000Z"),
		"DELETE FROM facts WHERE root = '"+third+"'")

	got, err := backend.FastqReads(ctx, []string{mate, second, third, "bam", "gone", "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]db.Reads{
		mate:   {Counted: true, Reads: 41, Bases: 2050},
		second: {Counted: true, Reads: 30, Bases: 2100},
		third:  {},
		"gone": {Counted: true, Reads: 9, Bases: 90},
	}
	if !maps.Equal(got, want) {
		t.Errorf("FastqReads = %+v\nwant %+v", got, want)
	}
	if got, err := newQCBackend(t, qcDDL).FastqReads(ctx, []string{mate}); len(got) != 0 || err != nil {
		t.Errorf("without Colligo = %v, %v", got, err)
	}
	for _, value := range []string{"[]", `{"records":1}`, `{"bases":1}`, `{"records":"1","bases":1}`} {
		_, err := colligoBackend(t, fact("x", "fastq-5", value, "2026-01-01T00:00:00.000Z")).FastqReads(ctx, []string{"x"})
		requireCode(t, err, exitcode.Database, "contract_mismatch")
	}
}

func TestFastqsOf(t *testing.T) {
	const directory = "ena/PRJEB0001/"
	mates := []db.Fastq{
		{Root: "3709d7e9a7a83f42b63fa8e8c778f0a5979e68f9cf1aabb6176900d5d1d98e11", Path: directory + "SRR0000001_1.fastq.gz", Status: "done", PairID: "SRR0000001"},
		{Root: "54ae40e72f8906b555f0d2919dfec000b7f92d85cc3e6ab4218932cfc8e0f948", Path: directory + "SRR0000001_2.fastq.gz", Status: "done", PairID: "SRR0000001"},
	}
	with := func(change func(*db.Fastq)) []db.Fastq {
		changed := slices.Clone(mates)
		for i := range changed {
			change(&changed[i])
		}
		return changed
	}
	replaced := openBackend(t, dbtest.ColligoStudy(t, "replaced.sql"), localFS, db.OpenOptions{})
	tests := []struct {
		name      string
		backend   *Backend
		accession string
		want      []db.Fastq
	}{
		{"a pair", colligoBackend(t), "SRR0000001", mates},
		{"unknown", colligoBackend(t), "SRR9", nil},
		{"replaced", replaced, "SRR0000002", []db.Fastq{
			{Root: "32a688c71ae9ed3d771b0eb9b72c012eedf23a8b9750ac5780b785db531af54e", Path: directory + "4fab9da8/SRR0000002.fastq.gz", Status: "done"}}},
		{"in doubt", colligoBackend(t, "UPDATE files SET status = 'stale'"), "SRR0000001", with(func(f *db.Fastq) { f.Status = "stale" })},
		{"never read", colligoBackend(t, "UPDATE files SET blake3_root = NULL, status = 'pending'"), "SRR0000001", with(func(f *db.Fastq) { f.Root, f.Status = "", "pending" })},
		{"without a path", colligoBackend(t, "UPDATE files SET path = NULL WHERE path LIKE '%_2.fastq.gz'"), "SRR0000001", mates[:1]},
		{"another format", colligoBackend(t, "UPDATE files SET format = 'bam'"), "SRR0000001", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.backend.FastqsOf(context.Background(), tt.accession)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("FastqsOf(%s) = %v, %v, want %v", tt.accession, got, err, tt.want)
			}
		})
	}
}

func TestInvalidatedFiles(t *testing.T) {
	const (
		directory = "ena/PRJEB0001/"
		root2     = "80d70188038ac8e31edd8ff7a93779045ddb5093832ed9220f0768ee6efa504d"
		root3     = "ae34dc241eaef38f8cdfe5b792540ca7849598ccee6bb5d1d8b390fcaed03c1c"
	)
	ctx := context.Background()
	second := db.InvalidFile{Root: root2, Path: directory + "SRR0000002.fastq.gz", Accession: "SRR0000002"}
	because := func(file db.InvalidFile, reason string) db.InvalidFile {
		file.Reason = reason
		return file
	}
	status := func(value string) string {
		return "UPDATE files SET status = '" + value + "' WHERE blake3_root = '" + root2 + "'"
	}
	withdrawn := func(value string) string {
		return "UPDATE samples SET source_status = " + value + " WHERE accession = 'SRR0000002'"
	}
	saidBy := func(source, root, kind string) string {
		return "INSERT INTO input_signals (run_id, input_root, signal, source, detail, created_at) VALUES (1, '" + root + "', '" + kind + "', '" + source + "', '{}', '')"
	}
	signal := func(root, kind string) string { return saidBy("somalier", root, kind) }
	tests := []struct {
		name       string
		statements []string
		want       []db.InvalidFile
	}{
		{"none", nil, nil},
		{"stale", []string{status("stale")}, []db.InvalidFile{because(second, "file_stale")}},
		{"invalid", []string{status("invalid")}, []db.InvalidFile{because(second, "file_invalid")}},
		{"superseded", []string{status("superseded")}, []db.InvalidFile{because(second, "file_superseded")}},
		{"being read again", []string{status("verifying")}, nil},
		{"never read", []string{"UPDATE files SET status = 'invalid', blake3_root = NULL"}, nil},
		{"withdrawn", []string{withdrawn("'suppressed'")}, []db.InvalidFile{because(second, "sample_withdrawn")}},
		{"public in capitals", []string{withdrawn("'PUBLIC'")}, nil},
		{"a source that gives no status", []string{withdrawn("NULL")}, nil},
		{"a signal", []string{signal(root2, "identity_mismatch"), signal(root2, "identity_mismatch"), signal(root3, "suspect"), signal(root3, "identity_confirmed")},
			[]db.InvalidFile{because(second, "identity_mismatch")}},
		{"a mismatch taken back", []string{signal(root2, "identity_mismatch"), signal(root2, "identity_confirmed")}, nil},
		{"a mismatch after a confirmation", []string{signal(root2, "identity_confirmed"), signal(root2, "identity_mismatch")}, []db.InvalidFile{because(second, "identity_mismatch")}},
		{"a mismatch before a mark that is not of identity", []string{signal(root2, "identity_mismatch"), signal(root2, "suspect")}, []db.InvalidFile{because(second, "identity_mismatch")}},
		{"a mismatch that another tool does not see", []string{signal(root2, "identity_mismatch"), saidBy("ngscheckmate", root2, "identity_confirmed")},
			[]db.InvalidFile{because(second, "identity_mismatch")}},
		{"two tools, one taken back", []string{signal(root2, "identity_mismatch"), saidBy("ngscheckmate", root2, "identity_mismatch"), signal(root2, "identity_confirmed")},
			[]db.InvalidFile{because(second, "identity_mismatch")}},
		{"a mismatch of another content taken back", []string{signal(root2, "identity_mismatch"), signal(root3, "identity_mismatch"), signal(root3, "identity_confirmed")},
			[]db.InvalidFile{because(second, "identity_mismatch")}},
		{"a signal about a file Colligo does not have", []string{signal("bam", "identity_mismatch")}, []db.InvalidFile{{Root: "bam", Reason: "identity_mismatch"}}},
		{"every reason, the state of the file first", []string{signal(root2, "identity_mismatch"), withdrawn("'dead'"), status("invalid")},
			[]db.InvalidFile{because(second, "file_invalid"), because(second, "identity_mismatch"), because(second, "sample_withdrawn")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := colligoBackend(t)
			if tt.name != "none" {
				if err := backend.EnsureContractTables(ctx); err != nil {
					t.Fatal(err)
				}
			}
			for _, statement := range tt.statements {
				if _, err := backend.db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			got, err := backend.InvalidatedFiles(ctx)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("InvalidatedFiles = %+v, %v\nwant %+v", got, err, tt.want)
			}
		})
	}
	_, err := newQCBackend(t, qcDDL).InvalidatedFiles(ctx)
	requireCode(t, err, exitcode.Database, "colligo_required")
}

func TestIsPublic(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name      string
		statement string
		want      bool
	}{
		{"as Colligo writes it", "SELECT 1", true},
		{"restricted", "UPDATE study_meta SET value = CAST('restricted' AS BLOB) WHERE key = 'classification'", false},
		{"without a classification", "DELETE FROM study_meta WHERE key = 'classification'", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := colligoBackend(t, tt.statement).IsPublic(ctx); got != tt.want || err != nil {
				t.Errorf("IsPublic = %v, %v, want %v", got, err, tt.want)
			}
		})
	}
	_, err := newQCBackend(t, qcDDL).IsPublic(ctx)
	requireCode(t, err, exitcode.Database, "colligo_required")
}
