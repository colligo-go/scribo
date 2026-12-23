package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/colligo-go/scribo/internal/contract"
	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

var colligoTables = []string{"samples", "files", "facts"}

func (b *Backend) colligoPresent(ctx context.Context) (bool, error) {
	if b.colligo != nil {
		return *b.colligo, nil
	}
	created := map[string][]string{}
	for _, table := range colligoTables {
		columns, err := columnNames(ctx, b.read, table)
		if err != nil {
			return false, err
		}
		if len(columns) > 0 {
			created[table] = columns
		}
	}
	present := len(created) == len(colligoTables)
	for _, table := range colligoTables {
		for _, name := range contract.ColligoColumns[table] {
			if present && !slices.Contains(created[table], name) {
				return false, exitcode.New(exitcode.Database, exitcode.CodeContractMismatch,
					fmt.Sprintf("Colligo's table %s has no column %s", table, name),
					"the database was created by an incompatible version of Colligo")
			}
		}
	}
	b.colligo = &present
	return present, nil
}

func columnNames(ctx context.Context, q querier, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (b *Backend) ResolveSample(ctx context.Context, ref string) (string, error) {
	if err := b.guard(); err != nil {
		return "", err
	}
	present, err := b.colligoPresent(ctx)
	if err != nil {
		return "", translate(err)
	}
	if !present {
		return "", exitcode.New(exitcode.Database, exitcode.CodeColligoRequired,
			fmt.Sprintf("sample %q cannot be looked up: the database has no Colligo study (tables samples, files and facts)", ref),
			"without one, name the record by its key")
	}
	var accession string
	err = b.read.QueryRowContext(ctx,
		"SELECT accession FROM samples WHERE accession = ?1 OR id = ?1 ORDER BY accession <> ?1 LIMIT 1", ref).Scan(&accession)
	if errors.Is(err, sql.ErrNoRows) {
		return "", b.unknownSample(ctx, ref)
	}
	return accession, translate(err)
}

func (b *Backend) unknownSample(ctx context.Context, ref string) error {
	var samples int
	var example sql.NullString
	err := b.read.QueryRowContext(ctx, "SELECT count(DISTINCT accession), min(accession) FROM samples").Scan(&samples, &example)
	if err != nil {
		return translate(err)
	}
	known := fmt.Sprintf("samples in the study: %d", samples)
	if example.Valid {
		known += ", such as " + example.String
	}
	return exitcode.New(exitcode.Data, exitcode.CodeUnknownSample,
		fmt.Sprintf("no sample of the Colligo study has the accession or the id %q", ref), known)
}

func (b *Backend) FileAt(ctx context.Context, path string) (db.File, bool, error) {
	if err := b.guard(); err != nil {
		return db.File{}, false, err
	}
	present, err := b.colligoPresent(ctx)
	if err != nil || !present {
		return db.File{}, false, translate(err)
	}
	var file db.File
	var root, modTime sql.NullString
	var size, inode sql.NullInt64
	err = b.read.QueryRowContext(ctx,
		"SELECT blake3_root, path, status, verified_size, verified_mtime, verified_inode FROM files WHERE path = ?", path).
		Scan(&root, &file.Path, &file.Status, &size, &modTime, &inode)
	if errors.Is(err, sql.ErrNoRows) {
		return db.File{}, false, nil
	}
	if err != nil {
		return db.File{}, false, translate(err)
	}
	file.Root = root.String
	if size.Valid && modTime.Valid && inode.Valid {
		file.Verified = &db.Baseline{Size: size.Int64, ModTime: modTime.String, Inode: inode.Int64}
	}
	return file, true, nil
}

func (b *Backend) FastqsOf(ctx context.Context, accession string) ([]string, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	rows, err := b.read.QueryContext(ctx, `SELECT DISTINCT files.path FROM files JOIN samples ON samples.id = files.sample_id
		WHERE samples.accession = ? AND files.format = 'fastq' AND files.status <> 'superseded'
			AND files.path IS NOT NULL AND files.blake3_root IS NOT NULL
		ORDER BY files.path`, accession)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, translate(err)
		}
		paths = append(paths, path)
	}
	return paths, translate(rows.Err())
}

func (b *Backend) FastqReads(ctx context.Context, roots []string) (map[string]db.Reads, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	present, err := b.colligoPresent(ctx)
	if err != nil || !present {
		return nil, translate(err)
	}
	known := map[string]db.Reads{}
	for _, root := range roots {
		reads, isFastq, err := b.fastqReads(ctx, root)
		if err != nil {
			return nil, translate(err)
		}
		if isFastq {
			known[root] = reads
		}
	}
	return known, nil
}

func (b *Backend) fastqReads(ctx context.Context, root string) (db.Reads, bool, error) {
	var fact []byte
	err := b.read.QueryRowContext(ctx, `SELECT value FROM facts
		WHERE root = ? AND kind = 'records' AND extractor_version LIKE 'fastq-%'
		ORDER BY extracted_at DESC, extractor_version DESC LIMIT 1`, root).Scan(&fact)
	if errors.Is(err, sql.ErrNoRows) {
		var isFastq bool
		err := b.read.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM files WHERE blake3_root = ? AND format = 'fastq')", root).Scan(&isFastq)
		return db.Reads{}, isFastq, err
	}
	if err != nil {
		return db.Reads{}, false, err
	}
	var records struct{ Records, Bases *int64 }
	if err := json.Unmarshal(fact, &records); err != nil || records.Records == nil || records.Bases == nil {
		return db.Reads{}, false, exitcode.New(exitcode.Database, exitcode.CodeContractMismatch,
			fmt.Sprintf("the records fact of %s is not the one of CONTRACT.md §3", root), "")
	}
	return db.Reads{Counted: true, Reads: *records.Records, Bases: *records.Bases}, true, nil
}
