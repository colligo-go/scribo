package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/colligo-go/scribo/internal/exitcode"
)

// OpenOptions tunes how a Backend opens a database.
type OpenOptions struct {
	// BusyTimeout is how long, in milliseconds, a connection waits for a
	// lock held by another process before giving up. Zero means 5000.
	BusyTimeout int

	// ReadOnly says that the caller only reads. On a local filesystem the
	// journal mode then stays as it is, because changing it writes to the
	// file. A WAL database that cannot be written, or whose directory
	// cannot, is read as an archive: without locks and without creating
	// files next to it. Every read until Close sees the database at one
	// moment, and a write is an internal error.
	ReadOnly bool
}

// RunMeta describes one execution of the tool, recorded in tool_runs. It
// holds the shape of the command, never an argument value.
type RunMeta struct {
	ToolVersion string
	GitSHA      string
	GoVersion   string
	ArgvShape   string
	Step        string
	Host        string
	ConfigHash  string
}

// HistoryRow is one row of {table}_history, with the old and new values
// back in Value form so that NULL and empty text stay apart.
type HistoryRow struct {
	ID        int64
	RunID     int64
	Field     string
	Source    string
	ChangedAt string
	Old       Value
	New       Value
}

// RunInfo is what log --with-runs shows of the run that wrote a history
// row. Step is empty when the run had none; ExitCode is not valid while the
// run is still open or was interrupted before it closed.
type RunInfo struct {
	ToolVersion string
	Step        string
	ExitCode    sql.NullInt64
}

// WriteMode says what an upsert may do when the record does or does not exist.
type WriteMode int

const (
	// ModeUpsert inserts a new record or updates an existing one.
	ModeUpsert WriteMode = iota
	// ModeInsertOnly refuses to touch an existing record.
	ModeInsertOnly
	// ModeUpdateOnly refuses to create a missing record.
	ModeUpdateOnly
)

// HistorySource says who wrote a history row: Scribo itself, or the
// reconciliation that found a change made behind its back.
type HistorySource int

const (
	SourceScribo HistorySource = iota
	SourceReconciled
)

// FieldChange is one field of one record that a write really changed. Both
// values are the stored form, read back after the write. A new record has a
// NULL OldValue for every field.
type FieldChange struct {
	Field    string
	OldValue Value
	NewValue Value
}

// InputKind tells the two things a result can be made from.
type InputKind string

const (
	// InputFile is a file, known by the BLAKE3 root of its bytes.
	InputFile InputKind = "file"
	// InputResult is another record, as it was when it was used.
	InputResult InputKind = "result"
)

// Input is what a value was made from. Two inputs are the same when both
// fields are: for a file that is the same bytes, wherever they are kept.
type Input struct {
	Kind InputKind
	Root string
}

// InputEdge says that one field of one record depends on an input.
type InputEdge struct {
	Table     string
	RecordKey string
	Field     string
	Input     Input
}

// File is what Colligo keeps of one file. Root is empty for a file it has
// not read yet, and Verified is nil for one that no read has verified.
type File struct {
	Root     string
	Path     string
	Status   string
	Verified *Baseline
}

// Baseline is the stat Colligo took with its last read of a file: the root
// stands for the bytes only while a new stat gives the same. ModTime has the
// layout of CONTRACT.md §3, and Inode is 0 where the system has none.
type Baseline struct {
	Size    int64
	ModTime string
	Inode   int64
}

// Fastq is one FASTQ of a sample, as Colligo keeps it. Root is empty until
// Colligo has read the file. The two mates of a pair have the same PairID,
// which is empty for a FASTQ that stands alone.
type Fastq struct {
	Root   string
	Path   string
	Status string
	PairID string
}

// InvalidFile is a file root that no longer holds, and why. Path is empty
// when Colligo has no file with that root, and so is Accession, the sample
// the file belongs to.
type InvalidFile struct {
	Root      string
	Reason    string
	Path      string
	Accession string
}

// The reasons for a result to be stale, as CONTRACT.md §6 lists them. The
// first three are the status Colligo gave the file.
const (
	ReasonFileStale        = "file_stale"
	ReasonFileInvalid      = "file_invalid"
	ReasonFileSuperseded   = "file_superseded"
	ReasonIdentityMismatch = "identity_mismatch"
	ReasonSampleWithdrawn  = "sample_withdrawn"
	ReasonResultChanged    = "result_changed"
)

