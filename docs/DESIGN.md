# Scribo — Design and Decisions

The purpose of this document is to record **why** Scribo is the way it is. For "how to implement", see `SPEC.md`. For what is shared with Colligo, `CONTRACT.md`. For what already exists outside here, `RELATED.md`. For "what was postponed", `BACKLOG.md`.

---

## 1. Vision

Scribo is the ledger of pipeline results: it stores values per sample, knows where each number came from, and knows when it stopped being valid. The name comes from the Latin *scribere* — "I write, I record".

Storing values in SQLite with history is a solved problem (see §2). What no tool does is the next question:

> Is this `Alignment_Rate = 94.3` still true? Which BAM did it come from, derived from which FASTQs, with which version of the tool — and has any of those things changed since?

Scribo answers this together with Colligo. Colligo guarantees the inputs before the pipeline; Scribo observes the results after; and each side corrects the other.

**It does:** stores values per record atomically; keeps history per field and reconstructs the state at any date; links each value to the inputs it depends on; refuses a result that contradicts the input; lists stale results when an input is invalidated; compares results between runs and says why they changed; detects out-of-pattern samples and returns them to Colligo as a signal about the input; imports metrics from MultiQC and genetic identity from somalier.

**It does not:** create the schema of a data table; analyse data; orchestrate a pipeline; acquire external data; align reads.

---

## 2. What already exists, and what is left

| Tool                  | Does                                                                         | Does not do                                                                                   |
| --------------------- | ---------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| sqlite-utils          | insert, upsert, query, export from CSV/TSV/JSON                              | history, provenance                                                                           |
| sqlite-history        | trigger-based history with version, timestamp and mask of changed columns    | reconstruction CLI by date; provenance; binary without Python                                 |
| Dolt                  | versioned SQL database, native `AS OF` and `dolt_history_<table>`, Go binary | not SQLite; does not know verified inputs nor invalidation                                    |
| Nextflow data lineage | records path, size and checksum of a workflow's outputs                      | does not invalidate a result when the source changes later; does not store per-sample metrics; `-resume` trusts path, size and modification time |
| DVC                   | versions data and pipeline stages; `dvc status` lists stale stages           | trusts size and modification time by default; marks only the stage that reads a changed file, not what depends on it |
| Dagster               | data assets with versions and staleness                                      | sees a changed source only through user code; staleness does not reach the final asset        |
| MultiQC               | aggregates per-sample QC metrics in a report                                 | history between runs, provenance, invalidation                                                |

History alone is saturated: a Scribo that only does that has no reason to exist. What is left, and none of the tools tested covers, is the combination with Colligo: **provenance per value, invalidation by reachability, input × result invariants and diff with cause.**

**Slice 0 outcome (2026-11-01).** Run by hand on the same two-step pipeline over real ENA FASTQ, Nextflow 26.10 with data lineage, DVC 3.67 and Dagster 1.13 all missed what Scribo is for: none marks the final result invalid when an input is replaced, none works per value and per sample, none reacts to an event of the source or of custody, none enforces input × result invariants, and two of the three trust a file's size and modification time by default, so a FASTQ corrupted with the same stat passed in silence (`RELATED.md` §3). Scribo therefore exists, as its own binary in its own repository, sharing with Colligo only the contract of `CONTRACT.md`, which CI keeps identical in both repositories and which tests exercise across the two implementations (§5).

---

## 3. Principles

**Total atomicity.** An error at any step, nothing is persisted. It holds for a single write and for a batch of a thousand records.

**Read and write in the same transaction.** The current state read to compute the history is the state that the write alters. See §4.

**Declared against observed, in the result too.** The same principle as Colligo: a result that contradicts the facts of the input is refused, not stored with a warning.

**A clear error, always.** Stderr with a descriptive message and a specific exit code.

**Generic by design, specialised by contract.** Scribo works without Colligo, as a ledger with history. With Colligo present in the same database, it gains sample identity, provenance and invalidation.

