package fetch

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/colligo-go/colligo/internal/custody"
	"github.com/colligo-go/colligo/internal/enafake"
	"github.com/colligo-go/colligo/internal/store"
)

func TestScriboFixture(t *testing.T) {
	out := os.Getenv("SCRIBO_FIXTURE")
	if out == "" {
		t.Fatal("SCRIBO_FIXTURE is the directory the fixture goes to")
	}
	s := newStudy(t)
	reads := func(accession string, count, length int, base byte) []byte {
		return enafake.Gzip(t, enafake.FASTQ(accession, count, length, base))
	}
	s.ena.AddRun("PRJEB0001", "SRR0000001", "PAIRED",
		enafake.File{Base: "SRR0000001_1.fastq.gz", Data: reads("SRR0000001", 40, 50, 'A')},
		enafake.File{Base: "SRR0000001_2.fastq.gz", Data: reads("SRR0000001", 40, 50, 'C')})
	s.ena.AddRun("PRJEB0001", "SRR0000002", "SINGLE",
		enafake.File{Base: "SRR0000002.fastq.gz", Data: reads("SRR0000002", 30, 70, 'G')})
	s.ena.AddRun("PRJEB0001", "SRR0000003", "SINGLE",
		enafake.File{Base: "SRR0000003.fastq.gz", Data: reads("SRR0000003", 20, 60, 'T')})
	if res, err := s.run(s.enaRequest("PRJEB0001")); err != nil || !res.Complete {
		t.Fatalf("first fetch: complete %v (%v)", res.Complete, err)
	}
	verifyStudy(t, s)
	saveStudy(t, s, filepath.Join(out, "study.db"))

	s.ena.Swap("SRR0000002", "SRR0000002.fastq.gz", reads("SRR0000002", 31, 70, 'T'))
	if _, err := s.run(s.enaRequest("PRJEB0001")); err != nil {
		t.Fatalf("fetch after the source replaced a file: %v", err)
	}
	verifyStudy(t, s)
	saveStudy(t, s, filepath.Join(out, "replaced.db"))

	if err := os.CopyFS(filepath.Join(out, "ena"), os.DirFS(filepath.Join(s.root, "ena"))); err != nil {
		t.Fatal(err)
	}
}

func verifyStudy(t *testing.T, s *study) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, s.db, store.WithStudy("test", "public"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	run, err := st.BeginRun(ctx, store.RunMeta{Step: "verify", ArgvShape: "verify"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := custody.Verify(ctx, st, run, custody.Options{Mode: custody.Deep}); err != nil {
		t.Fatal(err)
	}
	if err := run.End(0); err != nil {
		t.Fatal(err)
	}
}

func saveStudy(t *testing.T, s *study, path string) {
	t.Helper()
	if _, err := s.reader(t).Exec("VACUUM INTO ?", path); err != nil {
		t.Fatal(err)
	}
}
