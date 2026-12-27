package writer

import (
	"context"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

type SignalRequest struct {
	DB          string
	Signals     []db.Signal
	BusyTimeout int
	Run         db.RunMeta
}

func Signal(ctx context.Context, backend db.Backend, req SignalRequest, warn func(exitcode.Warning)) error {
	return exitcode.Interrupted(ctx, signal(ctx, backend, req, warn))
}

func signal(ctx context.Context, backend db.Backend, req SignalRequest, warn func(exitcode.Warning)) error {
	if err := open(ctx, backend, req.DB, req.BusyTimeout, warn); err != nil {
		return err
	}
	defer backend.Close()
	return signalInRun(ctx, backend, req.Run, warn, func(runID int64) error {
		return backend.RecordSignals(ctx, runID, req.Signals)
	})
}

func signalInRun(ctx context.Context, backend db.Backend, meta db.RunMeta, warn func(exitcode.Warning), write func(runID int64) error) error {
	if err := backend.EnsureContractTables(ctx); err != nil {
		return err
	}
	runID, err := backend.BeginRun(ctx, meta)
	if err != nil {
		return err
	}
	writeErr := exitcode.Interrupted(ctx, write(runID))
	endCtx, cancel := endContext(ctx)
	defer cancel()
	endRun(endCtx, backend, runID, writeErr, "the signals are stored", warn)
	return writeErr
}