// Reads is what Colligo knows of the reads of a FASTQ. Counted is false when
// it has no records fact for it, and then Reads and Bases say nothing.
type Reads struct {
	Counted bool
	Reads   int64
	Bases   int64
}

// Signal is something Scribo saw that casts doubt on an input, for Colligo
// to read. Detail is canonical JSON with the numbers behind it.
type Signal struct {
	Root   string
	Signal string
	Source string
	Detail string
}

// SignalSuspect says that an input gave an impossible result.
const SignalSuspect = "suspect"

// Tx is one BEGIN IMMEDIATE transaction. It does not embed Backend: SQLite
// has no nested transactions, and the narrow interface makes a call to the
// Backend from inside a Tx impossible to write. Reads of the current state
// exist only here, so that no one can read the state they are about to write
// outside the transaction that writes it.
type Tx interface {
	// SelectRow reads the fields of the record the key names. The boolean
	// is false when there is no such record. Two or more matches are an
	// ambiguous_key error, never an arbitrary pick.
	SelectRow(ctx context.Context, table string, key Key, fields []string) (Row, bool, error)

	// ProjectedRow is the state the history asserts for a record: for each
	// field with history, the new value of its last row in (changed_at, id)
	// order. A record with no history, or a table with no {table}_history
	// yet, gives an empty Row and creates nothing.
	ProjectedRow(ctx context.Context, table string, recordKey string) (Row, error)

	// Upsert writes values to the record the key names, as mode allows, and
	// returns the fields whose stored value changed, ordered by field name.
	// Key fields never appear in the result.
	Upsert(ctx context.Context, table string, key Key, values Values, mode WriteMode) ([]FieldChange, error)

	// AppendHistory adds one history row per change under runID.
	AppendHistory(ctx context.Context, table string, recordKey string, changes []FieldChange, runID int64, at time.Time, source HistorySource) error

	// CurrentInputs returns the current edges of each field of a record, as
	// CONTRACT.md §3 defines them: those of the run that added the last one.
	// A field with no edge is not in the map.
	CurrentInputs(ctx context.Context, table, recordKey string) (map[string][]Input, error)

	// AppendInputs adds one edge row per element under runID.
	AppendInputs(ctx context.Context, edges []InputEdge, runID int64, at time.Time) error

	// LastHistoryID returns the id of the last history row of a record, 0
	// when it has none. Ids follow the order of the commits, so any later
	// change of the record has a greater one.
	LastHistoryID(ctx context.Context, table, recordKey string) (int64, error)

	Commit() error

	// Rollback undoes the transaction. It returns nil after a Commit, so
	// that "defer tx.Rollback()" is safe.
	Rollback() error
}

