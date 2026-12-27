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
	if err := backend.EnsureContractTables(ctx); err != nil {
		return err
	}
	runID, err := backend.BeginRun(ctx, req.Run)
	if err != nil {
		return err
	}
	writeErr := exitcode.Interrupted(ctx, backend.RecordSignals(ctx, runID, req.Signals))
	endCtx, cancel := endContext(ctx)
	defer cancel()
	endRun(endCtx, backend, runID, writeErr, "the signals are stored", warn)
	return writeErr
}
