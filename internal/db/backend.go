package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/colligo-go/scribo/internal/exitcode"
)

type OpenOptions struct {
	// BusyTimeout is in milliseconds, and zero means 5000.
	BusyTimeout int

	// Restricted takes the study for restricted, whatever the database says.
	Restricted bool

	// AllowSyncedPath and AllowInsecurePermissions open a restricted study where
	// CONTRACT.md §2 refuses it, with a warning.
	AllowSyncedPath          bool
	AllowInsecurePermissions bool

	// Trace is told of each statement, without its values, and of the time it
	// took. A restricted study is not opened with one.
	Trace func(statement string, took time.Duration)

	// ReadOnly makes every read until Close see the database at one moment, and
	// a write an internal error.
	ReadOnly bool
}

type RunMeta struct {
	ToolVersion string
	GitSHA      string
	GoVersion   string
	ArgvShape   CommandShape
	Step        string
	Host        string
	ConfigHash  string
}

// CommandShape never holds the value of an argument. Declares has the words
// below, each for what the run said of every value it wrote: one that repeats
// the inputs or the version that were there leaves no other trace of it.
type CommandShape struct {
	Command  string   `json:"command"`
	Flags    []string `json:"flags"`
	Args     int      `json:"args"`
	Declares []string `json:"declares,omitempty"`
}

const (
	DeclaresInputs  = "inputs"
	DeclaresVersion = VersionColumn
)

// VersionColumn is the column of a data table with the version of the tool
// that made the values of the record, all of them.
const VersionColumn = "tool_version"

type HistoryRow struct {
	ID        int64
	RunID     int64
	RecordKey string
	Field     string
	Source    string
	ChangedAt string
	Old       Value
	New       Value
}

type RunInfo struct {
	ToolVersion string
	Step        string
	ExitCode    sql.NullInt64
	Declares    []string
}

type WriteMode int

const (
	ModeUpsert WriteMode = iota
	ModeInsertOnly
	ModeUpdateOnly
)

type HistorySource int

const (
	SourceScribo HistorySource = iota
	SourceReconciled
)

// FieldChange holds both values as they are stored, read back after the
// write, never as the user wrote them.
type FieldChange struct {
	Field    string
	OldValue Value
	NewValue Value
}

type InputKind string

const (
	InputFile   InputKind = "file"
	InputResult InputKind = "result"
)

type Input struct {
	Kind InputKind
	Root string
}

// InputEdge has an empty Field when it is about the whole record.
type InputEdge struct {
	Table     string
	RecordKey string
	Field     string
	Input     Input
}

// RecordedEdge has in LastRow the id of the last row that its run wrote in
// the history of the table, and 0 when it wrote none, because the values were
// already there. The ids of the two tables cannot be compared.
type RecordedEdge struct {
	InputEdge
	RunID      int64
	RecordedAt string
	LastRow    int64
}

// File has an empty Root until Colligo reads the file, and a nil Verified
// until a read verifies it.
type File struct {
	Root     string
	Path     string
	Status   string
	Verified *Baseline
}

// Baseline has its ModTime in the layout of CONTRACT.md §3, and an Inode of
// 0 where the system has none.
type Baseline struct {
	Size    int64
	ModTime string
	Inode   int64
}

// Fastq has an empty Root until Colligo reads the file, and an empty PairID
// when it has no mate.
type Fastq struct {
	Root   string
	Path   string
	Status string
	PairID string
}

// InvalidFile has an empty Path and Accession when Colligo has no file with
// that root.
type InvalidFile struct {
	Root      string
	Reason    string
	Path      string
	Accession string
}

// The SQL of InvalidatedFiles spells all but the last of these on its own,
// the first three as 'file_' || status: a change here must be made there
// too.
const (
	ReasonFileStale        = "file_stale"
	ReasonFileInvalid      = "file_invalid"
	ReasonFileSuperseded   = "file_superseded"
	ReasonIdentityMismatch = "identity_mismatch"
	ReasonSampleWithdrawn  = "sample_withdrawn"
	ReasonResultChanged    = "result_changed"
)

// Reads says nothing in Reads and Bases when Counted is false.
type Reads struct {
	Counted bool
	Reads   int64
	Bases   int64
}

// Signal has canonical JSON in Detail, because Colligo reads it.
type Signal struct {
	Root   string
	Signal string
	Source string
	Detail string
}

const (
	SignalSuspect           = "suspect"
	SignalIdentityConfirmed = "identity_confirmed"
	SignalIdentityMismatch  = "identity_mismatch"
)

