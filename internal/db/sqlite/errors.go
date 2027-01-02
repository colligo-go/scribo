package sqlite

import (
	"errors"

	"github.com/colligo-go/scribo/internal/exitcode"
	"modernc.org/sqlite"
)

const (
	resultPerm       = 3
	resultBusy       = 5
	resultLocked     = 6
	resultReadOnly   = 8
	resultCantOpen   = 14
	resultConstraint = 19
)

func isBusy(err error) bool {
	var driverErr *sqlite.Error
	return errors.As(err, &driverErr) && driverErr.Code()&0xff == resultBusy
}

func translate(err error) error {
	if err == nil {
		return nil
	}
	var domain *exitcode.Error
	if errors.As(err, &domain) {
		return domain
	}
	var driverErr *sqlite.Error
	if !errors.As(err, &driverErr) {
		return err
	}
	switch driverErr.Code() & 0xff {
	case resultBusy, resultLocked:
		return exitcode.New(exitcode.System, exitcode.CodeDBBusy,
			exitcode.Say("%v", driverErr),
			"another process is writing to the database; a longer --busy-timeout waits for it")
	case resultConstraint:
		return exitcode.New(exitcode.Data, exitcode.CodeConstraintFailed, exitcode.Say("%v", driverErr), "")
	case resultReadOnly, resultPerm, resultCantOpen:
		return exitcode.New(exitcode.System, exitcode.CodePermissionDenied, exitcode.Say("%v", driverErr), "")
	default:
		return exitcode.New(exitcode.System, exitcode.CodeIOError, exitcode.Say("%v", driverErr), "")
	}
}
