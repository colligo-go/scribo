# MultiQC fixtures

Two real reports: `multiqc_data.json`, MultiQC 1.30 over the outputs of real tools, versioned verbatim, and `nf-core-rnaseq/`, MultiQC 1.35 at the end of a run of nf-core/rnaseq. No value was edited in either.

# `multiqc_data.json`

## Provenance

- MultiQC: 1.30, run through `uvx`.
- Tool outputs: [MultiQC/test-data](https://github.com/MultiQC/test-data) at commit `ae5e10025fa1b0fd6792f8f2b513e160d78474fe` (ae5e100).
- License of the test data: MIT, Copyright (c) 2015 Phil Ewels.

## Input files

Copied from the test-data repository, keeping the path below `data/modules/`:

```
cutadapt/v1.8/SRR1067503_1.fastq.gz_trimming_report.txt
cutadapt/v1.8/SRR1067505_1.fastq.gz_trimming_report.txt
fastp/issue_2138/HG001.fastp.json
fastp/issue_2138/HG002_son.fastp.json
fastp/issue_2138/HG003_father.fastp.json
fastp/issue_2138/HG004_mother.fastp.json
fastqc/v0.10.1/SRR1067503_v10_1_fastqc.zip
fastqc/v0.10.1/SRR1067505_v10_1_fastqc.zip
salmon/v0.9.1/DRR016125_quant/aux_info/ambig_info.tsv
salmon/v0.9.1/DRR016125_quant/aux_info/exp3_seq.gz
salmon/v0.9.1/DRR016125_quant/aux_info/exp5_seq.gz
salmon/v0.9.1/DRR016125_quant/aux_info/exp_gc.gz
salmon/v0.9.1/DRR016125_quant/aux_info/expected_bias.gz
salmon/v0.9.1/DRR016125_quant/aux_info/fld.gz
salmon/v0.9.1/DRR016125_quant/aux_info/meta_info.json
salmon/v0.9.1/DRR016125_quant/aux_info/obs3_seq.gz
salmon/v0.9.1/DRR016125_quant/aux_info/obs5_seq.gz
salmon/v0.9.1/DRR016125_quant/aux_info/obs_gc.gz
salmon/v0.9.1/DRR016125_quant/aux_info/observed_bias.gz
salmon/v0.9.1/DRR016125_quant/aux_info/observed_bias_3p.gz
salmon/v0.9.1/DRR016125_quant/cmd_info.json
salmon/v0.9.1/DRR016125_quant/lib_format_counts.json
salmon/v0.9.1/DRR016125_quant/libParams/flenDist.txt
salmon/v0.9.1/DRR016125_quant/logs/salmon_quant.log
star/older_logs/SRR1067503_1_trimmedLog.final.out
star/older_logs/SRR1067505_1_trimmedLog.final.out
```

## Command

Run from the neutral directory `/tmp/scribo-multiqc-fixture`, with the files above under `data/`, and with uv's cache in `/tmp/scribo-multiqc-uv`, so that no path in the JSON names a local user: MultiQC records its own command line, its install path and the output directory.

```sh
UV_CACHE_DIR=/tmp/scribo-multiqc-uv uvx --from multiqc==1.30 multiqc data -o out --force --data-format json --no-report
cp out/multiqc_data/multiqc_data.json testdata/multiqc/multiqc_data.json
```

`TestFixtureCarriesNoLocalPath` fails if the file ever holds `/home/` or `/Users/`.

## Samples

| Module | Samples |
|---|---|
| cutadapt, STAR | `SRR1067503_1`, `SRR1067505_1` |
| FastQC | `SRR1067503_v10_1`, `SRR1067505_v10_1` |
| fastp | `HG001`, `HG002_son`, `HG003_father`, `HG004_mother` |
| Salmon | `DRR016125_quant` |

# `nf-core-rnaseq/`

The report of nf-core/rnaseq 3.28.0 with `-profile test,docker` (Nextflow 26.10.9, MultiQC 1.35), run on 2026-12-24 in the neutral directory `/var/tmp/scribo-nfcore`. Its input was a samplesheet of `scribo stale --samplesheet` with two samples of the pipeline's own test data, public yeast RNA-seq: `SRR6357072`, a pair, and `SRR6357073`, a single FASTQ. The pipeline and its test data are under the MIT License.

- `multiqc_data.json`: as MultiQC wrote it, without `report_plot_data`. That is 2.8 of its 2.9 MB, the points of the plots, and Scribo never reads it.
- `multiqc_software_versions.txt`: verbatim. MultiQC writes it beside the report with the versions the pipeline collected. `star` has one version, `samtools` has two.

It has what the other report has not: modules named after a tool and a part of it (`samtools: stats`, `fastqc (raw)`), and General Statistics with a row for each FASTQ of a pair (`SRR6357072 Read 1`).