// Backend is the only door to persistence. Handlers never see SQL; they hold
// a Backend and call these methods. The interface grows one slice at a time
// toward the shape in docs/SPEC.md §2, and holds only what is implemented.
type Backend interface {
	// Open opens the database file at path, which must already exist. It
	// resolves the journal mode from the filesystem, applies the contract
	// PRAGMAs to every connection and reads them back.
	Open(ctx context.Context, path string, opts OpenOptions) error

	// Close releases the database. It is safe to call on a Backend that
	// never opened. After reading an archive (see OpenOptions.ReadOnly) it
	// returns db_busy when the file changed meanwhile: what was read cannot
	// be trusted.
	Close() error

	// JournalMode reports the journal mode of the open database, in lower
	// case: "wal" or "delete".
	JournalMode() string

	// Warnings returns what Open found worth telling the user. A Backend
	// never writes to stderr itself; the command layer prints these.
	Warnings() []exitcode.Warning

	// TableExists reports whether a table has exactly this name. SQLite
	// itself takes RNASEQ_QC for rnaseq_qc, but the name also makes the name
	// of the history table and the root of a result, so one table must have
	// one spelling.
	TableExists(ctx context.Context, table string) (bool, error)

	// Tables lists the names of every table of the database, in alphabetical
	// order, without SQLite's own sqlite_ tables. Telling a data table from
	// one that Scribo or Colligo owns is the caller's job.
	Tables(ctx context.Context) ([]string, error)

	// Columns lists the columns of a table in declaration order.
	Columns(ctx context.Context, table string) ([]Column, error)

	// EnsureContractTables creates the contract tables Scribo may create,
	// with the exact DDL of CONTRACT.md, and checks them against it.
	EnsureContractTables(ctx context.Context) error

	// EnsureHistoryTable creates {table}_history and its indexes, and checks
	// an existing one against the DDL of SPEC §4.
	EnsureHistoryTable(ctx context.Context, table string) error

	// UniqueKeys lists the column sets that identify one row of the table:
	// each UNIQUE constraint, each non-partial UNIQUE index over plain
	// columns, and the PRIMARY KEY (an INTEGER PRIMARY KEY included). Column
	// names carry the spelling of the table, each set and the list are
	// sorted, and no set repeats. A table with no unique key gives an empty
	// list.
	UniqueKeys(ctx context.Context, table string) ([][]string, error)

	// SelectRows reads the given fields of every record that matches all
	// the predicates, at most limit records when limit is greater than
	// zero. Records come ordered by the columns of the table's first unique
	// key, or by rowid when it has none, so two reads of the same data give
	// the same order. Values are rendered like the history's. It reads
	// outside any transaction and never feeds the history.
	SelectRows(ctx context.Context, table string, where []Predicate, fields []string, limit int) (Rows, error)

	// ResolveSample returns the accession of the sample that has ref as its
	// accession or its id in Colligo's samples table. The accession is the
	// name of a sample in a result; the id is a hash only Colligo uses. It
	// is a colligo_required error when the database holds no Colligo study.
	ResolveSample(ctx context.Context, ref string) (string, error)

	// FileAt returns the row of Colligo's files table for a path relative to
	// the directory of the database, with "/" as the separator. The boolean
	// is false when there is none, or no Colligo study at all.
	FileAt(ctx context.Context, path string) (File, bool, error)

	// FastqsOf returns the FASTQs Colligo holds or expects for a sample,
	// ordered by path, each path relative to the directory of the database.
	// A file that another replaced is left out.
	FastqsOf(ctx context.Context, accession string) ([]Fastq, error)

	// FastqReads returns the reads of every root that Colligo knows to be a
	// FASTQ, by the format of a file or by a fact of its FASTQ extractor. A
	// root it does not know as one is not in the map. When versions of the
	// extractor disagree, the fact extracted last counts.
	FastqReads(ctx context.Context, roots []string) (map[string]Reads, error)

	// InvalidatedFiles returns every file root that CONTRACT.md §6 calls
	// invalidated, once for each reason and each file that holds it. It is a
	// colligo_required error when the database holds no Colligo study.
	InvalidatedFiles(ctx context.Context) ([]InvalidFile, error)

	// Edges returns the current edges of every record, as CurrentInputs does
	// for one, in the order they were written. Field is empty for an edge of
	// the whole record.
	Edges(ctx context.Context) ([]InputEdge, error)

	// LastHistoryID returns the id of the last history row of a record, 0
	// when it has none. It must not feed a write; Tx.LastHistoryID does that.
	LastHistoryID(ctx context.Context, table, recordKey string) (int64, error)

	// RecordSignals stores signals in input_signals in a transaction of its
	// own: they are about a write that was refused, so they must not go away
	// with it.
	RecordSignals(ctx context.Context, runID int64, signals []Signal) error

	// BeginTx opens a BEGIN IMMEDIATE transaction. While it is open every
	// other Backend method returns an internal error: the pool holds one
	// connection and the call would wait for ever.
	BeginTx(ctx context.Context) (Tx, error)

	// HistoryOf returns the history rows of one record, or of one field of
	// it when field is not empty, in (changed_at, id) order. A table that has
	// no {table}_history yet gives no rows and no error, and nothing is
	// created.
	HistoryOf(ctx context.Context, table, recordKey, field string) ([]HistoryRow, error)

	// RecordExists reports whether a record with this key is in the table.
	// It reads outside any transaction, so its answer must never feed the
	// history; only Tx.SelectRow does that.
	RecordExists(ctx context.Context, table string, key Key) (bool, error)

	// Runs returns the tool_runs details of the given run ids. An id with no
	// row is absent from the map.
	Runs(ctx context.Context, ids []int64) (map[int64]RunInfo, error)

	// LastRowOfRun returns the greatest id that run runID wrote to
	// {table}_history, whatever the record. Ids follow the order of the
	// commits. The boolean is false when the run wrote nothing there, or
	// the table has no history yet.
	LastRowOfRun(ctx context.Context, table string, runID int64) (int64, bool, error)

	// BeginRun records the start of an execution in tool_runs and returns
	// its id. The row is committed at once, so it survives a failed write.
	BeginRun(ctx context.Context, meta RunMeta) (int64, error)

	// EndRun closes a run opened by BeginRun with its exit code. It refuses
	// a run that is not an open Scribo run.
	EndRun(ctx context.Context, runID int64, exitCode int) error
}
