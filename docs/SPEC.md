# Scribo — Technical Specification

Declarative document. For the why, see `DESIGN.md`. For everything that is shared with Colligo — database opening, `tool_runs`, `result_inputs`, `input_signals`, invariants and dependency graph —, `CONTRACT.md`, which prevails over this document in case of conflict. Implement from here.

Module: `github.com/colligo-go/scribo`
Go: the same version as Colligo, set by the `go` directive of `go.mod` (today 1.26.12), which CI uses through `go-version-file`. Raised in both repositories together, and always a release the Go team still supports.
SQLite driver: `modernc.org/sqlite`.
CLI: `github.com/spf13/cobra`.

---

## 1. Package structure

```
scribo/
├── main.go                 signals and the exit status
├── internal/
│   ├── cli/                commands, flags, output formats, and what tool_runs records of a command
│   ├── writer/             every write: validation, rules, reconciliation, the transaction
│   ├── reader/             every reading: query, export, log, stale, diff, outliers
│   ├── schema/             a table definition inferred from a file
│   ├── validate/           tables, columns, keys and values against the schema
│   ├── history/            record_key, the changes of a field, the state at a date
│   ├── provenance/         the inputs of a result and the dependency graph
│   ├── rules/              scribo.rules.toml and its checks
│   ├── multiqc/            multiqc_data.json
│   ├── identity/           the files of somalier and NGSCheckMate, against the declared individuals
│   ├── place/              whether a restricted study is where nobody but its owner reaches it
│   ├── db/                 the Backend interface, values and affinity, the DDL of CONTRACT.md
│   │   ├── sqlite/         the only SQL
│   │   └── dbtest/         a Colligo study and a failing backend, for tests
│   ├── exitcode/           statuses, typed codes and their messages
│   ├── imports_test.go     who may import whom
│   └── public_test.go      what a message may show of a restricted study
├── e2e/                    tests that run the compiled binary
└── testdata/
```

Everything is in `internal/`. `cli` talks to the person and calls `writer`, `reader` and `schema`, which do the work on the packages below them. `imports_test.go` keeps the limits that an import could break: only `cli` opens the SQLite backend, only `db/sqlite` and `dbtest` know the driver, `writer` and `reader` do not know each other, and nothing runs another program or uses the network.

Scribo shares no code with Colligo (`DESIGN.md` §5): `db/sqlite/open.go`, `db/sqlite/fsdetect.go` and `db/contract.go` implement `CONTRACT.md` here, and tests check them against a database created by Colligo.

---

## 2. The `db.Backend` interface

All persistence goes through here. SQL never lives in the handlers.

```go
type Backend interface {
    Open(ctx context.Context, path string, opts OpenOptions) error
    Close() error

    JournalMode() string
    Warnings() []exitcode.Warning
    Study() (Study, bool)

    TableExists(ctx context.Context, table string) (bool, error)
    Tables(ctx context.Context) ([]string, error)
    UniqueKeys(ctx context.Context, table string) ([][]string, error)
    KeyInUse(ctx context.Context, table string) ([]string, error)
    Columns(ctx context.Context, table string) ([]Column, error)
    EnsureContractTables(ctx context.Context) error
    EnsureHistoryTable(ctx context.Context, table string) error
    BeginRun(ctx context.Context, meta RunMeta) (int64, error)
    EndRun(ctx context.Context, runID int64, exitCode int) error

    SelectRows(ctx context.Context, table string, where []Predicate, fields []string, limit int) (Rows, error)
    ResolveSample(ctx context.Context, ref string) (string, error)
    FileAt(ctx context.Context, path string) (File, bool, error)
    FastqsOf(ctx context.Context, accession string) ([]Fastq, error)
    FastqReads(ctx context.Context, roots []string) (map[string]Reads, error)
    RecordSignals(ctx context.Context, runID int64, signals []Signal) error
    InvalidatedFiles(ctx context.Context) ([]InvalidFile, error)
    Edges(ctx context.Context) ([]InputEdge, error)
    EdgeHistory(ctx context.Context, table string, recordKeys []string) ([]RecordedEdge, error)
    ChangedSince(ctx context.Context, columns []Column, table, recordKey string, historyID int64) (bool, error)
    HistoryOf(ctx context.Context, table, recordKey, field string) ([]HistoryRow, error)
    HistoryAt(ctx context.Context, table string, id int64) ([]HistoryRow, error)
    RecordExists(ctx context.Context, table string, key Key) (bool, error)
    Runs(ctx context.Context, ids []int64) (map[int64]RunInfo, error)
    LastRowOfRun(ctx context.Context, table string, runID int64) (int64, bool, error)

    BeginTx(ctx context.Context) (Tx, error)
}

type Tx interface {
    SelectRow(ctx context.Context, table string, key Key, fields []string) (Row, bool, error)
    ProjectedRow(ctx context.Context, table string, recordKey string) (Row, error)
    Upsert(ctx context.Context, table string, key Key, values Values, mode WriteMode) ([]FieldChange, error)
    AppendHistory(ctx context.Context, table string, recordKey string, changes []FieldChange, runID int64, at time.Time, source HistorySource) error
    CurrentInputs(ctx context.Context, table, recordKey string) (map[string][]Input, error)
    AppendInputs(ctx context.Context, edges []InputEdge, runID int64, at time.Time) error
    LastHistoryID(ctx context.Context, table, recordKey string) (int64, error)
    KeyInUse(ctx context.Context, table string) ([]string, error)
    LastIdentity(ctx context.Context, root, source string) (Signal, bool, error)
    AppendSignals(ctx context.Context, signals []Signal, runID int64, at time.Time) error
    Commit() error
    Rollback() error
}
```

`SelectRow` returns `false` when no record matches the key and an `ambiguous_key` error (exit 3) when two or more do: the key columns must be `UNIQUE`. It matches with `IS` under the collation of the unique key, so a NULL key value matches a NULL and a `NOCASE` key finds its row in any case, and it reads every column as `+"column"`: the unary plus gives the expression no declared type, so the driver does not turn the text of a `DATE`, `DATETIME` or `TIMESTAMP` column into a `time.Time` that would no longer read back as the same text. `Upsert` reads the record, writes with `INSERT` or `UPDATE`, reads it again and reports the fields whose stored text differs, ordered by field name; a record that did not exist has a NULL old value for every field. `Rollback` after `Commit` returns nil so that `defer tx.Rollback()` is safe.

`SelectRows` serves `query`, `export`, `stale` and `outliers`: it reads outside any transaction and never feeds the history. Columns are read as `+"column"`, like `SelectRow`, and rendered as in §7. The predicates are joined by AND; `OpIsNull` and `OpNotNull` are `IS NULL` and `IS NOT NULL`, `OpNe` is `IS NOT ?` (so a NULL is kept: `!=` is the complement of `=`), and a predicate with `AsText` compares `CAST("column" AS TEXT)` with the value as text. Otherwise the value is bound as in `Coerce` (§7). Records are ordered by the columns of the first unique key (§4) and then by `rowid` when the table has one, so the order is the same on every read; `limit` greater than zero adds `LIMIT`.

`HistoryOf`, `RecordExists`, `Runs`, `LastRowOfRun` and the `KeyInUse` of `Backend` serve `log`, and the same `Runs` and `LastRowOfRun`, with `HistoryAt` and `EdgeHistory`, serve `diff`. None of them feeds the history: they read outside any transaction, and on a table without `{table}_history` they return no rows and create nothing. `LastRowOfRun` says when the run wrote no row in the table and gives the last one of the runs before it. `HistoryAt` gives the last row of each field of each record up to an `id`, and `EdgeHistory` every edge of some records, each with the last row its run wrote in the history of the table: the ids of the two tables are different sequences, and that row is what places an edge among the values.

`LastIdentity` and `AppendSignals` serve the imports of identity (§10). Whether a mismatch is taken back depends on the last word of the same tool, so it is read inside the transaction that writes the next one.

`TableExists` compares the name exactly, as the columns are compared. SQLite ignores the case of ASCII letters in a table name, so `RNASEQ_QC` would reach `rnaseq_qc`, but the name also makes the name of the history table and the root of a result in `result_inputs`: one table with two spellings would have two names there. The error suggests the right one (§10). The tables Scribo owns are looked up as SQLite does, without regard to case, so that a `{table}_history` that already exists under another case goes on being the history of its table.

While a `Tx` is open, every method of the `Backend` returns an `internal` error, because the pool holds one connection and the call would otherwise wait for ever. Every identifier that comes from the user is quoted with `quoteIdent` (double quotes, an embedded quote doubled); values always go as `?` parameters.

`Tx` does not embed `Backend`: a nested transaction does not exist in SQLite, and the narrow interface makes that impossible to write. The reads that feed the history — `SelectRow` and `ProjectedRow` — exist **only** on `Tx`, so that it is impossible to read them outside the transaction that writes. `ChangedSince` compares the same two states for `stale` (§9), outside it, and says only whether they differ.

`Open` takes the path of an existing database file, not a DSN: the DSN is built inside the SQLite backend. A `Backend` never writes to stderr; `Warnings()` returns what `Open` found (a network filesystem, or a restricted study where others reach it, §11) and the command layer prints it. `Study()` gives what the last `Open` learnt of the Colligo study, also after one that refused it and after `Close`, because the message of the error must know what it may name; it is `false` when nothing could be read. `Close` can fail after a reading, when an archive changed meanwhile (§3), so the reading commands return its error and give no answer.

`BeginTx` opens `BEGIN IMMEDIATE` (`_txlock=immediate` in the DSN).

Auxiliary types:

```go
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

type OpenOptions struct {
    BusyTimeout              int
    Restricted               bool
    AllowSyncedPath          bool
    AllowInsecurePermissions bool
    Trace                    func(statement string, took time.Duration)
    ReadOnly                 bool
}

type Study struct {
    Present    bool
    Restricted bool
}

type Column struct {
    Name         string
    DeclaredType string
    Affinity     string
    Nullable     bool
    Declared     bool
    Collation    string
}

type Key    map[string]Value
type Values map[string]Value

type Value struct {
    Raw    string
    IsNull bool
}

type Op int

const (
    OpEq Op = iota
    OpNe
    OpLt
    OpLe
    OpGt
    OpGe
    OpIsNull
    OpNotNull
)

type Predicate struct {
    Field  string
    Op     Op
    Value  Value
    AsText bool
}

type FieldChange struct {
    Field    string
    OldValue Value
    NewValue Value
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

type CommandShape struct {
    Command  string
    Flags    []string
    Args     int
    Declares []string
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

type InputEdge struct {
    Table     string
    RecordKey string
    Field     string
    Input     Input
}

type RecordedEdge struct {
    InputEdge
    RunID      int64
    RecordedAt string
    LastRow    int64
}

type File struct {
    Root     string
    Path     string
    Status   string
    Verified *Baseline
}

type Baseline struct {
    Size    int64
    ModTime string
    Inode   int64
}

type Fastq struct {
    Root   string
    Path   string
    Status string
    PairID string
}

type InvalidFile struct {
    Root      string
    Reason    string
    Path      string
    Accession string
}

type Reads struct {
    Counted bool
    Reads   int64
    Bases   int64
}

const (
    SignalSuspect           = "suspect"
    SignalIdentityConfirmed = "identity_confirmed"
    SignalIdentityMismatch  = "identity_mismatch"
)

type Signal struct {
    Root   string
    Signal string
    Source string
    Detail string
}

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

type Row  map[string]Value
type Rows []Row
```

---

## 3. Opening

Per `CONTRACT.md` §2: filesystem detection, PRAGMAs in the DSN with `_txlock=immediate`, read-back on each connection, check of the contract tables. `SetMaxOpenConns(1)` for the writing process.

- The database must already exist: `Open` checks the file first (`file_not_found`, exit 4; `permission_denied`, exit 5) and the DSN carries `mode=rw`, so the driver never creates a missing file on its own. A symbolic link is followed first, and everything below is about the file it points to.
- The DSN is a `file:` URI built with `net/url`, never by string concatenation, so a path with a space, `#`, `?` or `%` still names the right file. The PRAGMAs go in as the driver's short keys (`_busy_timeout`, `_foreign_keys`, `_journal_mode`, `_synchronous`) next to `_txlock=immediate`; the driver validates all of them before applying any, so a wrong DSN never leaves the database half converted.
- Read-back is a connection hook registered once for the driver: on every new connection it parses the DSN it was given, runs `PRAGMA <name>` for each of the four keys present and compares. A difference is `pragma_ineffective` (exit 5), for example `PRAGMA journal_mode is memory, expected wal`. A DSN without those keys is not checked.
- Taking a database to `WAL` needs its write lock, and SQLite does not apply `busy_timeout` there: it answers `SQLITE_BUSY` at once. `Open` tries again until `--busy-timeout` runs out, so the first writes of a new database may come from several jobs at the same time.
- The contract tables Scribo writes (`tool_runs`, `result_inputs`, `input_signals`) are checked, each one that exists, against a reference, not against a hand-written column list. `Open` runs the DDL of `CONTRACT.md` in a separate in-memory database and compares, in both, `PRAGMA table_info` (name, type, NOT NULL, default, primary key, position), `PRAGMA foreign_key_list` and the `strict` flag of `PRAGMA table_list`. The DDL in `internal/db/contract.go` is the single source of truth, and a test checks that it and the SQL blocks of `CONTRACT.md` are the same. The first difference is named in the `contract_mismatch` message (exit 2) and nothing is written. Known limit: `CHECK` constraints appear in none of these PRAGMAs and are not compared.
- `BeginRun` and `EndRun` each run in their own transaction, so the `tool_runs` row is committed before the write it describes and survives its rollback. `EndRun` only closes an open row whose `tool` is `scribo`; anything else is an `internal` error.
- Filesystem detection is `statfs` on the database directory: the Linux magic numbers of `linux/magic.h` and the macOS `f_fstypename`. Only a filesystem that `CONTRACT.md` §2 lists as local opens in `WAL`; any other, known to be a network or not known at all, opens in `DELETE` and produces a `network_filesystem` warning that names it. Linux and macOS are the only targets.
- `query`, `export`, `log`, `stale`, `diff` and `outliers` open with `ReadOnly`, and leave every byte of the database as it was. Everything one of them reads comes from one read transaction, so a write that another process commits in the middle of a command is not half in its answer. On a local filesystem they do not touch the journal mode (the byte 18 of the file tells which one it is). A `WAL` database that cannot be written, by the permissions of the file, of its directory or of the mount, is an archive: it is opened with `mode=ro&immutable=1`, which needs neither locks nor the `-wal` and `-shm` files that SQLite would otherwise create next to it and could not remove. `Close` compares the size and the modification time with those taken before, and returns `db_busy` when they differ, so nothing is printed from a file that changed while it was read. An archive with a `-wal` file that is not empty holds changes outside the database file: on a local filesystem SQLite reads them as usual; on any other it is `permission_denied` (exit 5), and the message says to copy both files to a local directory.

Then:

1. `Open` reads the class and the salt of the study from `study_meta`. A database with `samples`, `files` and `facts` and without `study_meta` holds a study that says nothing of its class. A restricted one has to obey §11 before anything is written. When the journal mode of the file has to change, the study is read first, on a connection that leaves the mode as it is, so a refused one keeps every byte. One case is left: on a network filesystem that first look does not see a `-wal`, so a study whose class is only there is refused after SQLite has put the `-wal` into the file.
2. A feature that depends on Colligo needs `samples`, `files` and `facts`, all three: a user's own table may have one of those names in a database Colligo never touched. They must then have every column that `CONTRACT.md` §3 says Scribo reads, or it is `contract_mismatch`. It is looked at once, by the first of these features, which reports unavailability instead of failing silently.

---

## 4. Tables that Scribo creates

Those of the contract that it owns — `result_inputs`, `input_signals` — and its part of `tool_runs`, all with the DDL of `CONTRACT.md` §3. Plus one per data table:

```sql
CREATE TABLE IF NOT EXISTS {table}_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      INTEGER NOT NULL REFERENCES tool_runs(id),
    record_key  TEXT NOT NULL,
    field       TEXT NOT NULL,
    old_value   TEXT,
    old_is_null INTEGER NOT NULL,
    new_value   TEXT,
    new_is_null INTEGER NOT NULL,
    source      TEXT NOT NULL CHECK (source IN ('scribo','reconciled')),
    changed_at  TEXT NOT NULL
) STRICT;

CREATE INDEX IF NOT EXISTS idx_{table}_history_record ON {table}_history(record_key, changed_at, id);
CREATE INDEX IF NOT EXISTS idx_{table}_history_field  ON {table}_history(field, changed_at);
CREATE INDEX IF NOT EXISTS idx_{table}_history_run    ON {table}_history(run_id);
```

The data table is never created nor altered.

`old_is_null` and `new_is_null` separate NULL from empty text without depending on a magic value.

`changed_at` never goes back within a record. The order of the history is `(changed_at, id)` and `changed_at` comes from the clock of whoever writes: two cluster nodes with clocks apart, or an NTP step backwards, would give a later write an earlier `changed_at`, and the projection (§6) would pick the wrong value. Before appending, `AppendHistory` reads `max(changed_at)` of the record (through `idx_{table}_history_record`) and writes the later of that and its own time; the fixed format makes string order the order of time, and on a tie `id` decides. The rule is per record: other records keep their own clock.

Key fields never get a history row: they are in the `record_key`. The first row of a record that did not exist has `old_value` NULL and `old_is_null = 1`: the record was not there. A field written as NULL on a record that did not exist changes nothing (NULL to NULL) and so has no row. An existing `{table}_history` is checked against this DDL before anything is created and a different schema is `contract_mismatch`, naming SPEC §4; the data table is never touched.

### `record_key`

A JSON array of `[name, value]` pairs ordered by field name, without spaces, a NULL value as JSON `null`:

```
[["accession","ENCFF001"],["replicate","1"]]
```

Injective by construction: different records never produce the same key.

And one row has one `record_key`: two spellings of a key give the same text exactly when the unique key of the table takes them for the same row. The values come in canonical form (§7), and the text of a column whose unique index is not `BINARY` is folded the way that index compares it: `NOCASE` to upper case, ASCII letters only; `RTRIM` without the spaces at the end. The collation is the one of the index (`PRAGMA index_xinfo`), not of the column, because the index decides which rows can exist side by side. Only the `record_key` is folded: the row keeps the spelling of its first write. `TestARowAndARecordKeyAreTheSameThing` takes SQLite as the judge: it writes every spelling through Scribo and straight into a twin table, for each kind of column and collation, and counts rows and keys.

Encoding decisions, so that the canonical form is the obvious one:

- No HTML escaping: `<`, `>` and `&` are written as they are, not as `\u003c`, `\u003e` and `\u0026`. The encoder is `encoding/json` with `SetEscapeHTML(false)`, and the trailing newline it adds is removed.
- Field names are sorted by their UTF-8 bytes, which is the same as Unicode code point order and never depends on locale: `B` sorts before `a`.
- Escaping inside a string, and nothing else: `"` → `\"`, `\` → `\\`, `\b` `\f` `\n` `\r` `\t` → their short forms, any other byte below `0x20` → `\u00XX` with lowercase hex, U+2028 and U+2029 → `\u2028` and `\u2029`. Every other character, DEL (`0x7f`), `/` and all non-ASCII text included, is written as raw UTF-8.
- A field name, or a value that is not NULL, with invalid UTF-8 is refused with `invalid_value` (exit 3). `encoding/json` would replace each invalid byte with U+FFFD, and two different values would collapse into one key, breaking injectivity. The `Raw` of a NULL value is ignored.
- An empty key (no field) is refused with `usage` (exit 1): a record without a key does not exist.

These rules are part of the canonical form, not a detail of the encoder: `record_key` is stored for good in `{table}_history` and `result_inputs`, and a different spelling of the same record would split its history in silence. `encoding/json` has changed its escaping before (Go 1.22 moved `\b` and `\f` from `\u0008` and `\u000c` to the short forms), so `TestRecordKeyEscapingIsPinned` fixes every rule above byte for byte; a Go release that changes one fails CI, and the answer is an encoder of our own, never a new spelling.

Injectivity is checked by a native fuzz test (`FuzzRecordKey`): every accepted key decodes back to exactly the original, with NULL, `"null"` and `""` kept apart.

### The key is a unique key of the table

The fields given as the key must be exactly the columns of one unique key of the data table, compared by name without regard to case: no column missing, none extra. A unique key is a `UNIQUE` constraint, a non-partial `UNIQUE` index whose columns are plain columns, or the `PRIMARY KEY` (an `INTEGER PRIMARY KEY` counts). A partial index does not guarantee uniqueness over the whole table and an index on an expression names no column, so neither is one. Nor is an index that compares a column under another collation than an older unique index of the table does: a column is compared in one way, that of the oldest.

- A key that is not exactly one of them → `key_mismatch`, exit 2, naming the closest unique key of the table (the one with the smallest symmetric difference; a tie goes to the first) and what is missing or extra, with its columns in alphabetical order: `the key of rnaseq_qc is (replicate, sample); replicate is missing`. With more than one unique key, the context lists them all: `unique keys: (id); (replicate, sample)`.
- A table with no `UNIQUE` constraint and no `PRIMARY KEY` → `no_unique_key`, exit 2, suggesting one.
- A table with more than one unique key is kept by the first one used: `id INTEGER PRIMARY KEY` beside `sample TEXT UNIQUE` names each row in two ways. Once the history of the table, or an edge of `result_inputs`, names a record of it by one key, any other is `key_mismatch`, exit 2: `the records of qc are kept by (sample), not by (id)`. One write cannot use two either. The key in use is read inside the transaction (§5), so two first writes at the same moment do not choose two. Where two were used before this rule, the one of the oldest history row stays. A key the table no longer has does not count, so rebuilding the table without the key in use is the way to change to another.

Why: one row must have one `record_key`. A partial key (`sample` alone when the key is `sample, replicate`) still finds the row when only one matches, so the write succeeds, but its history goes under a second `record_key`; the record's history splits, and the next write with the full key reconciles a change that Scribo itself made. Two whole keys split it as well, and what was built on the record by one name would not see it change by the other. The rule holds for every command that takes `--key`: `upsert` and `log` in Slice 1, and every later one. `ambiguous_key` stays as a defence that this rule makes unreachable.

---

## 5. Flow of a write

Validation outside the transaction. State and write inside.

```
1.  validate flags                                   error → exit 1
2.  open Backend (§3)                                error → exit 5
3.  TableExists                                      false → exit 2, table_not_found
4.  Columns; validate that every field exists        missing → exit 2, column_not_found, suggestion (§10)
    and that the key is a unique key (§4)             otherwise → exit 2, key_mismatch or no_unique_key
5.  coerce values according to affinity              failure → exit 3, invalid_value
6.  resolve --sample, if any                         failure → exit 3, unknown_sample
7.  load scribo.rules.toml, if any                   failure → exit 4, invalid_rules
8.  resolve --input into roots                       failure → exit 4, input_not_found
9.  EnsureContractTables, EnsureHistoryTable         once per process, cached
10. BeginRun                                         returns run_id
11. BeginTx                                          BEGIN IMMEDIATE
12. KeyInUse                                         another key in use (§4) → exit 2, key_mismatch
    SelectRow and ProjectedRow                       current and projected state, inside the transaction
13. reconcile divergence                             FieldChange with source=reconciled
14. Upsert                                           FieldChange of the fields that changed
15. evaluate rules (§8) over the resulting state     violation → exit 3, invariant_violated
16. AppendHistory, CurrentInputs, AppendInputs       same run_id
17. Commit
18. EndRun                                           ended_at and exit_code
```

Error from 11 on → Rollback, message on stderr, appropriate exit code, `EndRun` with the code.

An `EndRun` that fails never changes the exit code: after a failed write it is a warning beside the error, and after the `Commit` of step 17 it is a warning and the command exits 0, since the data and its history are written. The run then stays with `ended_at` NULL.

`argv_shape` (step 10) is a JSON object with the shape of the command and no value of it: `{"command":"scribo upsert","flags":["db","input","key","table"],"args":1,"declares":["inputs"]}`. `flags` has the names of the flags given, sorted, and `args` the number of positional arguments. `declares` is there when the run said something of **every** value it writes: `inputs` when each one has an `--input`, `tool_version` when each record has one, even NULL. A run that repeats the inputs or the version that were already there leaves no other trace of having said them, because neither is stored twice (`CONTRACT.md` §3): without `declares`, `diff` (§10) could not tell a value whose origin is the same as before from one whose origin nobody declared.

An error before 10 writes nothing. An error from 11 on leaves the data table, its history, `result_inputs` and `input_signals` as they were, and exactly one new `tool_runs` row with a non-zero `exit_code`: the failed run is recorded, its effects are not. The one exception is the `suspect` signal of a violated invariant (§8), stored on purpose in a transaction of its own.

`--batch` iterates the lines inside the same transaction. An error on any line → total ROLLBACK, message naming the line. `ingest multiqc` (§10) already writes this way, through `writer.UpsertMany`: steps 1–8 for every record, then one run and one transaction for all of them; a single `upsert` is `UpsertMany` with one record.

`--dry-run` runs steps 1–8, skips 9 and 10, and runs 11–15 inside a transaction that ends in Rollback: it creates no contract table and no `{table}_history`, begins no run and appends no history, so it writes nothing at all, `tool_runs` included. It still takes the write lock, so the state it reads is the one a write would find. It prints the `FieldChange` it would record on stdout, the reconciled ones first and then its own, as a header `source  field  old_value  old_is_null  new_value  new_is_null` and one line per change with the escaping of `log`; no change → the header alone. `--format json` prints one object per line, `{"source":…,"field":…,"old":"x"|null,"new":"y"|null}`. It fails with the errors and exit codes of the write (`key_already_exists`, `invalid_value`…). The `history_reconciled` warning is not printed: the reconciliation is in the output, with `source` `reconciled`. The inputs are checked and their roots computed as in a write, and the output does not show them. The rules (§8) are evaluated as in a write, with the same errors and warnings, and no signal is stored.

**Interruption.** `SIGINT` and `SIGTERM` (Ctrl-C, or the scheduler ending a job at its time limit) cancel the command's context. An open transaction rolls back, a run already begun is closed with `EndRun`, and the command exits 5 with `interrupted` (context: `the transaction was rolled back; nothing was written`). `EndRun` always runs on a context detached from the command's (`context.WithoutCancel`), since a cancelled context could not write the exit code. Without a signal it waits for the lock as long as every other step, `--busy-timeout`; a signal, before it or during it, leaves it 5 seconds. The wait for a lock held by another process (`--busy-timeout`) is cut short by the signal as well. A second signal ends the process at once; the database is still safe, since SQLite rolls back an unfinished transaction on the next open, and the run stays with `ended_at` NULL, which is how an interrupted run is recognised.

---

## 6. Gap reconciliation

`ProjectedRow` reconstructs the state that the history asserts. Compared with `SelectRow`, inside the transaction:

- Equal field → nothing.
- Divergent field → a `source='reconciled'` row with `old_value` from the projected and `new_value` from the current, `changed_at` of the detection. Warning on stderr.
- Field with no history at all → a record prior to Scribo's adoption. Ignored.
- Field whose column no longer exists in the data table (dropped with `ALTER TABLE`) → outside reconciliation. Its history stays as it is; there is no current value to compare, and refusing the write would lock the record for good.

- Record deleted from outside (no row for the key) → a `reconciled` row per field with history, `new_value` NULL, unless the projected value is already NULL.

`ProjectedRow` takes, per field, the `new_value` of the last history row of the record in `(changed_at, id)` order: it reads the rows in that order, the one of `idx_{table}_history_record`, and keeps the last of each field. Values are compared in the stored, rendered form (§7): `94.30` written from outside over `94.3` in a `REAL` column is no change.

Reconciliation runs inside the transaction of the write, after `BeginTx` and before `Upsert`, and its rows carry the same `run_id` and the same `changed_at` as the write's own rows. They are appended first and so get the lower ids: the chain `old → new` of every field stays continuous, a `reconciled` row followed by the `scribo` row that starts from its `new_value`.

The warning goes to stderr only after the commit, with code `history_reconciled`, and names the table, the fields and the `record_key`, never a value: `rnaseq_qc: 2 fields changed outside Scribo: Mapped_Reads, note; history reconciled`, or `rnaseq_qc: record deleted outside Scribo; history reconciled`.

Known limit: if the write fails after the reconciliation, the rollback also undoes the `reconciled` rows. The gap is still there and the next successful write to the record detects it again; until then, nothing records that it was seen.

A `log --at` that crosses `reconciled` warns that the state before that point is approximate. Precisely: the state at a moment is, per field, the `new_value` of the last row with `changed_at <= at`, and a field is approximate when its first row after `at` is `reconciled`, because the change made outside Scribo happened at some unknown moment between the last row Scribo knew and the detection. The warning is `history_approximate`, one per field, on stderr. History is never deleted nor rewritten.

---

## 7. Values and affinity

```
FIELD=           Value{Raw: "",     IsNull: false}
FIELD=null       Value{Raw: "null", IsNull: false}
FIELD=abc        Value{Raw: "abc",  IsNull: false}
FIELD=94.3       Value{Raw: "94.3", IsNull: false}
--null FIELD     Value{IsNull: true}
```

There is no magic value: a typed `null` is text. A real NULL only through `--null`, which can be repeated. In the `--batch` formats: TSV and CSV use an empty cell with an explicit `--empty-as-null`, and JSON uses native `null`.

**Coercion on write.** A numeric column and a value that is a decimal number → bound as a number. A value that is not → `invalid_value`, exit 3.

- A numeric column is one with `INTEGER` or `REAL` affinity, or a `NUMERIC` column declared as `NUMERIC` or `DECIMAL`. `DATE`, `DATETIME`, `TIMESTAMP`, `BOOLEAN` and every other type that is `NUMERIC` only by elimination in SQLite's affinity rules are text: a date in text must never become `invalid_value` for not being a number.
- SQLite still turns a text that reads as a number into that number in such a column: `20261106`, but also `007` into 7 and `1.10` into 1.1 in a column declared `STRING`, which is no SQLite type. The number it would store is what is bound, so what is compared is what is stored. A key whose text would change is refused, `invalid_value`: `sample is STRING, and SQLite would store "0012" as the number 12`, because the samples `0012` and `12` would become one record. So is any value too large for a float, such as `12E456`, which SQLite would store as infinity.
- The affinity of a declared type follows the order of SQLite's own rules (`sqlite.org/datatype3.html` §3.1): contains `INT` → `INTEGER`; `CHAR`, `CLOB` or `TEXT` → `TEXT`; `BLOB` or no type → `BLOB`; `REAL`, `FLOA` or `DOUB` → `REAL`; otherwise `NUMERIC`. `ANY`, the flexible type of a `STRICT` table, is `BLOB`.
- The accepted literal is `[+-]?(digits[.digits*]|.digits)([eE][+-]?digits)?`, checked by a regular expression before `strconv` sees the text. `strconv.ParseFloat` alone would accept `NaN`, `Inf`, `0x1A` and `1_000`; those, a leading or trailing space and the empty text are `invalid_value`. An `INTEGER` column takes only `[+-]?digits` that fit in 64 bits, so `94.3`, `1e3` and an overflow are refused. `REAL` always binds a float, so an integer above 2^53 is rounded before it is looked up and not only when it is stored. `NUMERIC` binds an integer when the number is one and fits in 64 bits, as SQLite stores it (`3.0` is 3), and a float otherwise, an overflowing integer such as `10000000000000000000` included.
- What is compared and written to the history is the canonical text of the stored value, not what the user typed: `94.30` over `94.3` in a `REAL` column is no change, and `01` and `1` in an `INTEGER` key are the same record. Integers render in base 10. Floats render with the shortest digits that read back as the same number, by the rule of ECMAScript's `Number.prototype.toString`: plain decimal when `1e-7 <= |v| < 1e21` (`12000000.0` → `12000000`, `1e-7` → `0.0000001`), exponent notation outside it (`1e+21`, `1e-08`). A count in a `REAL` column, as MultiQC writes it (`593374960.0`), so never shows up as `5.9337496e+08` in the history, in `query` or in a `record_key`. Negative zero renders as `0`: SQLite compares it equal to zero, and `-0` read back as an integer would give one record two keys. The canonical form is stable — canonicalizing it again gives the same text — and `FuzzCanonicalIsStable` checks that for every column kind.

**Hints for a refused number.** `invalid_value` names the most likely fix in its context line, and never changes what is accepted. The first rule that matches wins:

- a trailing `%` (`94.3%`) → `drop the % sign: 94.3`;
- commas or spaces grouping thousands, at least two groups (`12,000,000`, `12 000 000`) → `drop the thousands separators: 12000000`;
- one comma and exactly three digits after it (`1,234`), which can be either a decimal comma or a thousands separator → `use a dot as the decimal separator (1.234) or drop the thousands separator (1234)`;
- a comma between digits otherwise (`94,3`) → `use a dot as the decimal separator: 94.3`.

An `INTEGER` column never gets a suggestion it would refuse itself: a `%` or grouping hint whose value has a decimal point drops the value (`drop the % sign`), and the two comma hints are not given at all.

**Comparison.** A filter uses the definition of a numeric column of coercion above. On a numeric column the value must be a number (`invalid_value`, exit 3, with the hints for a refused number) and is compared as a number, so `100 > 90`. On any other column `=` and `!=` compare the exact text, and `>`, `<`, `>=`, `<=` → `untyped_comparison`, exit 2: `run_date is not a numeric column; > would compare text`, suggesting `--force-text`. `--force-text` compares every filter as text, `CAST("column" AS TEXT)`, numeric columns included.

---

## 8. Rules: input × result invariants

File `scribo.rules.toml`, looked up next to the database as it is named (the directory of the link, when it is one) or passed by `--rules`. No file is no rule; a file given to `--rules` must exist (`file_not_found`, exit 4). `upsert` and `ingest` obey it alike.

`tool_runs.config_hash` holds the BLAKE3 hash of what the rules say, and is NULL without a file: the JSON array, without spaces, of the `[table, check]` pairs, with each check in its canonical spelling, sorted and without repetition. A comment or another order of the same rules is the same hash.

```toml
[[rule]]
table = "rnaseq_qc"
check = "Mapped_Reads <= input.reads"