**Single binary.** Zero runtime dependencies.

**Clean stdout on write success.**

---

## 4. Settled decisions and their whys

### Reading inside the transaction, with `BEGIN IMMEDIATE`

The earlier version validated and read the current state outside the transaction, to shorten the lock window. That is right for schema validation and wrong for the state: if another job writes between the read and the `BEGIN`, the `old_value` stored in the history is wrong and the reconciliation flags a gap that does not exist.

Decision: validation of table, columns and coercion outside the transaction. `SelectRow`, `ProjectedRow`, `Upsert` and `AppendHistory` inside a `BEGIN IMMEDIATE` transaction. With a plain (deferred) `BEGIN` in WAL, the promotion from read to write can fail with `SQLITE_BUSY` without `busy_timeout` helping; `IMMEDIATE` takes the write lock on entry and waits for the `busy_timeout` normally.

### Journal mode depends on the filesystem, and is detected

In HPC, shared scratch is almost always NFS, Lustre or GPFS, and WAL on a network filesystem is silent corruption. `statfs` on opening: local → WAL; anything else → DELETE with a warning. The rule holds the same in Colligo, per `CONTRACT.md` §2 — a shared database protected by one tool and corrupted by the other is not protected.

The list names the local filesystems. It used to name the network ones, and CephFS and BeeGFS were not on it, so a database there opened in WAL without a word. A list of what is dangerous is wrong on the day something new appears; a list of what is safe is only slower.

Reading is where a study spends most of its life, and a finished study is often archived as read-only. `query` used to turn every database into WAL before reading it, so it changed a file it had no business changing, and an archive did not open at all. Now a reading command takes the database as it finds it.

### Spool: the value is the atomic merge with history

The pattern recommended for HPC is spool: each job writes a local file and an `upsert --batch` consolidates at the end. That looks like the "TSV + update script" that Scribo replaces, and it is — in the intermediate format. The difference is in the merge: atomic, with per-field history, provenance and invariants checked. The intermediate file is not the problem; the merge without guarantees is.

### `tool_runs` is a contract, not a convention

The earlier version said that `tool_runs` was shared with Colligo, but the two schemas diverged, and with `CREATE TABLE IF NOT EXISTS` whoever creates it first breaks the other. Now the schema is in `CONTRACT.md`, identical in both repositories, with `contract_version` and a check on opening.

### `run_id` in place of `command`

Storing the expanded command leaks path, token and patient identifier. The history points to `tool_runs`, which stores only the shape of the command.

### NULL has its own syntax

The shell removes quotes before the program sees the argument: `FIELD="null"` and `FIELD=null` arrive the same. Distinction by quotes is impossible. Decision: `FIELD=null` is the text `null`; a real NULL is `--null FIELD`. No magic in values.

### `record_key` is injective

`k=v,k2=v2` collides when a value contains `,` or `=`: different records, same history key. The canonical key becomes a JSON array of pairs ordered by field name, `[["accession","ENCFF001"],["replicate","1"]]`, serialised without spaces. Injective by construction.

Injective is half of it: one row must also have one key. SQLite decides which rows are the same by the collation and the stored type of the unique key, so under `NOCASE` `S1` and `s1` are one row, and its history split in two, with a reconciliation of a change nobody had made. The key is therefore folded by the rules of the unique key before it is encoded (`SPEC.md` §4). Reading the text back from the stored row would also give one key, until someone corrects the case of a sample outside Scribo, or deletes the row and writes it again; the folded key survives both. The fold is to upper case because accessions are written in it. A column that would turn `0012` into 12 is refused, not folded: there the two spellings are two samples and it is the table that is wrong.

### Provenance per value

