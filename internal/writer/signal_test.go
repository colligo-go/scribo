package writer

import (
	"context"
	"errors"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/db/dbtest"
	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func TestEveryBackendFailureOfAMarkIsReturned(t *testing.T) {
	marks := []db.Signal{
		{Root: "one", Signal: db.SignalSuspect, Source: "outlier:rate", Detail: "{}"},
		{Root: "two", Signal: db.SignalSuspect, Source: "outlier:rate", Detail: "{}"},
	}
	base := baseDatabase(t)
	for failAt := 1; ; failAt++ {
		path := copyOf(t, base)
		backend := &dbtest.Failing{Backend: sqlite.New(), FailAt: failAt}
		var warnings []exitcode.Warning

		err := Signal(context.Background(), backend, SignalRequest{DB: path, Signals: marks}, func(w exitcode.Warning) { warnings = append(warnings, w) })

		stored := dump(t, path, "SELECT input_root FROM input_signals ORDER BY id")
		lastRun := dump(t, path, "SELECT ifnull(exit_code, 'open') FROM tool_runs ORDER BY id DESC LIMIT 1")
		if !backend.Reached() {
			if err != nil || stored != "one\ntwo\n" || lastRun != "0\n" {
				t.Fatalf("no failure injected: %v, stored %q, run closed with %q", err, stored, lastRun)
			}
			return
		}
		if backend.Failed == "EndRun" {
			if err != nil || stored != "one\ntwo\n" || !closeWarned(warnings) {
				t.Errorf("call %d (EndRun) failed: %v, stored %q, warnings %v", failAt, err, stored, warnings)
			}
			continue
		}
		if !errors.Is(err, dbtest.ErrInjected) || stored != "" {
			t.Errorf("call %d (%s) failed: %v, stored %q", failAt, backend.Failed, err, stored)
		}
		if backend.Failed == "RecordSignals" && lastRun != "5\n" {
			t.Errorf("the marks were not stored and the run closed with %q, want 5", lastRun)
		}
	}
}