[[rule]]
table = "rnaseq_qc"
check = "Assigned_Reads <= Mapped_Reads"

[[rule]]
table = "rnaseq_qc"
check = "Alignment_Rate in [0, 100]"
```

The file is the part of TOML that this needs, read by Scribo itself: comments, `[[rule]]`, and `table` and `check` as strings on one line, in double quotes (with `\"` and `\\` as the only escapes) or in single quotes (nothing is an escape). Anything else is `invalid_rules` (exit 4) with the line: a rule that is ignored in silence is worse than no rule.

Vocabulary per `CONTRACT.md` §5. A field name goes as it is, dots included (`STAR.uniquely_mapped`), unless it has a space, a comma, a bracket, `<`, `>`, `=` or a quote, reads as a number or starts with `input.`: then it goes in double quotes, with a quote inside doubled. Every column of a rule must exist and be numeric (§7), or the rule is `invalid_rules`; only the rules of the table being written are checked this far. A rule for a table that does not exist checks nothing, and when the name is close to one that does it is a `rule_unavailable` warning that suggests it.

Evaluation over the record's state **after** the intended write, inside the transaction, of the rules that name a field of the write. Numbers are compared exactly, integers beyond 2^53 included.

- Rule satisfied, or its first field NULL → nothing.
- Rule violated → Rollback, `invariant_violated`, exit 3, message with the two numbers and the inputs involved. An import names every value that breaks a rule, not only the first.
- An `input.*` rule on a write that declares no FASTQ, or one whose read count Colligo does not have (`CONTRACT.md` §5), or a rule whose other field is NULL or holds text → not evaluated; `rule_unavailable` warning on stderr with the records, once per rule and reason, never treated as passed. `--require-rules` turns the warning into an error (exit 3), and refuses a write when there is no rules file (`file_not_found`, exit 4) or no rule for its table.

An input is a FASTQ when Colligo has a file with its root and the format `fastq`, or a `records` fact of its FASTQ extractor, or when its name ends in `.fastq` or `.fq`, compressed or not: a FASTQ that Colligo does not know must stop the sum, not be left out of it.

Every violation also generates a `suspect` signal in `input_signals`, with `source = invariant:<rule>`, stored in a transaction of its own after the Rollback — the write of the result does not happen, but the fact that the input produced an impossible result is recorded. The signal goes to the FASTQs for an `input.*` rule and to every file of the write for the others; a write without files has nothing to mark. `detail` holds `field`, `limit`, `record_key`, `table` and `value`. A signal that cannot be stored is a warning beside the error.

---

## 9. Provenance and staleness

### Declaration

`--input PATH`, repeatable. Each path becomes an `input_kind='file'` edge in `result_inputs`, one for each field the write names (`CONTRACT.md` §3):

1. `FileAt(path)`: if the file is in Colligo's `files` with status `done` or `adopted` and its `stat` matches the verification baseline (`CONTRACT.md` §3), it uses the `blake3_root` from there and reads no byte of the file. The row is looked up by the path relative to the directory of the database, as both are named and then with the symbolic links of both followed, and it counts only when the file there and the one given are the same file.
2. Otherwise (no row, another status, no baseline, or a `stat` that differs), it computes the BLAKE3 root in a single read, before the transaction, and warns with `input_unverified` and the reason. The warning comes once per file. A file whose `stat` changes while it is read is an `io_error` (exit 5): its root would stand for bytes that never existed together.

An input that does not exist, a directory or anything else that is not a regular file is `input_not_found` (exit 4); one that cannot be read is `permission_denied` (exit 5).

`--input-result` creates an `input_kind='result'` edge, for chains between results. The record is `TABLE:FIELD=VALUE` when its key has one field, never split on commas, and `TABLE:[["FIELD","VALUE"],…]`, the form of a `record_key` (§4), when it has more. Its key is checked like the key of a write (§4), and a record that is not in the table is `key_not_found` (exit 3). Its root holds the `id` of the last history row of that record, read inside the transaction, so a change made to it later is seen without comparing clocks. A change made to it outside Scribo is reconciled first (§6), in the same transaction and with the same warning, so that the `id` stands for the values that were there. A record cannot be an input of itself: any later write to it would make it stale.

`--input-field FIELD` restricts the inputs after it to one field, which the command must write; without it, they go to every field of the write. An `--input-field` with no input after it is a usage error.

The last edges of a field replace the ones before: a result made again from the new FASTQ no longer depends on the old one. They are written for a field whose value did not change too, and not at all when the field already has those same edges, so repeating a write adds nothing. A write without `--input` declares nothing and leaves the edges as they are.

### Graph

Nodes and edges per `CONTRACT.md` §6. `provenance/graph.go` builds the graph in memory from `Edges`, `InvalidatedFiles` and `ChangedSince` for each result used as an input, and computes staleness by reverse search from the invalidated nodes: O(V + E) per command, with no persisted state. A cycle between results is no special case: it is stale only when something invalidated reaches it.

A result changed after it was used when its history has a row later than the one in the edge. It also changed when the record is gone, or is not what its history says by the comparison of §6: someone changed it outside Scribo, and the `reconciled` row that says so comes only with the next write of that record. `stale` does not wait for that write, and stores nothing. What has no history cannot be compared: of a record that Scribo never wrote, only the removal is seen.

The reasons are `file_stale`, `file_invalid` and `file_superseded` (the status Colligo gave the file), `identity_mismatch` (the last word of any tool on the identity, `CONTRACT.md` §4), `sample_withdrawn` and `result_changed`. When more than one invalidates the same file, the first in this order is the one shown.

### `stale`

```
scribo stale --db DB [--table T] [--format tsv|json] [--samplesheet PATH --template nfcore-rnaseq [--overwrite]]
```

Lists the stale records, by table and then in the order of `SelectRows` (§2), with the reason and the path in the graph up to what was invalidated. Without Colligo present → `colligo_required`, exit 2. It never writes to the database.