`upsert --input file` stores edges in `result_inputs`: each field of the write depends on that file's BLAKE3 root. If the file is under Colligo's custody, the root comes from `files`; if not, Scribo computes it itself, in a single read. The root is the BLAKE3 hash of the whole file, the same value Colligo stores, so the two match without sharing code; a test compares Scribo's root with one written by Colligo. No value needs provenance, but whoever declares it gains invalidation and invariants.

The last inputs declared for a field are the ones that count. In the first design the edges only added up, so a sample processed again from the new FASTQ kept its edge to the old one and stayed stale for ever. A result used as an input is stored with the `id` of its last history row, so that what was built on it becomes stale when that result changes, and not only when a file at the start of the chain does. The `id` and not the time, because two nodes of a cluster do not share a clock and ids grow in the order of the commits.

### Staleness is reachability

Results, files and accessions form a dependency graph. A result is stale if it reaches any invalidated node: a `stale` or `superseded` file, a suppressed run, a failed identity, or another stale result. It is a transitive closure over the graph, computed on demand; never a `stale` column that someone forgets to update. `scribo stale` lists; `--samplesheet` generates the nf-core samplesheet with only the affected samples — detect, measure the impact, reprocess only what is necessary.

### Input × result invariants

A result cannot contradict the input: mapped reads ≤ reads of the FASTQ; reads assigned to genes ≤ mapped; rate in [0, 1]. Rules declared in `scribo.rules.toml`, versioned with the analysis, with the hash recorded in `tool_runs.config_hash`. Violation → refusal, exit 3. It is what catches "the wrong file in the right place": 12 million mapped reads in a sample whose FASTQ has 10 million. It is only possible because Colligo already counted the reads.

### Diff with cause

`scribo diff --run A --run B` compares field by field, with a per-field tolerance, and attributes the cause of each change:

- **input:** the inputs declared for the value differ;
- **tool:** its `tool_version` differs. The first design compared the `tool_version` of `tool_runs`, which is the version of Scribo: an upgrade of Scribo would have explained every change, and one of STAR none;
- **outside:** somebody changed it with another program;
- **none:** identical inputs and versions, different result — non-determinism, the alert that almost nobody gives;
- **unknown:** what was declared is not enough to tell.

`none` accuses a tool, so it needs proof. An input or a version that is the same as before is not stored twice, and a run that declares both again left the same trace as one that declares nothing: the shape of the command (`tool_runs.argv_shape`) now says which of the two it was. What nobody declared is `unknown`, never `none`.

It is the "semantic diff" that Colligo recorded as the idea of highest scientific value, with Scribo as the natural substrate.

### Deviation between samples becomes a signal about the input

Colligo does not align reads, by decision. But the pipeline does, and Scribo stores the result. A sample with an alignment rate of 5% among samples with 90% suggests a swapped organism or a wrong file.

`scribo outliers --field F` uses a robust z-score — median and MAD per field, because mean and standard deviation are dragged by the outlier itself — and with `--signal` records a `suspect` signal in `input_signals` for the sample's inputs when `|z|` passes the limit. Colligo consumes the signal in custody. It solves "declared × observed organism" without Colligo crossing the boundary of the analysis.

The mark is asked for and never automatic, since it cannot be taken back and about one group of good samples in ten has a value beyond the usual limit of 3.5. The value decides nothing alone: whoever runs the command looks at the list first, or gives a limit far beyond doubt.

### Identity confirmed by genotype

`scribo ingest somalier` (and `ngscheckmate`) reads the output of those tools and records, per pair of samples, whether they match genetically. Samples declared as the same person that do not match, or declared different that match, become `identity_mismatch`; those that match as declared, `identity_confirmed`. It is the "propagated sample identity" of Colligo's backlog, closed with tools that already exist.

Who is whom is given by the user, in the file `somalier relate --groups` takes. Colligo knows the runs of a study and not its people, and to guess them from what somalier saw would confirm whatever was swapped. A pair without enough data is not judged either: with none, the tools give 0, which looks like two people.

