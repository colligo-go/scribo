package sqlite

import (
	"errors"
	"fmt"
	"strings"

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
	resultNotADB     = 26

	constraintCheck      = 275
	constraintForeignKey = 787
	constraintNotNull    = 1299
	constraintPrimaryKey = 1555
	constraintTrigger    = 1811
	constraintUnique     = 2067
	constraintRowID      = 2579
	constraintDataType   = 3091
)

func reported(err *sqlite.Error) exitcode.Reported {
	said := exitcode.Reported{Text: err.Error()}
	phrase, _, hasDetail := strings.Cut(said.Text, ": ")
	switch err.Code() {
	case constraintForeignKey, constraintNotNull, constraintPrimaryKey, constraintUnique, constraintRowID, constraintDataType:
		said.Public = exitcode.Public(said.Text)
	case constraintCheck:
		said.Public = "a CHECK constraint of the table failed"
	case constraintTrigger:
		said.Public = "a trigger of the table refused it"
	default:
		said.Public = exitcode.Public(said.Text)
		if hasDetail {
			said.Public = exitcode.Public(fmt.Sprintf("%s (%d)", phrase, err.Code()))
		}
	}
	return said
}

func isBusy(err error) bool {
	return hasResult(err, resultBusy)
}

func isNotDatabase(err error) bool {
	return hasResult(err, resultNotADB)
}

func hasResult(err error, code int) bool {
	var driverErr *sqlite.Error
	return errors.As(err, &driverErr) && driverErr.Code()&0xff == code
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
			exitcode.Say("%s", reported(driverErr)),
			"another process is writing to the database; a longer --busy-timeout waits for it")
	case resultConstraint:
		return exitcode.New(exitcode.Data, exitcode.CodeConstraintFailed, exitcode.Say("%s", reported(driverErr)), "")
	case resultReadOnly, resultPerm, resultCantOpen:
		return exitcode.New(exitcode.System, exitcode.CodePermissionDenied, exitcode.Say("%s", reported(driverErr)), "")
	default:
		return exitcode.New(exitcode.System, exitcode.CodeIOError, exitcode.Say("%s", reported(driverErr)), "")
	}
}