Each field shows one cause: an input of its own that was invalidated or, without one, a result it used that is stale. The fields of a record with the same cause share a line, so a record usually has one line. A record that is no longer in its table is not listed, and what was built on it still is. A record that declared no input is never listed, since nothing says what it came from.

- `tsv` (the default) has the columns `table`, `record_key`, `fields` (separated by commas), `reason` and `path`, escaped as in `query`. The path goes from the record to the cause, separated by ` → `: a result is written as `--input-result` takes it, a file by its path in Colligo (its root when Colligo has no path for it), and a withdrawn sample by its accession after its file.
- `json` has one object per line, with `fields` as a list and `path` as a list of objects: `table` and `record_key` for a result, `file` and `root` for a file, `accession` for a sample.

Exit code 0 if nothing is stale; 3 with `stale_results` and the number of records if something is, after the list is written.

`--samplesheet PATH --template nfcore-rnaseq` also writes the samplesheet of the samples to run again: those of the invalidated files that the listed records reach, whatever the distance. Each sample gets every FASTQ Colligo holds for it that no other replaced, paired by `pair_id` and the `_1` or `_2` of the name (`CONTRACT.md` §3), one line per pair or per single file, the same bytes only once. The paths are absolute and `strandedness` is `auto`, since nothing in the study says it. An existing `PATH` needs `--overwrite`, and the file is written as `export --out` writes its own.

A sample goes in only when running it again can clear its results. It is left out, with a `sheet_incomplete` warning that says why, when one of its FASTQs is neither `done` nor `adopted`, is invalidated itself (a withdrawn sample, a failed identity, the same bytes in doubt under another row), has no mate, has a path that leaves the directory of the database (`CONTRACT.md` §3), or has a name nf-core/rnaseq refuses. The pipeline takes pairs or single files for one sample, not both: with a pair, a single file is left out with the same warning. When no sample goes in, the file has only its header, so an older samplesheet never stays in its place, and nf-core/rnaseq refuses it.

---

## 10. Subcommands

### Global flags

```
--db                          path of the database                                     mandatory
--table                       name of the table                                        mandatory where indicated
--busy-timeout                milliseconds to wait for a lock                          optional, default 5000
--restricted                  treats the study as restricted, also a public one        §11
--allow-synced-path           accepts a restricted study in a synced folder            §11
--allow-insecure-permissions  accepts a restricted study that others may use           §11
--debug                       each SQL statement and its time, on stderr               refused in a restricted study
--version                     the version, the Git commit and the Go version, and exits
```

`scribo help exit-codes` prints the table of §12 with one line of meaning per code, for whoever writes a pipeline around Scribo. It is generated from one registry, `exitcode.Codes`, and a test keeps that registry and the `Typed codes:` list of §12 identical. `--version` prints `scribo <version> (commit <sha>, <go version>)` on stdout.

`--debug` writes a line for each statement, `DEBUG 0.412 ms: SELECT …`, as SQLite gets it: with the names of tables and columns, and a `?` in the place of each value. The time is the one SQLite took, finding each row included, and not what Scribo does with the rows. It starts when the study is known and may be opened (§11), so the statements that open the database are not there. stdout and the exit status stay the same.

A missing column or table gets a suggestion, compared without regard to case: `did you mean "rnaseq_qc"?` for the closest name within edit distance 2 (a tie goes to the alphabetically first); failing that, for the one name the given text is a prefix of (`rnaseq` → `rnaseq_qc`, but not when it is a prefix of two or more); otherwise the list of names, at most 20. A missing column is `column_not_found` with the columns of the table. A missing table is `table_not_found` with the list of data tables (reserved ones left out, at most 20), or `the database has no data table yet` when there is none; both end with `; scribo schema prints the CREATE TABLE of a new one`, which a near match (`did you mean`) leaves out. `Backend.Tables` lists every table; the command layer leaves out the reserved ones. The context of an error never names a command that does not exist yet.

### upsert

```
scribo upsert --db DB --table T {--key K=V | --sample S}... [FIELD=VALUE]... [--null FIELD]... [--input PATH]... [--input-result T:K]... [--input-field F]
scribo upsert --db DB --table T --batch PATH|- [--format csv|tsv|json] [--empty-as-null]
```

```
--db           path of the database file, which must already exist   required
--table        name of the data table, which must already exist      required
--key          FIELD=VALUE naming the record; repeat for a composite key   required, or --sample
--sample       accession or id of a sample of the Colligo study; gives the key field sample
--null         FIELD to set to a real NULL; repeatable
--input        file the values were made from (§9); repeatable
--input-result TABLE:FIELD=VALUE, a record the values were made from (§9); repeatable
--input-field  FIELD the inputs after this flag belong to, instead of every field; repeatable
--rules        file of rules (§8); default scribo.rules.toml next to the database, when it exists
--require-rules  fail when there is no rule for the table or a rule cannot be checked (§8)
--insert-only  key_already_exists if the record exists
--update-only  key_not_found if the record does not exist
--busy-timeout milliseconds to wait for a lock; default 5000, must be positive
```

`FIELD=VALUE` arguments are split at the first `=` and `--key` and `--null` are repeatable string flags that are never split on commas, so a value or a key such as `a,b` stays one value. A usage error (exit 1) is raised before the database is opened for: a missing `--db` or `--table`; neither `--key` nor `--sample`; an empty `--sample`; nothing to write; an argument without `=` or with an empty name; a field given twice, including `FIELD=1` with `--null FIELD`; a key field also written; a repeated key, `--key sample=S` with `--sample` included; `--insert-only` with `--update-only`; a `--busy-timeout` that is not positive. Success prints nothing.

The record key is the `record_key` of the canonical form of the key values (§7), so `replicate=01` and `replicate=1` name the same record. A table is refused with `reserved_table` (exit 2) when it is `tool_runs`, `result_inputs`, `input_signals` or one of Colligo's tables (`CONTRACT.md` §3 lists them), ends in `_history` or starts with `sqlite_`, compared without regard to case and whether or not Colligo has touched the database. `--dry-run` (§5) prints what the write would record and writes nothing; `--format tsv|json` chooses its output and is a usage error without `--dry-run`. There is no `--batch` yet.

`--sample S` resolves an accession or an id through Colligo's `samples` table and adds the key `sample=<accession>`, the name the samplesheet and MultiQC know the sample by (`CONTRACT.md` §3), so naming a sample either way is one record. The match is exact: accessions differ by one digit, so there is no suggestion, only the number of samples and one accession as an example. A sample that is not there is `unknown_sample` (exit 3), and a database without a Colligo study is `colligo_required` (exit 2); neither writes anything.

In `--batch`, the special columns `_sample` and `_input` (a `;`-separated list) play the role of the flags per line.

`--key` is checked in the handler, not by the parser, so that a record key written as a positional argument gets an answer: with positional arguments and no `--key`, the usage error is `--key is required` with the context `the record key goes in --key, for example --key sample=S1`, built from the first positional argument. Without positional arguments there is no such hint.

### log

```
scribo log --db DB --table T --key K=V... [--field F] [--at TIMESTAMP] [--format tsv|json]
```

