# Scribo

The ledger for pipeline results: it keeps the values of each sample in SQLite, remembers where every number came from, and will tell you when it stopped being true. A command-line tool written in Go, sibling of [Colligo](https://github.com/colligo-go/colligo): Colligo guarantees the inputs before the pipeline, Scribo watches the results after, and each side corrects the other.

## Install

```sh
go install github.com/colligo-go/scribo@latest
```

## Quick start

Scribo never creates your data table: you declare it, with a `UNIQUE` key that names one record, and Scribo writes to it and keeps its history.

```sh
sqlite3 study.db "CREATE TABLE rnaseq_qc (sample TEXT, replicate INTEGER, Alignment_Rate REAL, Mapped_Reads INTEGER, UNIQUE(sample, replicate))"
scribo upsert --db study.db --table rnaseq_qc --key sample=S1 --key replicate=1 Alignment_Rate=94.3 Mapped_Reads=12000000
scribo upsert --db study.db --table rnaseq_qc --key sample=S1 --key replicate=1 Alignment_Rate=95.1
scribo log --db study.db --table rnaseq_qc --key sample=S1 --key replicate=1
scribo log --db study.db --table rnaseq_qc --key sample=S1 --key replicate=1 --at 2026-11-07T12:00:00Z
```

The first `upsert` creates the record, the second changes one value, and `log` lists every change with the run that made it, oldest first. The last line shows the record as it stood at a moment; replace `2026-11-07T12:00:00Z` with an instant between your two writes (RFC 3339, with a time and a zone).

## From a MultiQC report

Everyone who runs nf-core already has a `multiqc_data.json`. `schema` prints a table for it, which you review and create, and `ingest multiqc` writes every sample in one transaction. `--module fastp` takes every per-sample field of fastp, reads before and after filtering included, with the fastp version; without `--module` you get the General Statistics. For a tool that leaves no version in the report, such as STAR, it is read from `multiqc_software_versions.txt`, which MultiQC writes beside it for a pipeline such as nf-core/rnaseq, or given with `--tool-version`. `testdata/multiqc/multiqc_data.json` in this repository is a real report to try it on.

```sh
scribo schema --from-multiqc multiqc_data.json --table fastp_qc --module fastp > fastp_qc.sql
sqlite3 study.db < fastp_qc.sql
scribo ingest multiqc --db study.db --table fastp_qc --module fastp multiqc_data.json
scribo query --db study.db --table fastp_qc --fields sample,tool_version,before_filtering_total_reads,after_filtering_total_reads --format pretty
```

Ingesting the same report again records nothing new; a report whose values changed adds one history row per changed value.

In the database of a Colligo study, `--map-sample colligo` checks every sample name against the study and links each value to the FASTQs it came from; `upsert --sample` and `--input` do the same for one record. `scribo.rules.toml`, next to the database, says what cannot be true, and a write that breaks a rule is refused:

```toml
[[rule]]
table = "fastp_qc"
check = "before_filtering_total_reads <= input.reads"
```

When Colligo finds that a file was replaced, damaged or withdrawn, `stale` lists every result that depended on it, however far, with the reason and the path; `query --with-staleness` shows it beside each record. `--samplesheet` writes the input to run only those samples again:

```sh
scribo stale --db study.db
scribo stale --db study.db --samplesheet again.csv --template nfcore-rnaseq
```

## What changed between two runs, and why

`diff` compares a table as two runs left it. For each value that changed it says why: another input, another version of the tool, a change made outside Scribo, or none of these, which ends with exit 3, since the same input and the same tool gave another number. When what was declared is not enough to tell, it says `unknown` and what is missing. The number of a run is the `run_id` of `scribo log`.

```sh
scribo diff --db study.db --table fastp_qc --run 1 --run 2 --tolerance after_filtering_q30_rate=0.1%
```

## The sample that does not look like the others

`outliers` lists the records whose value is far from the rest of the table, or of their group with `--group-by`. It uses the median, which one bad sample does not move. With `--signal`, the FASTQs behind each one are marked as suspect, and `colligo status` shows it. A mark cannot be taken back, and a good sample can be on the list, so look at the list first.

```sh
scribo outliers --db study.db --table fastp_qc --field after_filtering_q30_rate
scribo outliers --db study.db --table fastp_qc --field after_filtering_q30_rate --z 7 --signal
```

## Samples that were swapped

[somalier](https://github.com/brentp/somalier) and [NGSCheckMate](https://github.com/parklab/NGSCheckMate) compare the genotypes of the samples, two by two. Say in a file which samples are of one individual, a line for each, as in `somalier relate --groups`, and Scribo tells which pairs contradict it. The FASTQs of both samples are marked: `colligo status` shows them as invalid, and `stale` lists the results made from them. Correct what was wrong, run the tool again and import its new file, and the marks are taken back. If it was your file of individuals that was wrong, correct it and import the same result again.

```sh
scribo ingest somalier --db study.db --groups individuals.txt somalier.pairs.tsv
scribo ingest ngscheckmate --db study.db --groups individuals.txt output_all.txt
scribo stale --db study.db
```

Two individuals swapped with all of their samples, as when each has only one, look right to any tool that compares samples.

## A study under controlled access

A study that Colligo records as restricted is treated as one. The data you ask for keeps its names. Errors, warnings and the marks that Colligo reads have an opaque id in the place of each sample and file, the one that Colligo prints too. So what Scribo leaves in the log of a job names nobody; a command that the log repeats still does. The database is refused where others reach it: run `chmod go=` on it and on its directory, and keep it out of folders that are copied to a cloud. `--restricted` asks for the same in any database.

Run `scribo help exit-codes` for the exit status and the typed error code of every failure, and `scribo <command> --help` for the flags of a command.

## Status

Pre-release. The plan is in `docs/ROADMAP.md`.

License: MIT.