Two things in the first design would have cried wolf. It took a relatedness above 0.1 for one person, so every family was a swap; now it is one limit, 0.8, between siblings and one person. And a mismatch stayed for ever, since the contract had no way to take one back, so one false alarm left a study incomplete in the two programs. Now the last word of each tool counts, and Scribo gives it with care: a mismatch goes away only when the pairs that led to it were compared again. Otherwise an import of three good samples would have cleared the swap that an import of all of them had found.

### MultiQC is the entry door

`scribo ingest multiqc multiqc_data.json` imports the general per-sample metrics into the declared table. Everyone who runs nf-core already has this file: Scribo is useful in the first minute, without changing the pipeline. The table must exist; `schema --from-multiqc` generates the DDL for review. A report is written whole or not at all: every sample in one transaction and one run, so a value refused in the last sample leaves no first sample behind, and a column the table lacks is refused for the whole report, listing every missing column at once, rather than dropped in silence.

### Results of trimming and QC come in through MultiQC modules

The General Statistics table of MultiQC is a summary: a few columns per tool. What a trimming step did — reads before and after, reads cut by adapter, by quality, by length — lives in each module's own data in the same JSON. `--module NAME` imports it, one table per tool, with the tool's version in a `tool_version` column, so `diff` can tell a change of fastp from a change of input. Many tools leave no version in that JSON; it then comes from the file of versions MultiQC writes beside the report, or from the user, and stays NULL when nobody says it, since a version left over from the import before would be a false one. Metric keys become column names verbatim: any renaming rule is a mapping that can collide or change between versions.

The per-sample fields come from `report_general_stats_data`, where MultiQC 1.30 keeps every raw field of each module already flat (fastp: 20 fields, reads before and after filtering included), not from flattening the full per-module data under `report_saved_raw_data`. That data was the first plan, and the real file refused it: fastp gives 4158 keys there, 4096 of them k-mer counts, past SQLite's limit of 2000 columns, and its adapter counts are keyed by adapter sequences that differ between samples, so a table made from one run would not take the next. The full data is still read for one thing, the tool version when the general fields lack it (fastp's `summary.fastp_version`). The General Statistics columns carry a `<module>.` prefix because two tools may name a metric alike and a module added later must not rename a column; a `--module` table needs no prefix, being one tool's. Sample names are taken verbatim too: stripping `_R1` or `_trimmed` by guessing merges two samples when the guess is wrong.

Scribo does not parse fastp, cutadapt or FastQC itself. MultiQC already reads more than a hundred tools; a second parser per tool would be a worse copy of it.

### The key is a unique key of the table

Found while checking Slice 1: `upsert --key sample=S1` on a table keyed by `(sample, replicate)` found the one matching row, updated it, and wrote its history under `[["sample","S1"]]` instead of the record's full key. The history split in two, and the next write with the full key "reconciled" a change Scribo had made. Requiring the key to be exactly one `UNIQUE` constraint or the `PRIMARY KEY` gives each row a single `record_key` by construction; a table without a unique key is refused, because there is no way to name its records unambiguously.

A whole key is not enough when the table has two. With `id INTEGER PRIMARY KEY` beside `sample TEXT UNIQUE`, `sample=S1` and `id=1` name one row, and each gave it a history of its own: a result built on the record by one name did not become stale when it changed by the other. A table is therefore kept by one key, the first one used. A fixed choice, such as the first in alphabetical order, would refuse databases already written. Asking for a single unique key would refuse good tables, since an `id` beside the real key is common. Translating one key into the other needs the row, and a deleted record has none.

### Ending by a signal is a clean failure

On a cluster, the scheduler ends a job at its time limit with `SIGTERM`. Without handling it, the data was already safe — SQLite rolls back an unfinished transaction — but the run stayed open in `tool_runs` with no exit code. Catching the signal turns it into an ordinary failure: rollback, `EndRun`, exit 5 with `interrupted`.

### A friendly CLI explains; it does not guess

