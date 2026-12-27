# somalier fixtures

Three files that somalier wrote, from the tests of MultiQC, verbatim. The names of their samples are not of any Colligo study.

- `pairs.tsv`: 34 samples, 561 pairs, each with thousands of sites in common. One pair is of one individual, `sample_1046-duplicate` and `sample_1046`, with a relatedness of 1. There are families among the others, with a relatedness near 0.5.
- `groups.tsv`: what somalier wrote beside it, the pairs it saw as related. It has the form of the file that `--groups` takes.
- `no-coverage.pairs.tsv`: 53 samples, from an older somalier with other columns. One of them has no data: its 52 pairs have 0 sites, and a relatedness written `-nan`.

## Provenance

- [MultiQC/test-data](https://github.com/MultiQC/test-data) at commit `20218b972bc3a3f3c8d0eb8dceae52bb7d54b8a7`, in `data/modules/somalier/`: `ex.pairs.tsv`, `ex.groups.tsv` and `ex-gt_depth_mean_0.pairs.tsv`.
- License: MIT, Copyright (c) 2015 Phil Ewels.

That repository has no file of NGSCheckMate, so the tests write theirs, in the format of its source, `ncm.py`.
