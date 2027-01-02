# Colligo studies

Studies made by Colligo's own code, for the tests of everything Scribo reads from it (`CONTRACT.md` §3). They come as SQL, because `*.db` is ignored by git, with the FASTQs they hold.

- `study.sql`: `PRJEB0001` after a fetch and a verify. `SRR0000001` is a pair of 40 reads each (2000 bases each), `SRR0000002` has 30 reads (2100 bases) and `SRR0000003` has 20 (1200 bases).
- `replaced.sql`: the same study after the source replaced the FASTQ of `SRR0000002` by one with 31 reads (2170 bases). The old row is `superseded` and the new file sits in a directory of its own.
- `restricted.sql`: the runs of `study.sql` in a restricted study, which also adopted a pair of 25 reads each (1250 bases each) for the sample `patient-7` of the experiment `trial`. Its salt is the one of the example of `CONTRACT.md` §3, so the opaque ids in the tests are the ones of that document.
- `ena/` and `clinic/`: the files, at the `path` each row of `files` gives them.

The rows hold the modification time and the inode the files had when they were made, and git keeps neither. The test helper gives each file its recorded time and writes the inode of the copy to the row, as a verify by Colligo on this machine would.

The runs, the reads, the patient and the source are made up: Colligo downloads them from the fake ENA server of its own tests, so no request leaves the machine.

To regenerate them, from the root of this repository, with a Colligo checkout, `sqlite3` and `unshare` (util-linux) on the PATH:

```
testdata/colligo/regenerate.sh ../Colligo
```

The script copies the `HEAD` of that checkout to a temporary directory, adds `generate_test.go` to its `internal/fetch` package and runs it, so the checkout is left as it was. It runs with the Go of `go.mod`: the gzip of another version has other bytes, and so the files would have other roots. It runs in a user and UTS namespace whose hostname is `contract-fixture`, so the `host` column holds no real machine name.

Regenerate them when Colligo changes how it writes one of the columns Scribo reads, and whenever `CONTRACT.md` changes version.

Last regenerated on 2027-01-02 from Colligo commit `0689bee`.
