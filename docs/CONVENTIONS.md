# Scribo — Conventions

House style. Inviolable during implementation. Short on purpose.

---

## Code

**No comments. None.** Not in Go, not in SQL, not in examples. Names communicate intent. If a piece of code needs a comment to be understood, it needs to be rewritten.

**Errors are values and are handled.** No `_` swallowing an error outside genuinely irrelevant cases. Domain errors carry a typed code that becomes the tag of the message on stderr.

**A message says which of its parts are private.** It is an `exitcode.Say` with a format and typed arguments, never a string put together. `Public` is what the schema of the database, Scribo itself or the contract has: a table and a column that exist, a count, a line number, a status. `Name` is a sample, the value of a key or a file as Colligo records it, `Path` a file of the study on disk, `Key` a `record_key`. What the user typed and what a file holds stay plain strings. What SQLite, the system or the reader of the command line said is a `Reported`: the whole text, and apart from it what may be shown of it. Nobody has to remember to hide a part: one that is not classified is private. What is marked `Public` and is not a constant has a line in `internal/testdata/shown-in-a-restricted-study.txt`, and a test fails for one that has none: to add the line is to say that no name and no value can be in it.

**`context.Context` is the first parameter** of every operation that does I/O, including the calls of the `Backend`.

**SQL never lives in the subcommand handlers.** Persistence always goes through `db.Backend`. An inviolable architectural rule — it preserves the door to Postgres and keeps the handlers testable.

**A package is a limit, not a folder.** What only one package uses is a file of that package. A package of its own is for what two others share, or for a limit worth keeping, and `internal/imports_test.go` keeps it.

**Validation outside, state inside.** Table, columns, value coercion, sample and input resolution, and loading of rules happen outside the transaction. Reading the current and the projected state, evaluating rules and writing happen inside a `BEGIN IMMEDIATE` transaction. `SelectRow` and `ProjectedRow` only exist on `Tx`, so that the error is impossible to write.

**`Tx` does not embed `Backend`.** A nested transaction does not exist in SQLite. The narrow interface makes the error impossible to write.

**Clean stdout on write success.** An `upsert` that succeeds prints nothing. Errors, warnings and `--debug` on stderr. `query`, `export` and `log` produce data on stdout.

**Every write is an explicit transaction.** Even a single one. Total atomicity, without exception.

**No magic value.** A typed `null` is text. A real NULL only through `--null` or JSON's native `null`.

**Staleness is never a column.** It is computed from the graph on every query. No stored `stale` flag that someone forgets to update.

**Stdlib first.** Conscious dependencies of v1: `modernc.org/sqlite`, `github.com/spf13/cobra` and `lukechampine.com/blake3` (the root of an input must be the one Colligo computes, and the standard library has no BLAKE3). Any addition requires a justification.

---

## Database

**Opening per `CONTRACT.md` §2.** PRAGMAs in the DSN, applied to every connection, with `_txlock=immediate`; read back; journal mode resolved by the filesystem; contract tables checked.

**Journal mode is detected, not assumed.** Only a filesystem on the list of `CONTRACT.md` §2 opens in WAL. See SPEC §3.

**Scribo creates only the contract tables it owns and `{table}_history`.** The data table is never created nor structurally altered. `schema` generates DDL to stdout; it does not execute.

**Never write to a Colligo table.** `samples`, `files` and `facts` are read-only. What Scribo has to say about an input goes to `input_signals`.

**`CONTRACT.md` is identical in both repositories.** A change to it is a change to both, in the same cycle, with `contract_version` incremented.

**`tool_runs` follows the DDL of `CONTRACT.md`**, distinguished by `tool`. Create if it does not exist with that exact DDL; if it exists with a different schema, `contract_mismatch`.

**Never store an argument value in `argv_shape`.** Only the shape of the command. It is what prevents leakage by construction.

**History is never deleted nor rewritten.** A detected gap becomes a `reconciled` row, not a retroactive correction.

**Timestamps in UTC, RFC 3339 with millisecond precision.**

**`record_key` is a canonical JSON array** of pairs ordered by field name. Never string concatenation. Chronological ordering is always `(changed_at, id)`.

**`STRICT` tables.**

---

## CLI

**`--help` is the primary documentation.** Each subcommand has a `--help` sufficient for use without outside consultation, with concrete examples.