Usability in Scribo is clarity: an error says what is wrong and the most likely fix (`did you mean`, `drop the % sign`, `use a dot as the decimal separator`), `scribo help exit-codes` documents the contract a pipeline depends on, `--dry-run` shows what a write would do. It is never magic: no default database from the environment, no table created on the fly, no prompt, no output that changes with whether it goes to a terminal (`--format pretty` is asked for), no ambiguous input accepted (a date without a time in `--at`).

### Type affinity is respected, and an untyped comparison is an error

A numeric comparison against a column without a declared type is lexicographic and silent. On write, a numeric value in a numeric column is bound as a number. In `--where`, `>`, `<`, `>=`, `<=` against a column without a type → error `untyped_comparison`.

### The history may have a gap, and the gap is detected

A write through `sqlite3` or any other route creates a gap. Inside the transaction, the current state is compared with the one projected by the history; a divergence becomes a `reconciled` row, and a `log --at` that crosses it warns. History is never deleted nor rewritten.

`stale` makes the same comparison for every result used as an input. At first it looked only at the history, so a number edited by hand left what was built on it current until some later write of that record found the gap, and that write may never come. It reads and does not reconcile: a command that answers a question writes nothing.

### Classification is consumed, not reimplemented

Colligo's `study_meta` says whether a study is restricted, and Scribo classifies nothing itself. What it does with the answer is in SPEC §11. The choices behind it:

- **A doubt is restricted.** So is a study that does not say it is public, and a database that cannot be read when an error has a name to show. The two mistakes do not cost the same: one hides what could be shown, the other puts a patient in the log of a cluster.
- **The data keeps its names.** A table of ids could not be joined to the rest of the study, and whoever runs `query` has the database in hand. What goes to stderr was not asked for, and it is what ends in logs, e-mails and issues.
- **The ids are Colligo's**, made with the salt that Colligo keeps in the study, so a sample has one id in the messages of both programs. Ids of its own would need a second secret in the same database, and the two logs could not be read together.
- **A part of a message is hidden unless the code says that it is public.** A list of what to hide would leak in the first message that somebody forgot to add to it.
- **`--debug` is refused although it prints no value.** A log of statements and times still tells what was done with the study and when, which is why Colligo refuses it too. The same command on a public study shows the same statements.

### `upsert` preserves fields not mentioned

Fields not mentioned stay as they were.

### Timestamp with millisecond precision, `id` as tie-breaker

Chronological ordering is always `(changed_at, id)`.

### `schema` generates, it does not create

`scribo schema --from file.tsv` and `--from-multiqc` **print** the `CREATE TABLE`. Scribo never creates a data table. The DDL is deterministic, so it can be versioned and reviewed in a diff, and `STRICT`, so the types it chose are enforced. Every numeric column it prints is `REAL`, never `INTEGER`. Inferring a type from the values of one report is guessing: an `INTEGER` inferred from `0` in every sample refuses the `12.5` of the next run, and one inferred from `35` refuses a mean of `35.29`. `REAL` holds every integer up to 2^53 exactly, and since floats render in plain decimal (SPEC §7), a count still reads `593374960`. Nothing is lost, and no later report is refused by a guess; whoever wants `INTEGER` edits the DDL, which `schema` prints for review.

### `--where` filters: basic operators, not SQL

`--where FIELD<op>VALUE` with `=`, `!=`, `>`, `<`, `>=`, `<=`, repeatable, all joined by AND. Whoever needs more uses `sqlite3`.

`null` in a value is always the text `null`. A real NULL is filtered with `--is-null FIELD` and `--not-null FIELD`, both repeatable and joined by the same AND. On `upsert`, `FIELD=null` stores the text `null` (NULL has its own syntax); reading `--where FIELD=null` as "is NULL" would give the same spelling two opposite meanings, and would hide the rows that hold the text `null`.