Without `--at`, one line per history row in `(changed_at, id)` order. TSV (the default) has the header `changed_at  run_id  source  field  old_value  old_is_null  new_value  new_is_null`; a NULL is an empty cell with `is_null` 1; every value escapes `\` as `\\`, tab as `\t`, LF as `\n` and CR as `\r`. JSON is one object per line, `{"changed_at":…,"run_id":N,"source":…,"field":…,"old":"x"|null,"new":"y"|null}`, without HTML escaping.

With `--at`, the state at that moment: TSV `field  value  is_null`, one line per field in alphabetical order, or a single JSON object with the fields as sorted keys. `TIMESTAMP` is RFC 3339 with a time and a zone, truncated to the millisecond in UTC; a date alone is ambiguous and is a usage error. `--field` limits both forms to one field and must name a column.

A key with no history: `key_not_found` (exit 3) when no record has it, an empty result (header only, exit 0) when the record exists but was never written by Scribo. `log` writes nothing: no `tool_runs` row, no contract or history table created.

`--format pretty` shows the rows of the TSV form in aligned columns, without the `is_null` columns and with a NULL as `∅`; with `--at`, the columns `field` and `value`. It is chosen explicitly, never by detecting a terminal: the output of a command does not change with where it is written.

`--with-runs` adds `tool_version`, `step` and `exit_code` of the run that wrote each row, read from `tool_runs`, to the history form in every format. `step` is empty when the run had none; `exit_code` is an empty cell in TSV, `null` in JSON and `∅` in `pretty` while the run is open or after it was killed. It does not apply to `--at`: with `--at` it is a usage error.

`--at run:N` shows the state right after the last history row that run `N` wrote in this table, to any record: every row of the record whose `id` is not greater than that one's. The `id` follows the order of the commits; `changed_at` is only comparable within a record (§4), and run `N` may have written another record from a node with another clock. The last row of the run is read before the history, so a write that lands between the two reads is either whole or absent in the answer. `N` must be an integer greater than zero (usage error otherwise). A run that wrote nothing in this table → `run_not_found`, exit 3, `run 7 wrote nothing to rnaseq_qc`. Run ids are not used as an order by themselves: two runs may start in one order and commit in the other. The approximate fields are found as with a timestamp.

### query, export

```
scribo query  --db DB --table T [--where COND]... [--is-null F]... [--not-null F]... [--fields F1,F2] [--format tsv|json|csv|pretty] [--limit N] [--force-text] [--with-staleness]
scribo export --db DB --table T [--where COND]... [--is-null F]... [--not-null F]... [--out PATH] [--overwrite] [--format tsv|json|csv] [--force-text] [--with-staleness]
```

`--where COND` is `FIELD<op>VALUE` with one of `=`, `!=`, `>`, `<`, `>=`, `<=`; repeatable. `null` in a value is the text `null`, never NULL: a real NULL is filtered with `--is-null FIELD` and `--not-null FIELD`, both repeatable. Every filter is joined by AND.

`--fields` takes comma-separated names, repeatable, printed in the order given; a name given twice is a usage error. Without it, every column in table order. `--limit N` needs `N > 0`. Records come in the order of `SelectRows` (§2): the first unique key, then `rowid`.

Formats:

- `tsv` (the default): a header with the names, a NULL as `\N`, and `\`, tab, LF and CR escaped as `\\`, `\t`, `\n`, `\r`, the escaping of `log`; a literal text `\N` is written `\\N`.
- `csv`: RFC 4180, written by hand because `encoding/csv` cannot quote an empty text. A field holding `,`, `"`, CR or LF is quoted with `"` doubled; the empty text is `""`; a NULL is an empty unquoted field. Lines end in LF.
- `json`: one object per line, keys in column order, values as strings or `null`, no HTML escaping.
- `pretty` (`query` only): aligned columns with a line of dashes under the header, a NULL as `∅`, and the escapes of `tsv`. Any other character that does not print, such as `ESC` or a change of text direction, is written as a Go escape (`\x1b`, `\u202e`), so a value cannot act on the terminal; the other formats leave it as it is. Column width counts characters, not bytes.

`export` writes to stdout, or to `--out PATH`. An existing `PATH` without `--overwrite` → `file_exists`, exit 4, before the database is opened. The file is written to a temporary file in the same directory, synced, closed and renamed over `PATH`, so a failure leaves `PATH` as it was and removes the temporary file; an overwritten file keeps its permissions and a new one gets those of any new file, by the umask. `export` has no `--limit` nor `pretty`.

`query` and `export` never write: no `tool_runs` row, no table created, no change of journal mode, and a study archived as read-only is read as it is (§3). A reserved or missing table gets the errors of `upsert`.

`--with-staleness` adds a last column, `_stale`, computed from the graph (§9): `1` for a stale record, `0` for one whose inputs hold, NULL for one that declared no input, which nobody can vouch for. Without Colligo present → `colligo_required`, exit 2. A column of the table that is itself named `_stale` is a usage error, unless `--fields` leaves it out.

### Reading a MultiQC report

`internal/multiqc` reads `multiqc_data.json` as written by MultiQC 1.30 and 1.35, streamed through `json.Decoder` with `UseNumber`, so a number keeps the text MultiQC wrote. A file that is not one JSON object, or that has no `report_general_stats_data` object of groups of samples of fields → `invalid_format`, exit 4, with the byte offset of a JSON error.

- **Source of the values.** `report_general_stats_data`, `group → sample → field → value`, which holds every raw field of each module, already flat. `report_general_stats_headers`, `group → metric → {…}`, says which metrics General Statistics shows, and its `namespace` names the module. `report_saved_raw_data.multiqc_general_stats` holds values scaled for display (STAR's `total_reads` in millions) and is never read. `report_saved_raw_data.multiqc_<module>` is read only to find a tool version.
- **Module of a group.** The `namespace` of any header of the group, in lower case; a group without headers or namespace is its own module. MultiQC splits a module into several groups (`salmon` and `salmon_3`, both `Salmon`).
- **Value of a field.** A number → its JSON text; a string → the text; a boolean → `true` or `false`, as text; `null` → no value. A field whose value is an object or a list in any sample is left out and listed in the `metrics_skipped` warning.
- **General Statistics.** For each group, the metrics of its headers, with the values of its data, as columns `<module>.<metric>`. The prefix is always there, so adding a module later never renames a column. A metric listed in the headers that no sample has is no column.
- **One module** (`--module NAME`, compared without regard to case). The data of every group of the module, merged by sample, as columns named by the field, verbatim. The same field in two groups of the module: equal values give one; different values → `invalid_format`, `salmon and salmon_3 disagree on num_compatible_fragments for DRR016125_quant`. A module the report does not have → `module_not_found`, exit 4, listing the modules.
- **Tool version**, one per sample, with `--module` only. The field `<module>_version` of the general data when it is there (it is then no metric column: `cutadapt_version`, `salmon_version`); otherwise the first key named exactly `<module>_version` with a text value in `report_saved_raw_data.multiqc_<module>.<sample>`, searched depth first with the keys of each object in byte order (fastp keeps it in `summary.fastp_version`). STAR and FastQC record no version in this file.
- **The file of versions.** For a sample without a version, `ingest` reads `multiqc_software_versions.txt`, a TSV that MultiQC writes beside the report with the versions a pipeline such as nf-core/rnaseq collected: one row per process, one column per tool. It is read only beside a report that still has its name, `multiqc_data.json`; beside a renamed one it may be of another run. The column of a module has its name, compared without regard to case, spaces, `-` and `_`, as MultiQC does, and up to the first `:` or `(`: `samtools: stats` is `samtools` and `fastqc (raw)` is `fastqc`. A single version in the whole column is the version of the module. Two of them, such as the `samtools` inside STAR's container and the one that made the statistics, are none, because nothing says which made the values.

The raw per-module data is never flattened into columns: fastp alone gives 4158 keys there, 4096 of them k-mer counts, and its adapter counts are keyed by sequences that change from sample to sample. Such a table would pass SQLite's limit of 2000 columns, and a column named after one sample's adapter would make the next sample's ingest fail.

### schema

```
scribo schema --from-multiqc multiqc_data.json --table T [--module NAME]
scribo schema --from file.tsv --table T --key K...
```

Prints the `CREATE TABLE` on stdout. It opens no database and executes nothing: `--db` is ignored, and a path that does not exist is no error. The statement comes from `sqlite.CreateTable`, with every identifier quoted by the backend's `quoteIdent`:

```sql
CREATE TABLE "fastp_qc" (
  "sample" TEXT NOT NULL,
  "tool_version" TEXT,
  "after_filtering_total_reads" REAL,
  ...
  UNIQUE ("sample")
) STRICT;
```

`--from-multiqc` reads `multiqc_data.json` (§10, *Reading a MultiQC report*). By default the table holds the General Statistics: `"sample" TEXT NOT NULL`, then one column per metric, named `<module>.<metric>` and sorted by bytes. `--module NAME` holds that module's per-sample fields instead, named verbatim without a prefix: `"sample" TEXT NOT NULL`, `"tool_version" TEXT`, then the fields sorted by bytes. Either way the table ends in `UNIQUE ("sample")`, so it satisfies the key rule (§4). The same input always prints the same bytes.

`--from` reads a TSV: the header on the first line, cells split at each tab, no escape decoded, a trailing CR removed from each line. `--key` is required (usage error otherwise), names a header column (`column_not_found`, exit 2, with a suggestion, otherwise), may be repeated, and each key column is `NOT NULL` and goes into the `UNIQUE` constraint in the order given. Columns keep the order of the header. A line with more or fewer cells than the header → `invalid_format`, exit 4, naming the line. A key column is always `TEXT`: a file that holds the sample `12` says nothing about the next one, which may hold `0012`, and as numbers the two would be one record. Any other column's type follows the rule below, over its non-empty cells; a column with none is `TEXT`.

A column is `REAL` when every value is a number, `TEXT` when any value is text (a JSON string or boolean, or a TSV cell that is not a decimal literal of §7), and `TEXT` when there is no value at all. A whole number of a TSV that `REAL` would not give back digit by digit is an identifier, not a measure, and makes its column `TEXT` too: `0007`, or an integer that a float does not hold, such as 9007199254740993. `schema` never infers `INTEGER`: a type guessed from the values of one report is a guess, and the next report breaks it — `fastqc.percent_duplicates` is `0` in every sample of the fixture and `12.5` in another run. `REAL` holds every integer up to 2^53 exactly and renders it without a decimal point (§7), so nothing is lost; whoever wants `INTEGER` edits the DDL, which is printed for review. Two columns whose names differ only in case → `invalid_format`, exit 4: SQLite would refuse the table. A reserved table name (§10, upsert) → `reserved_table`.

### ingest

```
scribo ingest multiqc  --db DB --table T multiqc_data.json [--module NAME [--tool-version V]] [--map-sample colligo|as-is]
scribo ingest somalier --db DB --groups GROUPS somalier.pairs.tsv [--relatedness-min 0.8] [--min-sites 400]
scribo ingest ngscheckmate --db DB --groups GROUPS output_all.txt
```

`ingest multiqc FILE` writes the report read as in *Reading a MultiQC report* to an existing table: the General Statistics by default, the per-sample fields of one module with `--module NAME`. One record per sample, keyed `{sample: <MultiQC sample name>}`, verbatim (`--map-sample as-is`, the default): no suffix such as `_R1` or `_trimmed` is stripped by guessing, since a wrong guess merges two samples.

`--map-sample colligo` resolves each MultiQC sample name as `--sample` does, and refuses the report with `unknown_sample` when one is not in the study: nothing is stored. Rows that name one FASTQ (`SRR0000001_1`), as FastQC gives them, are such names, so the module to import is one that names whole samples. Each sample then gets its FASTQs as inputs, as `--input` would (§9), and the `input.*` rules (§8) apply: they are the files of Colligo with format `fastq` for that accession, in any experiment, that Colligo has read and that no other file replaced. A sample without one is `input_not_found` (exit 4). A FASTQ modified after the report is `stale_results` (exit 3): Colligo writes a file when it fetches it, so a report older than the FASTQ was made from the one before, and linking it to the new one would call stale numbers current. The way out is to run the pipeline again, or `as-is`, which links nothing.

- Every sample goes through `writer.UpsertMany`: steps 1–8 of §5 for every record before anything is begun (table, columns, the key rule of §4, so the table needs `UNIQUE ("sample")`, and the coercion of every value), then one `BeginRun`, one transaction in which each record, in sample order, is reconciled, upserted and given its history rows, one `Commit` and one `EndRun`. An error on any sample rolls back every sample and names it, and the metric when there is one: `sample HG003_father, metric "pct_duplication": …`. An error before the run writes nothing at all; an error inside it leaves the one failed run in `tool_runs`, as in §5.
- Two samples of the report that are one record of the table → `duplicate_record`, exit 3, naming both, before anything is written: `"S1" and "s1" are the same record of rnaseq_qc`. It happens when the key ignores case (§4) and, with `--map-sample colligo`, when the report has a sample by its accession and by its id. One would overwrite the other, and nothing says which is right.
- Every column the report gives values for must be a column of the table. Missing ones → `column_not_found`, exit 2, listing all of them (`2 columns do not exist in fastp_qc: pct_duplication, pct_surviving`), with the context `regenerate the table with scribo schema or add the columns with ALTER TABLE`; nothing is written. Columns of the table that the report does not have, and samples of the table that it does not list, are left as they are; so is a metric that a sample lacks or gives as `null`.
- With `--module`, every sample gets a `tool_version`: the one of its data, the one of the file of versions, or `--tool-version V`, which fills what the report lacks. A `V` that the report contradicts, in the data of a sample or in the file of versions, is a usage error, exit 1, before the database is opened. A sample with none of the three gets NULL, and `tool_version_unknown` says so: a new value never stands beside the version that made the one before.
- Fields left out for being objects or lists produce one `metrics_skipped` warning naming them.
- The reconciliation of §6 runs per record; its warning is given once, after the commit, naming the records: `fastp_qc: 3 records reconciled: HG001, HG002_son, HG004_mother`.
- Success prints nothing on stdout; warnings go to stderr. A file that does not exist → `file_not_found`, exit 4, and one that is not a MultiQC report → `invalid_format`, exit 4, both before the database is opened.

There is no parser per tool (fastp, cutadapt, FastQC): MultiQC already reads more than a hundred of them, and its JSON is the one format Scribo follows. A tool MultiQC does not read comes in as TSV, through `schema --from` and `upsert --batch`.

#### Samples that are not of who they are declared to be

`ingest somalier` and `ingest ngscheckmate` compare what the tool saw of each pair of samples with what `--groups` declares, and store the answer in `input_signals` for the FASTQs that Colligo holds for the two samples. They write to no table, so `--table` is a usage error.

- **What is declared.** `--groups` is required, and is the file that `somalier relate --groups` takes: a line for each individual, with its samples separated by commas. Two lines that share a sample are of one individual, and a sample in no line is an individual of its own, so an empty file says that of every sample. A line may end in a tab and a relatedness: below 0.8 it is of relatives, and is skipped. Nothing in the study says who is whom, and the `.groups.tsv` that somalier writes is what it saw, so there is no default.
- **What somalier saw** is in its file that ends in `.pairs.tsv`, read by the names of its columns (`sample_a`, `sample_b`, `relatedness`, `n`). Two samples are one individual from a relatedness of `--relatedness-min`. Siblings, and a parent and a child, are near 0.5, so a limit near 0 would call each family a swap.
- **What NGSCheckMate saw** is in its file that ends in `_all.txt`, which has every pair: `matched` or `unmatched`. It names a sample by its VCF, taken up to `.vcf` and without the `.ngscheckmate` that nf-core/sarek adds.
- **What is not evaluated.** A pair with fewer than `--min-sites` sites in common, without a relatedness (`nan`, from older versions), or with a mean depth of 0.5 or less in NGSCheckMate. Without data the tools give 0, which would look like a swap. The 400 comes from [Pedersen et al. 2020](https://doi.org/10.1186/s13073-020-00761-2): with 400 sites and a cut at 0.5, somalier separated every one of 209,628 pairs.

Each name is resolved as `--sample` is, and each FASTQ to its root as in §9, `input_unverified` included. What the file says of a sample is about its FASTQs, so one newer than the file is `stale_results` (exit 3), and a sample to be marked that has none is `input_not_found` (exit 4). A file that compares a sample with itself, has a pair twice, or lacks a pair of `--groups` whose two samples it has is `invalid_format` (exit 4). Any error stores nothing.

| Seen in the file                                                                                      | Signal on every FASTQ of the sample |
| ----------------------------------------------------------------------------------------------------- | ----------------------------------- |
| a pair of the sample contradicts `--groups`: declared one individual and seen as two, or the opposite | `identity_mismatch`                 |
| no pair of it does, and one matches it to another sample of its individual                            | `identity_confirmed`                |
| no pair of it does, and none compares it, with enough data, to another sample of its individual       | none, since nothing confirms it     |

- **Both samples of a pair are marked**: a pair does not say which of the two is wrong. A sample that was swapped contradicts the others too, and `detail` has every pair that led to the signal, with the limits: `declared` (`same` or `different`), `sample` (the other one, by its accession), and `relatedness` and `sites`, or `correlation` and `depth`.
- **A mismatch is taken back** by the same tool (`CONTRACT.md` §4), when every pair in its `detail` is in the new file, evaluated, and agrees with `--groups`: the signal is then `identity_confirmed`. A file that leaves one of them out takes nothing back, and says so with a `not_evaluated` warning. When it has another contradiction, the new `detail` keeps the old pairs beside the new ones. So importing a part of the study never clears what the whole of it showed. A sample that is given up, because nobody knows whose it is, leaves its line of `--groups`: the same file imported again then clears the good sample beside it.
- **One transaction** has the last word of the tool on each FASTQ, read, and the new ones, written. There is one run for each import, also when there was nothing to store.
- **Warnings**: an `identity_mismatch` for each pair that contradicts, and a `not_evaluated` for the pairs without enough data, for the samples of `--groups` that the file does not have, and for a file without pairs. The exit status is 0 with all of them: `scribo stale` and `colligo status --require-complete` are the ones that fail.
- **In a restricted study** `detail` has the opaque id of the other sample (§11), and a mismatch is taken back by that id. Without the salt that makes the ids, every sample would have the same name and nothing could take a mismatch back, so it is `restricted_study`, exit 2: with `--restricted` in a public study, or in one that says nothing of its class.

What a pair cannot show: two individuals swapped with all of their samples, as when each has only one, look as they should. Identical twins have one genotype and go in one line of `--groups`. A tumour that lost part of its genome can be below 0.8, which is what `--relatedness-min` is for. Past some hundreds of samples somalier leaves out the pairs that look unrelated and were not declared to it: `SOMALIER_REPORT_ALL_PAIRS=1` makes it write all, and there a mismatch may need it to be taken back.

### diff

```
scribo diff --db DB --table T --run A --run B [--tolerance F=NUMBER[%]]... [--format tsv|json]
```

Compares the table as run `A` left it with the same table as run `B` left it. Each line is a value that both have and that differs, in the order of `record_key` and field, under the header `record_key  field  old  new  difference  percent  cause  detail`; JSON has the same keys, with `record_key` as an array and every other value as text or `null`. `diff` reads the history and never the table, and writes nothing.

- **What a run left** is, for each field of each record, the `new_value` of its last history row up to the last one the run wrote in this table, as in `log --at run:N`. The two runs go in any order: `old` is of the first `--run`. A value that only one of the two has is not a change, and `tool_version` has no line of its own: it is a cause.
- **A run without a row in the table** that ended well stands for the table as the runs before it left it, by their numbers, with a `run_unchanged` warning: it repeated every value, or wrote to another table, and the database does not tell which. A run that does not exist, is Colligo's, failed or did not end is `run_not_found`, exit 3.
- **The difference** is `new − old`, exact, and `percent` is that over the absolute value of `old`, with four significant digits. Both are NULL when the column is not numeric (§7) or no longer exists, or when one of the two is not a number; `percent` is NULL when `old` is 0.
- **`--tolerance`** leaves out a change of the field up to `NUMBER`, included, or up to `NUMBER` percent of the absolute value of `old`. It never leaves out a change from or to NULL. On a column that is not numeric it is `untyped_comparison`, exit 2; the same field twice is a usage error.

| Cause     | Condition                                                                 |
| --------- | ------------------------------------------------------------------------- |
| `outside` | one of the two values was put there outside Scribo: its row is `reconciled` |
| `input`   | the inputs of the two values are known and are not the same               |
| `tool`    | the `tool_version` of the two is known and is not the same                |
| `none`    | the inputs and the `tool_version` of the two are known, and are the same  |
| `unknown` | nothing above: one of them is not known                                   |

`input` and `tool` come together as `input,tool`. `detail` says what differs and what is not known, or, for `none`, what is the same. The version of Scribo and the `step` of the run are never a cause: neither made the number.

`none` accuses the tool of not being deterministic, so it needs proof on both sides and never the lack of it:

- The **inputs** of a value are the last edges its field had at that moment (`CONTRACT.md` §3), when the run that added them is the one that wrote the value or a later one, or when the run that wrote the value `declares` its `inputs` (§5). Otherwise they are those of an older value, and nothing says that this one had the same.
- The **version** is the last `tool_version` the record had at that moment, by the same rule. It speaks for every value of the record, which is why a table holds the results of one tool. NULL, empty text and a version changed outside Scribo are not known. When `tool_version` is part of the unique key, it is the one in the `record_key`.
- A run that added only edges has no history row to be placed by. Its number and the time of its edges place it, when they agree; when they do not, because the clocks of two machines differ, its inputs are not known.
- A run from before Scribo recorded `declares` leaves `unknown` where a newer one would leave `none`.

The exit status is 3, with `nondeterministic_change`, when the cause of a change is `none`, and 0 otherwise.

### outliers

```
scribo outliers --db DB --table T --field F [--group-by COL] [--z 3.5] [--signal] [--format tsv|json]
```

Lists the records whose value of a numeric field is far from the values of the others: of the whole table, or of the records with the same value of `--group-by`, where NULL is a group like any other. With the median `m` of a group and the median `d` of the distances to `m` (the MAD), `z = 0.6745 · (x − m) / d`, and a value is an outlier when `|z|` is greater than `--z`. The arithmetic is exact, and `z` is shown with four significant digits. The groups come in the order of their first record, and the records in the order of `SelectRows` (§2), under the header `record_key  field  value  group  group_size  median  mad  z`; JSON has the same keys, with `record_key` as an array, `group_size` as a number and every other value as text or `null`. The exit status is 0 with or without outliers.

- **`record_key`** is the one of the unique key the history of the table uses, or of its first unique key when the table has no history. Without a unique key it is `no_unique_key`, exit 2; a field that is not numeric (§7) is `untyped_comparison`, exit 2.
- **What is not evaluated** gets a `not_evaluated` warning that names it, one for each reason: a group with fewer than 8 values; a group with the same value in more than half of its records, where `d` is 0 and any other value would be infinitely far; and what a numeric column holds that is not a number, which stays out of its group. NULL is no value and has no warning.
- **A good sample can be listed.** In 20,000 simulated groups of normal values, 14% of those with 8 values had at least one beyond 3.5, 10% of those with 20 and 9% of those with 100; beyond 7, 1.5%, 0.1% and none. The list is where to look, not a verdict.

`--signal` also stores the signal `suspect` in `input_signals` for the FASTQs behind each outlier, with `source = outlier:<field>`; `detail` holds `field`, `limit`, `mad`, `median`, `record_key`, `table`, `value` and `z`, and with `--group-by` also `group_by` and `group`.

- **The FASTQs behind a value** are the ones of the Colligo study that the current edges of the field reach (`CONTRACT.md` §3), through other results too, but not through a result that changed after it was used: the files behind it now are not those behind the value. An outlier with none, or whose value in the table is not the last one Scribo wrote, is listed and not marked, with an `outlier_unmarked` warning.
- **All or none**: every mark goes in one transaction, in a run of its own, before the list is printed. With nothing to mark there is no run. The list is read first, at one moment and without writing, as without `--signal`.
- **It needs a Colligo study**: without one it is `colligo_required`, exit 2, before anything is read. In a restricted one, `record_key` and `group` have opaque ids (§11).
- **A mark cannot be taken back.** The contract has no signal that does it. It warns and blocks nothing (`CONTRACT.md` §4); the same command again adds it again, and Colligo reads the last of each source.

---

## 11. Restricted study

A Colligo study is restricted unless its `study_meta` says that it is `public` (`CONTRACT.md` §3): one that says nothing, or something else, is restricted. `--restricted` asks for the same in any database, also in one without a study.

**The data keeps its names.** What a command was asked for goes to stdout as it is, in every study. What nobody asked for does not: stderr ends in the log of a pipeline and in the text of an issue, and Colligo reads `input_signals`. In a restricted study these have:

- the opaque id of `CONTRACT.md` §3, the one that Colligo prints too, for a sample, for the value of a key field, for the group of `outliers --group-by`, and for a file below the directory of the database, by its path from there. A `record_key` keeps its fields and has an id for each value. In a key column that is `NOCASE` it is the id of the text that the history keeps, in capitals;
- `[REDACTED]` for the rest of what the user typed or a file holds: a value, a note, any other file, a flag that does not exist;
- the text itself for the names of tables and columns, for what Scribo counted, and for its own words. The code marks each of these parts as public (`exitcode.Public`). A part with no mark is hidden, so what somebody forgets to mark shows nothing.

**An error from before the database is opened**, in the flags for instance, looks for the class when it has something to hide: it opens the database to read, for at most 200 ms. A database that is there and whose class cannot be read is taken for restricted, and its path is hidden too. A file that is no database holds no study.

**Without a salt** of 32 bytes there is no id, and every name is `[REDACTED]`: a public study opened with `--restricted`, or one that says nothing of its class. The mark of `outliers` or of a rule is stored with no name in it. An import of identity is refused with `restricted_study`, since nothing could take its mismatches back (§10).

**The place** is the one of `CONTRACT.md` §2. When others may use the database or its directory, the error is `insecure_permissions`, and in a synced folder it is `synced_path`. Both exit 5, before a byte of the file changes (§3 has the one exception), and do not name the place. `--allow-insecure-permissions` and `--allow-synced-path` go on all the same, with a warning of the same code, and `argv_shape` records the flag.

**The files that Scribo writes** from it, with `export --out` and `stale --samplesheet`, are for their owner alone (`0600`), also when they replace one that others could read, and are refused in a synced folder without `--allow-synced-path`.

**`--debug`** is refused with `restricted_study`, exit 2, before it writes a line: its statements have no value, and still tell what was done with the study, and when.

---

## 12. Exit codes

```
0   success
1   usage error
2   database error       nonexistent table or column, untyped comparison, contract divergence, Colligo required
3   data error           invalid value, unknown sample, violated invariant, stale results, diff without cause
4   file error           batch, rules or input not found; invalid format
5   system error         disk, permission, I/O, PRAGMA without effect; an error Scribo did not classify
```

Messages on stderr:

```
ERROR [<typed_code>]: <main message>
→ <context, line of the error, suggestion>
```

Names and values from files reach these messages, so a character that does not print, a line break included, is written as a Go escape (`\n`, `\x1b`). A message is always one line, and a sample name cannot pass for another message.

Typed codes: `table_not_found`, `column_not_found`, `key_not_found`, `key_already_exists`, `duplicate_record`, `invalid_value`, `untyped_comparison`, `unknown_sample`, `input_not_found`, `invalid_rules`, `invariant_violated`, `rule_unavailable`, `colligo_required`, `contract_mismatch`, `stale_results`, `nondeterministic_change`, `file_not_found`, `invalid_format`, `batch_failed`, `db_busy`, `permission_denied`, `synced_path`, `insecure_permissions`, `pragma_ineffective`, `usage`, `internal`, `io_error`, `network_filesystem`, `constraint_failed`, `reserved_table`, `ambiguous_key`, `history_reconciled`, `history_approximate`, `key_mismatch`, `no_unique_key`, `interrupted`, `run_not_found`, `tool_version_unknown`, `file_exists`, `module_not_found`, `metrics_skipped`, `input_unverified`, `sheet_incomplete`, `run_unchanged`, `not_evaluated`, `outlier_unmarked`, `restricted_study`, `identity_mismatch`.

New in Slice 5: `insecure_permissions` and `synced_path` (a restricted study is where others reach it, §11; exit 5, and a warning when a flag allows it).

New in Slice 4: `nondeterministic_change` (`diff` found a value that changed with the same input and the same tool version; exit 3), `restricted_study` (what a restricted study does not allow; exit 2) and the warnings `run_unchanged` (a run given to `diff` changed nothing in the table), `not_evaluated` (`outliers` and the imports of identity had too little to judge by), `outlier_unmarked` (`--signal` found no input to mark) and `identity_mismatch` (two samples are not what is declared of them, and the FASTQs of both were marked).

New in Slice 2: `key_mismatch` and `no_unique_key` (the key is not exactly one unique key of the table, §4; exit 2), `interrupted` (a signal ended the command, §5; exit 5), `run_not_found` (`log --at run:N` for a run that wrote nothing in the table, and `diff` for one that cannot be compared; exit 3), the warning `tool_version_unknown` (§10, ingest), `file_exists` (`export --out` to a file that exists, without `--overwrite`; exit 4), `module_not_found` (`--module` names a module the MultiQC report does not have; exit 4) and the warning `metrics_skipped` (a MultiQC metric whose value is an object or a list was left out, §10).

New in Slice 1: `constraint_failed` (the database refused a value: NOT NULL, UNIQUE, CHECK or a trigger; exit 3), `reserved_table` (the table is one Scribo or Colligo owns, or a `_history` or `sqlite_` table; exit 2), `ambiguous_key` (a key matches more than one record because its columns are not UNIQUE; exit 3), `io_error` (a database error with no more specific code, exit 5) and the warnings `network_filesystem`, `history_reconciled` and `history_approximate` (§6), which never change the exit status.

Warnings use the same shape with a different prefix, and do not change the exit status:

```
WARNING [<typed_code>]: <main message>
→ <context>
```

`usage` comes from the CLI layer only: the parser (an unknown flag or command, a wrong number of arguments) and the flag checks of each subcommand handler before anything is opened. Below the CLI layer, every error is typed; one that escapes untyped becomes `internal`, exit 5, and is a bug to report, never a usage error.

---

## 13. Concurrency

Writes serialise. `BEGIN IMMEDIATE` takes the write lock at the entry of the transaction; `busy_timeout` controls the wait. Under high contention, spool: each job writes a local file, one `upsert --batch` consolidates. Outside a local filesystem it is DELETE in place of WAL, readers and writers wait for each other, and spool becomes a practical requirement. Until `--batch` exists, a longer `--busy-timeout` is what there is.

---

## 14. Tests

Integration of the complete binary in a subprocess, SQLite in tmpdir.

Mandatory:

- unit and batch atomicity: an error in the middle persists nothing; data table, history, `result_inputs` and `input_signals` identical before and after, and one new `tool_runs` row with a non-zero `exit_code`
- interruption: a signal in the middle of a write leaves nothing of it, and its run closed with exit 5
- concurrency: N processes writing the same record; every `old_value` of the history equal to the value immediately before in the order `(changed_at, id)`; the first writes of a database not yet in `WAL` wait for each other; `-race`
- history and `record_key`: the key is independent of the order of the flags; values with `,`, `=`, `"` and `[` do not collide; a table with two unique keys keeps the first one used, also when two processes start with one each
- NULL: `FIELD=null` stores text; `--null FIELD` stores NULL; the history distinguishes the two
- reconciliation: a write from outside with `sqlite3` generates `reconciled`; `--at` warns
- affinity and untyped comparison
- filesystem detection by simulated type
- contract: `tool_runs` with a divergent schema → `contract_mismatch` without writing
- rules: `Mapped_Reads > input.reads` refused with exit 3 and a `suspect` signal stored; an `input.*` rule without Colligo → `rule_unavailable`
- reading: a write that lands in the middle of a command that only reads is not half in its answer
- staleness: invalidating a file in Colligo's fixture makes stale exactly the records that reach it, including by `result → result` chain; a used result edited or deleted with `sqlite3` makes stale what was built on it
- `stale --samplesheet` generates a valid samplesheet with only the affected samples
- `diff`: one planted change of each cause, each attributed correctly, and only the one with no cause exits with 3; a run that repeats every value, one that changes only the inputs, and one from before `declares`; ids that do not follow the numbers of the runs
- `outliers`: a planted sample with a high `z` detected and its FASTQs marked; a small group and zero MAD not evaluated; a mark of a restricted study in its opaque ids
- `ingest multiqc` of two real reports, `testdata/multiqc/`: MultiQC 1.30 over its own test data, and the one of a run of nf-core/rnaseq
- identity: a swapped pair marks both samples and makes their results stale, and the corrected file takes the marks back; a file without that pair, or with too little data on it, and another tool do not; imports at the same time neither
- restricted: no sample, file or value on stderr, in `argv_shape` nor in `detail`, whatever the error; the ids are the ones of Colligo; a signal is the one of a public study in its ids, and a mismatch is taken back by them; a study that others reach is refused with every byte as it was; `--debug` refused
- leakage: a path and a value of the arguments absent from `argv_shape` in any study