// Tx does not embed Backend, because SQLite has no nested transactions. The
// current state is read only here: a write that starts from a state read
// outside its own transaction loses what another process wrote in between.
type Tx interface {
	// SelectRow gives an ambiguous_key error when two records match, never an
	// arbitrary one of them.
	SelectRow(ctx context.Context, table string, key Key, fields []string) (Row, bool, error)

	// ProjectedRow is what the history says of each field: the new value of its
	// last row in (changed_at, id) order.
	ProjectedRow(ctx context.Context, table string, recordKey string) (Row, error)

	// Upsert returns only the fields whose stored value changed, never a key
	// field.
	Upsert(ctx context.Context, table string, key Key, values Values, mode WriteMode) ([]FieldChange, error)

	AppendHistory(ctx context.Context, table string, recordKey string, changes []FieldChange, runID int64, at time.Time, source HistorySource) error

	// CurrentInputs gives, for each field, the edges of the run that added the
	// last one, as CONTRACT.md §3 defines them.
	CurrentInputs(ctx context.Context, table, recordKey string) (map[string][]Input, error)

	AppendInputs(ctx context.Context, edges []InputEdge, runID int64, at time.Time) error

	// LastIdentity is the last word of the source on the identity of a content,
	// the one that counts by CONTRACT.md §4, and false when it said none.
	LastIdentity(ctx context.Context, root, source string) (Signal, bool, error)

	AppendSignals(ctx context.Context, signals []Signal, runID int64, at time.Time) error

	// LastHistoryID is 0 for a record with no history.
	LastHistoryID(ctx context.Context, table, recordKey string) (int64, error)

	// KeyInUse gives the columns of the unique key that the record_keys of the
	// table are made of, and nil when the table has no other or none was used
	// yet. A second one would give a row two histories.
	KeyInUse(ctx context.Context, table string) ([]string, error)

	Commit() error

	// Rollback returns nil after a Commit, so that it can be deferred.
	Rollback() error
}

type Backend interface {
	Open(ctx context.Context, path string, opts OpenOptions) error

	// Close returns db_busy when a database read without locks changed
	// meanwhile: what was read cannot be trusted.
	Close() error

	JournalMode() string

	Warnings() []exitcode.Warning

	// Study is what the last Open read, also one that failed after that and
	// after Close, and false when it could not read it.
	Study() (Study, bool)

	// TableExists compares the exact spelling, which SQLite does not: the name
	// is part of the history table and of the root of a result.
	TableExists(ctx context.Context, table string) (bool, error)

	Tables(ctx context.Context) ([]string, error)

	Columns(ctx context.Context, table string) ([]Column, error)

	EnsureContractTables(ctx context.Context) error

	EnsureHistoryTable(ctx context.Context, table string) error

	// UniqueKeys leaves out partial indexes and indexes over expressions, which
	// do not identify one row.
	UniqueKeys(ctx context.Context, table string) ([][]string, error)

	// KeyInUse must never feed a write: Tx.KeyInUse does that.
	KeyInUse(ctx context.Context, table string) ([]string, error)

	// SelectRows reads outside a write transaction, so it must never feed a
	// write. A limit of 0 is no limit.
	SelectRows(ctx context.Context, table string, where []Predicate, fields []string, limit int) (Rows, error)

	// ResolveSample returns the accession, never the id: a result names its
	// sample by the accession.
	ResolveSample(ctx context.Context, ref string) (string, error)

	// FileAt takes a path relative to the directory of the database, with "/"
	// as the separator.
	FileAt(ctx context.Context, path string) (File, bool, error)

	// FastqsOf leaves out a file that another replaced, and its paths are
	// relative to the directory of the database.
	FastqsOf(ctx context.Context, accession string) ([]Fastq, error)

	// FastqReads has no entry for a root that Colligo does not know as a FASTQ.
	FastqReads(ctx context.Context, roots []string) (map[string]Reads, error)

	// InvalidatedFiles repeats a root for each reason and each file that has
	// it.
	InvalidatedFiles(ctx context.Context) ([]InvalidFile, error)

	// Edges gives only the current edges, as Tx.CurrentInputs defines them.
	Edges(ctx context.Context) ([]InputEdge, error)

	// EdgeHistory gives every edge of the fields of the records, current or
	// not, in the order of the commits.
	EdgeHistory(ctx context.Context, table string, recordKeys []string) ([]RecordedEdge, error)

	// ChangedSince is true when a record has history after the given row, is
	// gone, or is not what its history says, because it was changed outside
	// Scribo. It gives no value: one read outside a Tx must never feed a write.
	ChangedSince(ctx context.Context, columns []Column, table, recordKey string, historyID int64) (bool, error)

	// RecordSignals commits on its own: a signal is about a write that was
	// refused, and must not go away with it.
	RecordSignals(ctx context.Context, runID int64, signals []Signal) error

	// BeginTx takes the only connection of the pool: until the Tx ends, every
	// other method returns an internal error.
	BeginTx(ctx context.Context) (Tx, error)

	// HistoryOf gives the rows of every field when field is empty.
	HistoryOf(ctx context.Context, table, recordKey, field string) ([]HistoryRow, error)

	// HistoryAt gives the last row of each field of each record among those
	// whose id is not greater, in the order of the record and the field.
	HistoryAt(ctx context.Context, table string, id int64) ([]HistoryRow, error)

	// RecordExists must never feed a write: Tx.SelectRow does that.
	RecordExists(ctx context.Context, table string, key Key) (bool, error)

	// Runs has no entry for a run of another tool.
	Runs(ctx context.Context, ids []int64) (map[int64]RunInfo, error)

	// LastRowOfRun gives false for a run that wrote no row in the history of
	// the table, with the last row of the runs before it.
	LastRowOfRun(ctx context.Context, table string, runID int64) (int64, bool, error)

	// BeginRun commits at once, so that the run survives a failed write.
	BeginRun(ctx context.Context, meta RunMeta) (int64, error)

	EndRun(ctx context.Context, runID int64, exitCode int) error
}
