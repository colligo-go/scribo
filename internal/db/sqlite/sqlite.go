package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/place"
)

var _ db.Backend = (*Backend)(nil)

type Backend struct {
	db          *sql.DB
	read        querier
	snapshot    *sql.Tx
	journalMode string
	archive     *archive
	warnings    []exitcode.Warning
	exposed     []exitcode.Warning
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
	b.study, b.exposed = nil, nil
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
	stored, err := storedJournalMode(file)
	if err != nil {
		return classifyFileError(err, absPath)
	}
	access, err := b.resolveAccess(file, stored, filesystem, opts.ReadOnly)
	if err != nil {
		return err
	}
	if opts.BusyTimeout == 0 {
		opts.BusyTimeout = defaultBusyTimeoutMS
	}

	if access.Has("_journal_mode") && stored != b.journalMode {
		err := b.look(ctx, file, filesystem, opts)
		if err == nil {
			err = b.checkRestricted(absPath, file, opts)
		}
		if err != nil {
			return b.failedToOpen(err, absPath)
		}
	}
	var trace *tracer
	if opts.Trace != nil {
		trace = &tracer{}
	}
	b.db, err = openHandle(ctx, file, access, opts.BusyTimeout, trace)
	if err == nil {
		err = b.learnStudy(ctx, b.db, opts)
	}
	if err == nil {
		err = b.checkRestricted(absPath, file, opts)
	}
	if err == nil {
		if trace != nil {
			trace.tell = opts.Trace
		}
		err = b.checkTables(ctx, contractDocument, db.ContractTables...)
	}
	if err != nil {
		return b.failedToOpen(err, absPath)
	}

	b.read = b.db
	if opts.ReadOnly {
		b.snapshot, err = b.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			b.Close()
			return translate(err)
		}
		b.read = b.snapshot
	}
	return nil
}

// look learns of the study before a change of the journal mode writes to the
// file. On a network it reads the file without its -wal, so what it cannot read
// there is left for the connection that applies the -wal.
func (b *Backend) look(ctx context.Context, file string, filesystem FSInfo, opts db.OpenOptions) error {
	access := url.Values{"mode": {"rw"}}
	if !filesystem.Local {
		access = url.Values{"mode": {"ro"}, "immutable": {"1"}}
	}
	handle, err := openHandle(ctx, file, access, opts.BusyTimeout, nil)
	if err == nil {
		defer handle.Close()
		err = b.learnStudy(ctx, handle, opts)
	}
	if !filesystem.Local {
		return nil
	}
	return err
}

func (b *Backend) learnStudy(ctx context.Context, q querier, opts db.OpenOptions) error {
	study, err := readStudy(ctx, q)
	if err != nil {
		return err
	}
	study.Restricted = study.Restricted || opts.Restricted
	b.study = &study
	return nil
}

func (b *Backend) checkRestricted(absPath, file string, opts db.OpenOptions) error {
	if b.study == nil || !b.study.Restricted {
		return nil
	}
	if opts.Trace != nil {
		return exitcode.New(exitcode.Database, exitcode.CodeRestrictedStudy, exitcode.Say("--debug is not for a restricted study"),
			"it would log everything that is done with data under controlled access")
	}
	var err error
	b.exposed, err = place.CheckStudy(absPath, file, place.Allowed{
		SyncedPath: opts.AllowSyncedPath, InsecurePermissions: opts.AllowInsecurePermissions,
	})
	return err
}

func (b *Backend) failedToOpen(err error, absPath string) error {
	b.Close()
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

func (b *Backend) resolveAccess(file, stored string, filesystem FSInfo, readOnly bool) (url.Values, error) {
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
	return slices.Concat(b.warnings, b.exposed)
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
