package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

var colligoTables = []string{"samples", "files", "facts"}

func readStudy(ctx context.Context, q querier) (db.Study, error) {
	meta, err := columnNames(ctx, q, "study_meta")
	if err != nil {
		return db.Study{}, err
	}
	if slices.Contains(meta, "key") && slices.Contains(meta, "value") {
		var classification, salt []byte
		err := q.QueryRowContext(ctx, `SELECT (SELECT value FROM study_meta WHERE key = 'classification'),
			(SELECT value FROM study_meta WHERE key = 'salt')`).Scan(&classification, &salt)
		return db.NewStudy(classification, salt), err
	}
	for _, table := range colligoTables {
		exists, err := tableExistsInAnyCase(ctx, q, table)
		if err != nil || !exists {
			return db.Study{}, err
		}
	}
	return db.NewStudy(nil, nil), nil
}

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
		for _, name := range db.ColligoColumns[table] {
			if present && !slices.Contains(created[table], name) {
				return false, exitcode.New(exitcode.Database, exitcode.CodeContractMismatch,
					exitcode.Say("Colligo's table %s has no column %s", exitcode.Public(table), exitcode.Public(name)),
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
		return "", colligoRequired(exitcode.Say("sample %q cannot be looked up", exitcode.Name(ref)), "without one, name the record by its key")
	}
	var accession string
	err = b.read.QueryRowContext(ctx,
		"SELECT accession FROM samples WHERE accession = ?1 OR id = ?1 ORDER BY accession <> ?1 LIMIT 1", ref).Scan(&accession)
	if errors.Is(err, sql.ErrNoRows) {
		return "", b.unknownSample(ctx, ref)
	}
	return accession, translate(err)
}

func colligoRequired(what exitcode.Text, context exitcode.Public) error {
	return exitcode.New(exitcode.Database, exitcode.CodeColligoRequired,
		exitcode.Say("%s: the database has no Colligo study (tables samples, files and facts)", what), context)
}

func (b *Backend) unknownSample(ctx context.Context, ref string) error {
	var samples int
	var example sql.NullString
	err := b.read.QueryRowContext(ctx, "SELECT count(DISTINCT accession), min(accession) FROM samples").Scan(&samples, &example)
	if err != nil {
		return translate(err)
	}
	known := exitcode.Say("samples in the study: %d", samples)
	if example.Valid {
		known = exitcode.Say("%s, such as %s", known, exitcode.Name(example.String))
	}
	return &exitcode.Error{
		Status: exitcode.Data, Code: exitcode.CodeUnknownSample,
		Message: exitcode.Say("no sample of the Colligo study has the accession or the id %q", exitcode.Name(ref)),
		Context: known,
	}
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

func (b *Backend) FastqsOf(ctx context.Context, accession string) ([]db.Fastq, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	rows, err := b.read.QueryContext(ctx, `SELECT DISTINCT ifnull(files.blake3_root, ''), files.path, files.status, ifnull(files.pair_id, '')
		FROM files JOIN samples ON samples.id = files.sample_id
		WHERE samples.accession = ? AND files.format = 'fastq' AND files.status <> 'superseded' AND files.path IS NOT NULL
		ORDER BY files.path`, accession)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()
	var fastqs []db.Fastq
	for rows.Next() {
		var fastq db.Fastq
		if err := rows.Scan(&fastq.Root, &fastq.Path, &fastq.Status, &fastq.PairID); err != nil {
			return nil, translate(err)
		}
		fastqs = append(fastqs, fastq)
	}
	return fastqs, translate(rows.Err())
}

const invalidatedByColligo = `SELECT 1 AS rank, blake3_root AS root, 'file_' || status AS reason, ifnull(path, '') AS path, samples.accession AS accession
	FROM files JOIN samples ON samples.id = files.sample_id
	WHERE blake3_root IS NOT NULL AND status IN ('stale', 'invalid', 'superseded')
UNION
SELECT 3, blake3_root, 'sample_withdrawn', ifnull(path, ''), samples.accession
	FROM files JOIN samples ON samples.id = files.sample_id
	WHERE blake3_root IS NOT NULL AND lower(samples.source_status) <> 'public'`

const invalidatedBySignal = `
UNION
SELECT 2, input_root, 'identity_mismatch', ifnull(path, ''), ifnull(samples.accession, '')
	FROM input_signals LEFT JOIN files ON files.blake3_root = input_root LEFT JOIN samples ON samples.id = files.sample_id
	WHERE signal = 'identity_mismatch' AND input_signals.id IN (
		SELECT max(id) FROM input_signals WHERE signal <> 'suspect' GROUP BY input_root, source)`

func (b *Backend) InvalidatedFiles(ctx context.Context) ([]db.InvalidFile, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	present, err := b.colligoPresent(ctx)
	if err != nil {
		return nil, translate(err)
	}
	if !present {
		return nil, colligoRequired(exitcode.Say("staleness cannot be told"), "")
	}
	signals, err := tableExistsInAnyCase(ctx, b.read, "input_signals")
	if err != nil {
		return nil, err
	}
	invalidated := invalidatedByColligo
	if signals {
		invalidated += invalidatedBySignal
	}
	rows, err := b.read.QueryContext(ctx, "SELECT root, reason, path, accession FROM ("+invalidated+") ORDER BY rank, path, accession, root, reason")
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()
	var files []db.InvalidFile
	for rows.Next() {
		var file db.InvalidFile
		if err := rows.Scan(&file.Root, &file.Reason, &file.Path, &file.Accession); err != nil {
			return nil, translate(err)
		}
		files = append(files, file)
	}
	return files, translate(rows.Err())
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
			exitcode.Say("the records fact of %s is not the one of CONTRACT.md §3", exitcode.Public(root)), "")
	}
	return db.Reads{Counted: true, Reads: *records.Records, Bases: *records.Bases}, true, nil
}
