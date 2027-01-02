package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

var _ db.Backend = (*Backend)(nil)

type Backend struct {
	db          *sql.DB
	read        querier
	snapshot    *sql.Tx
	journalMode string
	archive     *archive
	warnings    []exitcode.Warning
	detect      func(string) (FSInfo, error)
	txOpen      bool
	study       *db.Study
	colligo     *bool
}

func New() *Backend {
	return &Backend{detect: detectFS}
}

func (b *Backend) Open(ctx context.Context, path string, opts db.OpenOptions) error {
	if b.db != nil {
		return exitcode.New(exitcode.System, exitcode.CodeInternal, exitcode.Say("backend already open"), "")
	}
	b.study = nil
	absPath, err := filepath.Abs(path)
	if err != nil {
		return classifyFileError(err, path)
	}
	file, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return classifyFileError(err, absPath)
	}
	filesystem, err := b.detect(filepath.Dir(file))
	if err != nil {
		return classifyFileError(err, absPath)
	}
	access, err := b.resolveAccess(file, filesystem, opts.ReadOnly)
	if err != nil {
		return err
	}

	busyTimeout := opts.BusyTimeout
	if busyTimeout == 0 {
		busyTimeout = defaultBusyTimeoutMS
	}

	handle, err := sql.Open("sqlite", buildDSN(file, access, busyTimeout))
	if err != nil {
		return classifyFileError(err, absPath)
	}
	handle.SetMaxOpenConns(1)
	handle.SetMaxIdleConns(1)
	handle.SetConnMaxLifetime(0)

	if err := connect(ctx, handle, busyTimeout); err != nil {
		handle.Close()
		if isNotDatabase(err) {
			b.study = &db.Study{}
		}
		translated := translate(err)
		var domain *exitcode.Error
		if errors.As(translated, &domain) {
			return withPath(domain, absPath)
		}
		return classifyFileError(translated, absPath)
	}
	b.db = handle

	study, err := readStudy(ctx, handle)
	if err == nil {
		study.Restricted = study.Restricted || opts.Restricted
		b.study = &study
		err = b.checkTables(ctx, contractDocument, db.ContractTables...)
	}
	if err != nil {
		b.Close()
		translated := translate(err)
		var domain *exitcode.Error
		if errors.As(translated, &domain) {
			return withPath(domain, absPath)
		}
		return translated
	}
	b.read = handle
	if opts.ReadOnly {
		b.snapshot, err = handle.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			b.Close()
			return translate(err)
		}
		b.read = b.snapshot
	}
	return nil
}

func (b *Backend) resolveAccess(file string, filesystem FSInfo, readOnly bool) (url.Values, error) {
	b.archive, b.warnings, b.colligo = nil, nil, nil
	b.journalMode = "delete"
	if filesystem.Local {
		b.journalMode = "wal"
	}
	if readOnly {
		info, err := os.Stat(file)
		if err != nil {
			return nil, classifyFileError(err, file)
		}
		stored, err := storedJournalMode(file)
		if err != nil {
			return nil, classifyFileError(err, file)
		}
		frozen := stored == "wal" && cannotBeWritten(file)
		switch {
		case frozen && !hasPendingWAL(file):
			b.journalMode, b.archive = stored, &archive{path: file, info: info}
			return url.Values{"mode": {"ro"}, "immutable": {"1"}}, nil
		case filesystem.Local:
			b.journalMode = stored
			return url.Values{"mode": {"rw"}}, nil
		case frozen:
			return nil, exitcode.New(exitcode.System, exitcode.CodePermissionDenied,
				exitcode.Say("%s-wal holds changes that are not in the database yet, and reading them on %s needs permission to write", filepath.Base(file), exitcode.Public(filesystem.Name)),
				"copy the database and its -wal file to a local directory and read the copy")
		}
	}
	if !filesystem.Local {
		b.warnings = append(b.warnings, exitcode.Warning{
			Code:    exitcode.CodeNetworkFilesystem,
			Message: exitcode.Say("database on %s, not a filesystem known to be local: journal mode DELETE instead of WAL", exitcode.Public(filesystem.Name)),
			Context: exitcode.Say("WAL corrupts a database that two machines open; if many jobs write at once, give them a longer --busy-timeout"),
		})
	}
	return url.Values{"mode": {"rw"}, "_journal_mode": {b.journalMode}}, nil
}

func withPath(err *exitcode.Error, path string) *exitcode.Error {
	if err.Context.Shown() != "" {
		return err
	}
	return &exitcode.Error{Status: err.Status, Code: err.Code, Message: err.Message, Context: exitcode.Say("%s", path)}
}

func (b *Backend) Close() error {
	if b.db == nil {
		return nil
	}
	if b.snapshot != nil {
		b.snapshot.Rollback()
	}
	err := b.db.Close()
	b.db, b.read, b.snapshot = nil, nil, nil
	if err == nil && b.archive != nil {
		err = b.archive.unchanged()
	}
	return translate(err)
}

func (b *Backend) JournalMode() string {
	return b.journalMode
}

func (b *Backend) Warnings() []exitcode.Warning {
	return b.warnings
}

func (b *Backend) Study() (db.Study, bool) {
	if b.study == nil {
		return db.Study{}, false
	}
	return *b.study, true
}

func (b *Backend) TableExists(ctx context.Context, table string) (bool, error) {
	if err := b.guard(); err != nil {
		return false, err
	}
	var found int
	err := b.read.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", table).Scan(&found)
	return found == 1, translate(err)
}

func (b *Backend) Tables(ctx context.Context) ([]string, error) {
	if err := b.guard(); err != nil {
		return nil, err
	}
	rows, err := b.read.QueryContext(ctx,
		`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, translate(err)
		}
		names = append(names, name)
	}
	return names, translate(rows.Err())
}

func (b *Backend) guard() error {
	if b.txOpen {
		return exitcode.New(exitcode.System, exitcode.CodeInternal,
			exitcode.Say("backend used while a transaction is open"), "")
	}
	return nil
}

func tableExistsInAnyCase(ctx context.Context, q querier, table string) (bool, error) {
	var found int
	err := q.QueryRowContext(ctx,
		"SELECT 1 FROM sqlite_schema WHERE type='table' AND name = ? COLLATE NOCASE", table).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, translate(err)
	}
	return true, nil
}

func (b *Backend) begin(ctx context.Context) (*sql.Tx, error) {
	if b.snapshot != nil {
		return nil, exitcode.New(exitcode.System, exitcode.CodeInternal,
			exitcode.Say("a database opened to read cannot be written"), "")
	}
	return b.db.BeginTx(ctx, nil)
}

func (b *Backend) inTx(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := b.begin(ctx)
	if err != nil {
		return err
	}
	if err := work(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