`!=` is the complement of `=`: a field that is NULL is not equal to `x`, so `--where note!=x` keeps it. SQL's own `!=` would drop it in silence, and the rows a filter leaves out should be the ones it names.

### JSON is JSONL

`query`, `export` and `diff` produce TSV by default; `--format json` produces one object per line.

### Backend abstraction remains

All persistence goes through `db.Backend`. One implementation in v1. Handlers never call SQL directly.

### Few packages, and each one is a limit

Up to Slice 3 the root held 22 test files beside `main.go`, and `run`, `contract`, `samplesheet` and `format` were packages of one file each: four more names to learn, and no limit that they kept. The tests that run the binary are now in `e2e/`, and each of those files is in the package that uses it.

One package for the whole core (`writer`, `reader`, `history`, `provenance`, `validate`) was weighed and refused. In the 50 feature and fix commits up to Slice 3 these packages did not change together more often than chance would have it, so joining them would not bring together what changes together, and nothing would stop a reading from calling a write.

### Infrastructure

Go in lockstep with Colligo: both repositories build the same shared database, and the same Go version on both sides keeps `encoding/json`, `database/sql` and the runtime behaving alike, so a difference between the tools is never a difference between compilers. MIT. cobra. v0 until the interface stabilises.

---

## 5. Relationship with Colligo

### Separate repositories, one contract — decided in Slice 0

Scribo reads what Colligo writes in the shared database — `samples`, `files`, `facts`, `tool_runs` — and Colligo reads what Scribo writes for it (`input_signals`). They meet in the database, not in code.

Options weighed:

1. **One module, two binaries**, with a common core (`facts`, `runs`, `store/open`).
2. **One binary**, Scribo as the results side of `colligo`.
3. **Separate repositories**, each with its own code, sharing only the contract.

Decision: **option 3**. One module would tie the two versions to the same tags, let a change on one side ship a bug in the other's release, and make Scribo public with Colligo. Its one real benefit — a single implementation of the database contract — is kept another way: `CONTRACT.md` is identical in both repositories and CI fails when the copies diverge (`.github/check-contract.sh`); Scribo's Slice 1 accepts a `tool_runs` created by Colligo and refuses a divergent one with `contract_mismatch`, and Colligo's Slice 3 accepts a `tool_runs` created by Scribo. A piece of code is shared only if the same logic ends up duplicated and a bug in it shows up on both sides; that is the trigger to revisit this.

### What Scribo gives Colligo

| Contribution                       | Mechanism                           | Colligo item it unlocks                  |
| ---------------------------------- | ----------------------------------- | ---------------------------------------- |
| Signal of a suspect input          | `outliers` → `input_signals`        | declared × observed organism             |
| Confirmed identity                 | `ingest somalier` → `input_signals` | propagated sample identity               |
| Reprocessing plan                  | `stale --samplesheet`               | closes the cycle of `recheck --upstream` |
| End-to-end completeness            | expected results in `[results]`     | `status` with the complete funnel        |
| Scrub priority                     | count in `result_inputs`            | scrub of what matters most first         |
| Garbage collection with provenance | `result_inputs` as usage history    | `gc` that knows what is regenerable      |
| Corpus of real failures            | `export-signals` (`BACKLOG.md`)     | `FAILURES.md` and benchmark              |

### What Colligo gives Scribo

Sample identity (`samples`), verified roots (`files`), facts for invariants (`facts`), accession status at the source, study classification.

---

## 6. Declared limits

- It does not create the schema of a data table.
- It does not replace SQL.
- History is of the application, not of a trigger. A write outside Scribo is detected, not prevented.
- A write to SQLite serialises.
- It does not orchestrate or supervise execution.
- It does not align reads nor interpret biology. Outliers and genetic identity come from metrics that the pipeline and external tools produced; Scribo only compares and flags them.
- Without Colligo in the database, there is no verified provenance, no `input.*` invariants and no invalidation by source. Scribo warns when a feature is not available for lack of it, never pretends.
