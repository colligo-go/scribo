package writer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/identity"
)

func TestEveryBackendFailureOfAnImportOfIdentityStoresNothing(t *testing.T) {
	comparison, err := identity.ReadSomalier(strings.NewReader("sample_a\tsample_b\trelatedness\tn\n"+
		"SRR0000001\tSRR0000002\t0.01\t9000\nSRR0000001\tSRR0000003\t0.01\t9000\nSRR0000002\tSRR0000003\t0.01\t9\n"), identity.OneIndividual, 400)
	if err != nil {
		t.Fatal(err)
	}
	const mismatches = "identity_mismatch\nidentity_mismatch\nidentity_mismatch\n"
	inTransaction := 0
	for failAt := 1; ; failAt++ {
		path := dbtest.ColligoStudy(t, "study.sql")
		if err := Signal(context.Background(), sqlite.New(), SignalRequest{DB: path}, ignore); err != nil {
			t.Fatal(err)
		}
		backend := &dbtest.Failing{Backend: sqlite.New(), FailAt: failAt}
		var warnings []exitcode.Warning

		err := Identity(context.Background(), backend, IdentityRequest{
			DB: path, File: "somalier.pairs.tsv", MadeAt: time.Now(), Comparison: comparison, Groups: [][]string{{"SRR0000001", "SRR0000002"}},
		}, func(w exitcode.Warning) { warnings = append(warnings, w) })

		var codes []string
		for _, warning := range warnings {
			codes = append(codes, warning.Code)
		}
		said := strings.Join(codes, " ")
		stored := dump(t, path, "SELECT signal FROM input_signals ORDER BY id")
		lastRun := dump(t, path, "SELECT ifnull(exit_code, 'open') FROM tool_runs ORDER BY id DESC LIMIT 1")
		if !backend.Reached() {
			if err != nil || stored != mismatches || lastRun != "0\n" || said != "identity_mismatch not_evaluated" || inTransaction < 5 {
				t.Fatalf("no failure injected: %v, stored %q, run closed with %q, warnings %q, %d failures inside the transaction", err, stored, lastRun, said, inTransaction)
			}
			return
		}
		switch backend.Failed {
		case "EndRun", "Rollback":
			if err != nil || stored != mismatches || !strings.HasSuffix(said, "identity_mismatch not_evaluated") || closeWarned(warnings) != (backend.Failed == "EndRun") {
				t.Errorf("call %d (%s) failed: %v, stored %q, warnings %q", failAt, backend.Failed, err, stored, said)
			}
			continue
		case "BeginTx", "LastIdentity", "AppendSignals", "Commit":
			inTransaction++
			if lastRun != "5\n" {
				t.Errorf("call %d (%s): the signals were not stored and the run closed with %q, want 5", failAt, backend.Failed, lastRun)
			}
		}
		if !errors.Is(err, dbtest.ErrInjected) || stored != "" || said != "" {
			t.Errorf("call %d (%s) failed: %v, stored %q, warnings %q", failAt, backend.Failed, err, stored, said)
		}
	}
}
