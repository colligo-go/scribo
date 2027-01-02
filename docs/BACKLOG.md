# Scribo — Backlog

Features that were consciously postponed. **Do not implement anything from here without an explicit request.**

These left the backlog: the library shared with Colligo became the common-core decision of Slice 0 (`DESIGN.md` §5) and `CONTRACT.md`; `--file` for a single record was covered by `ingest multiqc` in the most common case.

Rule: every item carries a sentence on "what would unlock it". Without it, the item is a whim; with it, it is a postponed decision with a trigger.

---

## Commands cut from v1

### `status`

Overview: total records, count per `Status` value, NULLs per column.

Status: it is a `query` with aggregation. It does not justify its own command, and counting NULLs per column requires a full scan on every call.

Unlocks when: repeating the same `query` becomes real friction.

### `delete`

Remove a record while preserving history.

Status: in a pipeline a sample is rarely deleted — it is invalidated with a status field, and the history remains intact. Deleting through `sqlite3` is possible and Slice 1 detects it as a reconciled gap.

Unlocks when: a real case of removal appears that needs a correct history of the act of removing.

### `export-signals`

`scribo export-signals --db DB [--since TIMESTAMP] [--format json]`: signals, invariant violations and `reconciled` rows as cases for Colligo's corpus of failures (`CONTRACT.md` §8). In a restricted study it would refuse without `--allow-restricted-export`.

Status: Colligo's `FAILURES.md` does not exist, so nobody would read what it writes. `input_signals` and the `_history` tables already hold everything it would export.

Unlocks when: Colligo has the corpus, or someone asks for the signals outside the database.

### `--file` for a single record

Read values from a metrics file into a single record.

Status: parsing in bash and passing through `FIELD=VALUE` solves it. `--batch` covers the volume case.

Unlocks when: the conversion in bash becomes fragile enough to justify a parser in the tool.

---

## Flags cut from Slice 5

### `--progress`

How many lines of a batch were written so far, on stderr.

Status: a batch is one transaction, so nothing of it is there until the end, and the cases it was made for take seconds.

Unlocks when: a real batch takes long enough for someone to wonder whether it stopped.

### `--quiet`

Leave out of stdout what is not essential.

Status: a write that succeeds prints nothing, and every other command prints only its answer. There is nothing to leave out.

Unlocks when: a command has something to print that is not its answer.

### `--journal-mode`

`--journal-mode wal|delete`, in the place of the mode that the filesystem asks for. `CONTRACT.md` §2 lets a tool have it and asks the run to record it.

Status: `WAL` where it was not detected is the silent corruption that the detection prevents, and `DELETE` on a local filesystem is only slower.

Unlocks when: a real machine has a local filesystem that the table of `CONTRACT.md` §2 does not list, and waiting for the table costs more than the flag.

---

## `--clear` on upsert

Clear fields not mentioned, the opposite of the default of preserving.

Unlocks when: a real case of "I want to reset this record keeping only these fields" appears. The workaround is to mention all the fields.

---

## `--fail-on` on `diff`

`--fail-on input,tool,none`: choose which causes end with exit 3.

Status: only `none` does, the one a pipeline cannot explain. The other causes are in the output, so a script finds them with `--format json` and `jq`.

Unlocks when: a real pipeline has to stop on another cause.

---

## `--where` with OR, parentheses, LIKE, IN

Complex filters. Today only AND of basic operators.

Unlocks when: the real case requires it. Whoever needs it today uses `sqlite3` — we are not on the path to becoming a substitute for SQL.

---

## `prune --before`

Delete history prior to a date, with confirmation.

Unlocks when: real use shows `_history` becoming a space problem, in the range of millions of rows. Common only in continuous production.

---

## `copy` — copy records between databases

Move or clone records between different `.db` files.

Unlocks when: a real case of merging or splitting a database appears. The workaround is `ATTACH DATABASE` in `sqlite3`.

---

## `validate` — check integrity of paths on disk

Verify that the stored paths still exist on the filesystem.

Status: it overlaps with what Colligo already does better, with hash and chunk grid. A path registered by Scribo that points to a file under Colligo's custody is already verifiable there.

Unlocks when: a case exists of a path stored by Scribo outside any Colligo custody, and path rot becomes a measured problem.

---

## Resource predictor from history

"Will this job exceed the memory I asked for?" From the history of runs in `tool_runs`.

Status: Nextflow already does retry with memory escalation, which covers the practical case without predicting anything. The marginal value is knowing before instead of after a failure.

Unlocks when: you are not using an orchestrator with retry, and the cost of OOM failures becomes measurable.

---

## PostgreSQL store

A second implementation of `db.Backend`.

Status: the abstraction has existed since Slice 1 exactly for this. Differences to cover: dialect (`AUTOINCREMENT` versus `SERIAL`, `?` versus `$1`, `ON CONFLICT`, quoting), type model (SQLite's tolerant affinity versus Postgres's strict typing), concurrency model (WAL plus busy_timeout versus MVCC plus statement_timeout), DSN, and integration tests with a container.

Unlocks when: a real case appears where SQLite does not suffice — multiple processes on different hosts, consortium scale, an institutional requirement. Not on speculative demand.

