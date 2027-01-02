package fetch

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/colligo-go/colligo/internal/adopt"
	"github.com/colligo-go/colligo/internal/custody"
	"github.com/colligo-go/colligo/internal/enafake"
	"github.com/colligo-go/colligo/internal/store"
	"github.com/colligo-go/colligo/secret"
)

func TestScriboFixture(t *testing.T) {
	out := os.Getenv("SCRIBO_FIXTURE")
	if out == "" {
		t.Fatal("SCRIBO_FIXTURE is the directory the fixture goes to")
	}
	s := newStudy(t)
	addRuns(t, s)
	if res, err := s.run(s.enaRequest("PRJEB0001")); err != nil || !res.Complete {
		t.Fatalf("first fetch: complete %v (%v)", res.Complete, err)
	}
	verifyStudy(t, s, store.Public)
	saveStudy(t, s, filepath.Join(out, "study.db"))

	s.ena.Swap("SRR0000002", "SRR0000002.fastq.gz", reads(t, "SRR0000002", 31, 70, 'T'))
	if _, err := s.run(s.enaRequest("PRJEB0001")); err != nil {
		t.Fatalf("fetch after the source replaced a file: %v", err)
	}
	verifyStudy(t, s, store.Public)
	saveStudy(t, s, filepath.Join(out, "replaced.db"))

	r := newStudy(t)
	if err := os.Chmod(r.root, 0o700); err != nil {
		t.Fatal(err)
	}
	r.dir = r.dir.Restrict(store.Hidden)
	addRuns(t, r)
	during(t, r, store.Restricted, "fetch", func(_ *store.Store, run *store.Run) error {
		request := r.enaRequest("PRJEB0001")
		request.Classification = store.Restricted
		res, err := Fetch(context.Background(), run, r.net, request, Options{Root: r.dir, Jobs: 2})
		if err == nil && !res.Complete {
			t.Fatal("the fetch of the restricted study is not complete")
		}
		return err
	})
	during(t, r, store.Restricted, "adopt", func(st *store.Store, run *store.Run) error {
		request := adopt.Request{Source: "clinic", Classification: store.Restricted, Experiment: "trial", Type: "unknown"}
		for mate, base := range map[string]byte{"1": 'A', "2": 'C'} {
			path := filepath.Join(r.root, "clinic", "patient-7_"+mate+".fastq.gz")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, reads(t, "patient-7", 25, 50, base), 0o600); err != nil {
				return err
			}
			request.Files = append(request.Files, adopt.File{Name: secret.RestrictedName(path, store.Hidden), Sample: "patient-7"})
		}
		res, err := adopt.Adopt(context.Background(), st, run, request, adopt.Options{DB: r.db, Workers: 1})
		if err == nil && res.Counts()[adopt.Adopted] != 2 {
			t.Fatalf("the adoption ends in %v", res.Counts())
		}
		return err
	})
	verifyStudy(t, r, store.Restricted)
	saveStudy(t, r, filepath.Join(out, "restricted.db"))

	for folder, from := range map[string]string{"ena": s.root, "clinic": r.root} {
		if err := os.CopyFS(filepath.Join(out, folder), os.DirFS(filepath.Join(from, folder))); err != nil {
			t.Fatal(err)
		}
	}
}

func reads(t *testing.T, accession string, count, length int, base byte) []byte {
	t.Helper()
	return enafake.Gzip(t, enafake.FASTQ(accession, count, length, base))
}

func addRuns(t *testing.T, s *study) {
	t.Helper()
	s.ena.AddRun("PRJEB0001", "SRR0000001", "PAIRED",
		enafake.File{Base: "SRR0000001_1.fastq.gz", Data: reads(t, "SRR0000001", 40, 50, 'A')},
		enafake.File{Base: "SRR0000001_2.fastq.gz", Data: reads(t, "SRR0000001", 40, 50, 'C')})
	s.ena.AddRun("PRJEB0001", "SRR0000002", "SINGLE",
		enafake.File{Base: "SRR0000002.fastq.gz", Data: reads(t, "SRR0000002", 30, 70, 'G')})
	s.ena.AddRun("PRJEB0001", "SRR0000003", "SINGLE",
		enafake.File{Base: "SRR0000003.fastq.gz", Data: reads(t, "SRR0000003", 20, 60, 'T')})
}

func verifyStudy(t *testing.T, s *study, class string) {
	t.Helper()
	during(t, s, class, "verify", func(st *store.Store, run *store.Run) error {
		_, err := custody.Verify(context.Background(), st, run, custody.Options{Mode: custody.Deep})
		return err
	})
}

func during(t *testing.T, s *study, class, step string, work func(*store.Store, *store.Run) error) {
	t.Helper()
	st, err := store.Open(context.Background(), s.db, store.WithStudy("test", class))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	run, err := st.BeginRun(context.Background(), store.RunMeta{Step: step, ArgvShape: step})
	if err != nil {
		t.Fatal(err)
	}
	if err := work(st, run); err != nil {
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