**Exit codes are contractual.** The set of SPEC §12 is stable. Adding one means thinking twice and updating the doc.

**Fail closed where ambiguity produces a wrong number.** A numeric comparison against a column without a declared type is an error, not a warning.

**Flags in kebab-case, descriptive long form.** Single-letter shortcuts only for the really frequent ones.

---

## Tests

**Integration of the complete binary, in `e2e/`.** Run the binary in a subprocess and check database, stdout, stderr and exit code. Unit tests only for complex isolated logic: value parsing, affinity coercion, construction of `record_key`; they stay beside the code they test.

**The binary under test is built with `-race`.** `go test -race` instruments only the test process, not a binary it runs as a subprocess; without the flag, a data race in Scribo itself goes unseen.

**SQLite in the test's tmpdir**, never outside it. No tests that touch the network.

**Leak sentinel.** A unique, improbable value as a path and as a field value, with grep over all output produced, including `argv_shape` and the database.

**A test written together with the code.** `-race -count=2` mandatory.

**Combined coverage has a floor.** `.github/check-coverage.sh` merges the unit tests with the binary built with `-cover` while the integration tests run, because `go test -cover` does not see a binary run as a subprocess. CI fails under the number in `.github/coverage-floor`, which only rises, and fails when any function has 0%. The number is the one measured with the Go version of `go.mod` (`GOTOOLCHAIN=go<version> bash .github/check-coverage.sh`), since another release counts the blocks differently.

---

## Documentation

**GoDoc in `internal/db/`.** Even though it is `internal`, maintainers need to understand the `Backend` interface that sustains portability. It is the only place where explanatory text is allowed in the code. A comment there states only a rule that the name, the type and the code do not show, and that breaks something when it is ignored: a unit, what an empty value means, what must never be done.

**A decision changes code and doc in the same commit.** SPEC and implementation do not drift apart.

**Where each thing lives:** the why in `DESIGN.md`, the what in `SPEC.md`, what is shared with Colligo in `CONTRACT.md`, what already exists outside in `RELATED.md`, what comes next in `ROADMAP.md`, what was postponed in `BACKLOG.md`.

---

## Git

**`CLAUDE.md` is private** (`.gitignore`). It does not go into the repository.

**Mandatory `.gitignore`:** `*.db`, `*.db-wal`, `*.db-shm`, `*.local.toml`.

**Nothing enters `main` without a pull request.** All work happens on a branch, CI runs on every PR (and on `main` after each merge, not on the push of a branch without a PR), and the merge only happens after review.

**Branch name:** `<type>/<description>`, with the type from the list below and the description in English, lowercase, words separated by hyphens, only `a-z`, `0-9` and `-`, up to 50 characters in total. An issue number, when there is one, opens the description: `fix/12-record-key`. The branch says what changes; the work session is recorded in the PR.

**Commit message** (Conventional Commits):

```
<type>(<scope>): <summary>

<body: why, not what>

<trailers>
```

- Types: `feat`, `fix`, `test`, `docs`, `refactor`, `perf`, `ci`, `build`, `chore`, `style`, `revert`. There is no `wip`.
- Optional scope: package or area (`db`, `history`, `cli`).
- Summary in English, imperative, no trailing period, up to 72 characters; lowercase, except an acronym or proper name.
- Body mandatory in `feat` and `fix`: it explains the why. The "what" is in the diff.
- Incompatible change: `!` after the type and a `BREAKING CHANGE:` line in the body.
- Trailers: `Refs: #N` to link an issue or PR. Commits carry no agent attribution: no `Co-Authored-By` for a tool and no generated-by line.
- The PR title follows the same format. The merge commit generated by GitHub is the only exception.

Small commits, by slice or sub-slice. `.github/check-names.sh` checks the branch name, PR title and each commit of the PR in the PR's CI; a branch or message outside the pattern turns the PR red. The rule applies from the PR that introduced it onwards; the earlier history is not rewritten by it. Dependabot's PRs are the exception: the bot names its branches `dependabot/<ecosystem>/<dependency>`, a form that no setting turns into `<type>/<description>`, so the CI skips the check when the PR author is `dependabot[bot]`.

**`CONTRACT.md` is compared with Colligo's copy in CI.** `.github/check-contract.sh` downloads `docs/CONTRACT.md` from `main` of `colligo-go/colligo` and fails if it differs from the local one. Colligo's repository is public, so the job needs no token.