Note: on a network filesystem, Postgres stops being a luxury and becomes the right answer. If the spool pattern does not solve your HPC, this item rises in priority.

---

## Structured output on success

JSON on stdout with what was written, for pipelines that consume the result of the write programmatically.

Unlocks when: a real pipeline case that needs it. Today silent success is a feature.

---

## Windows support

Nothing prevents it (`filepath` instead of strings), but it will not be tested in v1. Mind the permission regime of the restricted database, which is POSIX.

Current decision, the same as Colligo's: development and testing on Linux or WSL. The native Windows binary compiles; a restricted database on native Windows is refused.

Unlocks when: there is a real user on Windows and a stable cross-platform CI.

---

## Recording results on HPC without a server

Use outside bioinformatics: parameter sweeps and simulations where MLflow or W&B are too heavy, need a server or the internet. Scribo already does the essentials — upsert by key, history, `diff` between runs —; documentation and examples would be missing.

Unlocks when: a user outside bioinformatics appears. It changes no code, only the README.

---

## Rules beyond the minimum vocabulary

Arithmetic expressions in `scribo.rules.toml` (`F <= 0.5 * input.reads`), rules between records (technical replicates within a tolerance), conditional rules by `role`.

Unlocks when: the vocabulary of v1 stops covering a repeated real case. A rule language grows too easily to grow speculatively.

---

## Multivariate outliers

Today `outliers` looks at one field at a time. A robust Mahalanobis distance (MCD) over several fields catches the sample that is normal in each metric in isolation and strange in the set.

Unlocks when: the univariate one lets through a real case that the multivariate one would catch. It requires enough samples per group to estimate covariance, which a small study rarely has.

---

## `--step` — a label for the pipeline step

A name for the step of the pipeline that a run belongs to, kept in `tool_runs.step`, to filter `outliers` or to group runs.

Status: the column exists, by `CONTRACT.md` §3, and `log --with-runs` shows it, but no command fills it. A table usually holds the results of one step already.

Unlocks when: one table holds the results of several steps, and telling them apart by a column of the table is not enough.

---

## Persistent configuration

A config file for defaults of `--db` and `--busy-timeout`.

Unlocks when: repeating the same flags becomes friction. Today shell variables solve it.

---

## Samplesheets for nf-core/chipseq and nf-core/atacseq

`stale --samplesheet --template nfcore-chipseq|nfcore-atacseq`.

Status: nf-core/rnaseq needs only the FASTQs of a sample. These two also need the replicate, and chipseq the antibody and the control of each sample, which `CONTRACT.md` §3 does not list yet, so it would have to grow in both repositories.

Unlocks when: a study of one of these assays has stale results to run again.

---

## `serve` — a screen for whoever does not use the terminal

A page in the browser, on the user's own machine, that answers for each number of a study: does it still hold, if not why, and where did it come from. For the biologist who reads the results and never opens a terminal.

Status: an idea of 2026-12-24, still being shaped. Decided: it waits for the complete Scribo, so that the screen shows what `stale`, `diff`, `outliers`, the identity checks and the rules already know, and computes nothing of its own. The rest is a proposal:

- **Three levels.** The study: how many samples are in order, have stale numbers, are out of the pattern or may be swapped. The sample: everything about it, from every table. The number: whether it holds, the path to the file it came from, and the values it had. The whole table stays one click away.
- **The pipeline view is the path of a number**, FASTQ → result → result, with the broken point marked. Scribo does not know the steps of a pipeline, and Nextflow already draws them.
- **Acting never changes a number.** A note on a sample; "do not use this sample" with a reason, which leaves it out of an export and deletes nothing; the samplesheet of `stale` to download. Each record has an author, a date and a reason, and a decision made on a number that is now stale says so. Correcting a value by hand, running a pipeline and deleting stay out.
- **One HTML file to send**, which opens with nothing installed.
- **A documented API** (OpenAPI, as in Swagger) comes last: it serves programs, not the reader of the screen.

A screen alone is not what sets Scribo apart (`RELATED.md` §4); what it shows is. Before it is built:

- Ask two or three people who analyse sequencing data what they did, without presenting the idea: where they keep the results of each sample, whether they ever used a number that was out of date, and where they write why a sample was left out.
- Try LaminDB by hand, the closest tool found.
- Decide where notes and decisions are stored, and what the screen shows of a restricted database.
- `internal/imports_test.go` forbids `net/http` today, and a read-only `Backend` sees the database at one moment until `Close`, so each request opens its own.

Unlocks when: Slices 4 and 5 are closed, and the answers show that the problem is real.

---

## `stale` without a Colligo study

Today `stale` and `--with-staleness` refuse a database without Colligo, although a result that changed after another used it is something Scribo knows alone: the edges of `--input-result` and the history are its own.

Status: a record that reaches a file must then be shown as not checked, never as holding, since nobody verified the file. Seeing that the file itself changed is a larger step: `result_inputs` keeps the root of an input and not its path, so it may need a change to `CONTRACT.md`.

Unlocks when: `serve` is built, which would have nothing to mark in a study without Colligo, or someone uses Scribo alone with chains of results.
