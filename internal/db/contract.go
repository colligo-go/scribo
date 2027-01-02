package db

const ContractVersion = 5

const ToolRunsDDL = `CREATE TABLE IF NOT EXISTS tool_runs (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    contract_version INTEGER NOT NULL,
    tool             TEXT NOT NULL CHECK (tool IN ('colligo','scribo')),
    tool_version     TEXT NOT NULL,
    git_sha          TEXT NOT NULL,
    go_version       TEXT NOT NULL,
    host             TEXT,
    step             TEXT,
    config_hash      TEXT,
    argv_shape       TEXT NOT NULL,
    started_at       TEXT NOT NULL,
    ended_at         TEXT,
    exit_code        INTEGER
) STRICT;`

const ResultInputsDDL = `CREATE TABLE IF NOT EXISTS result_inputs (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id       INTEGER NOT NULL REFERENCES tool_runs(id),
    result_table TEXT NOT NULL,
    record_key   TEXT NOT NULL,
    field        TEXT,
    input_root   TEXT NOT NULL,
    input_kind   TEXT NOT NULL CHECK (input_kind IN ('file','result')),
    recorded_at  TEXT NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS idx_result_inputs_root   ON result_inputs(input_root);
CREATE INDEX IF NOT EXISTS idx_result_inputs_record ON result_inputs(result_table, record_key);`

const InputSignalsDDL = `CREATE TABLE IF NOT EXISTS input_signals (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      INTEGER NOT NULL REFERENCES tool_runs(id),
    input_root  TEXT NOT NULL,
    signal      TEXT NOT NULL CHECK (signal IN ('suspect','identity_confirmed','identity_mismatch')),
    source      TEXT NOT NULL,
    detail      TEXT NOT NULL,
    created_at  TEXT NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS idx_input_signals_root ON input_signals(input_root);`

type ContractTable struct {
	Name string
	DDL  string
}

var ContractTables = []ContractTable{
	{"tool_runs", ToolRunsDDL},
	{"result_inputs", ResultInputsDDL},
	{"input_signals", InputSignalsDDL},
}

var ColligoTables = []string{
	"chipseq_samples", "derived_files", "derived_parents", "discrepancies", "experiment_references",
	"experiments", "facts", "file_events", "file_groups", "files", "raw_responses", "reference_assets",
	"rnaseq_samples", "samples", "schema_migrations", "singlecell_samples", "sources", "study_meta",
	"tabular_samples",
}

var ColligoColumns = map[string][]string{
	"samples": {"id", "accession", "experiment_id", "role", "replicate", "source_status"},
	"files": {"blake3_root", "path", "sample_id", "format", "pair_id", "status",
		"verified_size", "verified_mtime", "verified_inode"},
	"facts": {"root", "kind", "extractor_version", "value", "extracted_at"},
}

// UnderCustody is true for the statuses of CONTRACT.md §3 whose root stands for
// the bytes of the file, while its stat is the one of the baseline.
func UnderCustody(status string) bool {
	return status == "done" || status == "adopted"
}
